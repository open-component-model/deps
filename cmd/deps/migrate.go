package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"

	"github.com/urfave/cli/v3"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/open-component-model/deps/internal/docgen"

	"github.com/open-component-model/deps/internal/config"
	"github.com/open-component-model/deps/internal/githubapi"
	"github.com/open-component-model/deps/internal/gitx"
	"github.com/open-component-model/deps/internal/httpx"
	"github.com/open-component-model/deps/internal/platform"
	"github.com/open-component-model/deps/internal/renovate"
)

// renovateMode reports whether the config comes from the Renovate config: --renovate, or
// --config naming a Renovate config file.
func (o *rootOpts) renovateMode() bool {
	return o.renovate || (o.config != "" && renovate.IsConfigName(filepath.Base(o.config)))
}

// loadConfig reads .deps.yaml (config.Load, extends read with fetch) or, in compatibility
// mode, translates the Renovate config in memory, logging every translation note.
func loadConfig(ctx context.Context, o *rootOpts, root string, info platform.Info, client *http.Client, auth *httpx.Auth, gh *githubapi.Client, fetch config.Fetcher) (*config.Config, error) {
	if !o.renovateMode() {
		cfg, err := config.Load(ctx, root, o.config, fetch)
		if err == nil {
			for _, f := range cfg.Files() {
				httpx.NoteSource("read config", "file", f)
			}
		}
		return cfg, err
	}
	res, err := renovate.Load(ctx, root, o.config, renovateFetcher(root, info, client, auth, gh), renovatePresets(client))
	if err != nil {
		return nil, err
	}
	for _, n := range res.Notes {
		level := slog.LevelInfo
		if n.Level == renovate.Warn {
			level = slog.LevelWarn
		}
		slog.Log(ctx, level, "renovate compatibility: "+n.Msg, "setting", n.Path)
	}
	slog.InfoContext(ctx, "renovate compatibility mode", "config", res.Path, "windows", strings.Join(res.Windows, " | "))
	return config.Parse(res.YAML, res.Path)
}

// renovateReader reads the Renovate config file at path in the checkout dir of a base branch
// translated into a .deps.yaml document, as loadConfig translates the checkout's
// (useBaseBranchConfig with --renovate).
func renovateReader(info platform.Info, client *http.Client, auth *httpx.Auth, gh *githubapi.Client) func(ctx context.Context, dir, path string) ([]byte, error) {
	presets := renovatePresets(client) // read once for every base branch
	return func(ctx context.Context, dir, path string) ([]byte, error) {
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
		res, err := renovate.Load(ctx, dir, path, renovateFetcher(dir, info, client, auth, gh), presets)
		if err != nil {
			return nil, err
		}
		return res.YAML, nil
	}
}

// renovatePresets returns the source of Renovate's built-in presets, which deps reads at run
// time instead of compiling them in (they are AGPL-3.0-only, see third_party/renovate):
// $DEPS_RENOVATE_PRESETS (a file or URL, used as is), else the renovate/presets.json the
// release archives and packages ship next to the binary, else renovate.PresetsFile downloaded
// from deps' repository at the binary's release tag or commit. The shipped and downloaded files
// must have renovate.PresetsSHA256, the digest of the file the binary was built with.
func renovatePresets(client *http.Client) *renovate.Presets {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe) // Homebrew links bin/deps into its Cellar
	}
	if err != nil {
		exe = ""
	}
	return presetsFor(os.Getenv, exe, client)
}

// presetsFor is renovatePresets for the binary at exe ("" = unknown).
func presetsFor(getenv func(string) string, exe string, client *http.Client) *renovate.Presets {
	if src := getenv(renovate.PresetsEnv); src != "" {
		return &renovate.Presets{Source: src, Client: client}
	}
	p := &renovate.Presets{Source: renovate.PresetsURL(buildRef()), Client: client, SHA256: renovate.PresetsSHA256}
	if exe == "" {
		return p
	}
	// renovate/ beside the binary in the release archives; <prefix>/share/deps/renovate/ for
	// <prefix>/bin/deps in the deb, rpm, Arch and Alpine packages, Homebrew and Nix.
	dir := filepath.Dir(exe)
	for _, f := range []string{
		filepath.Join(dir, "renovate", "presets.json"),
		filepath.Join(dir, "..", "share", "deps", "renovate", "presets.json"),
	} {
		if _, err := os.Stat(f); err == nil {
			p.Source = f
			break
		}
	}
	return p
}

// describeSuffix matches what `git describe` appends to a tag for other commits or a dirty tree.
var describeSuffix = regexp.MustCompile(`-\d+-g[0-9a-f]+(-dirty)?$|-dirty$`)

// releaseTag reports whether v is exactly a release tag (v1.2.3, v1.2.3-rc.1): no git describe
// suffix, no Go pseudo-version, no build metadata (Go stamps the module version of a tagged
// checkout with local changes as v1.2.3+dirty, which is not a ref of the repository).
func releaseTag(v string) bool {
	return semver.IsValid(v) && semver.Build(v) == "" && !describeSuffix.MatchString(v) && !module.IsPseudoVersion(v)
}

// buildRef is the ref of deps' repository this binary was built from: the release tag set with
// -ldflags, else the module version of `go install …@<tag>`, else the VCS commit of a clean
// build, else main.
func buildRef() string {
	if releaseTag(version) {
		return version
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "main"
	}
	if releaseTag(bi.Main.Version) {
		return bi.Main.Version
	}
	var rev, modified string
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value
		}
	}
	if rev != "" && modified != "true" {
		return rev
	}
	return "main"
}

// renovateFetcher fetches remote presets; the forge of local> presets is info, else
// detected from the origin remote of root.
func renovateFetcher(root string, info platform.Info, client *http.Client, auth *httpx.Auth, gh *githubapi.Client) *renovate.Fetcher {
	return &renovate.Fetcher{
		Platform: func(ctx context.Context) (platform.Info, error) {
			if info.Kind != "" {
				return info, nil
			}
			remote, err := gitx.Repo{Dir: root}.RemoteURL(ctx)
			if err != nil {
				return platform.Info{}, err
			}
			return platform.Detect(ctx, os.Getenv, remote, platform.Overrides{}, client)
		},
		GitHub: gh,
		Client: client,
		Auth:   auth,
	}
}

// loadRenovate translates the Renovate config of root (path: its file; "" = the first one
// found), as deps migrate and --renovate do, fetching remote presets with at most
// concurrency requests per upstream at a time.
func loadRenovate(ctx context.Context, root, path string, concurrency int) (*renovate.Result, error) {
	client := newHTTPClient()
	info, _ := platform.FromEnv(os.Getenv)
	auth := httpx.NewAuth(info, envToken(), os.Getenv, ghToken())
	gh := githubapi.New(client, auth, httpx.NewLimits(concurrency).Default)
	return renovate.Load(ctx, root, path, renovateFetcher(root, info, client, auth, gh), renovatePresets(client))
}

// printNotes prints the translation notes of res to w, "warn    <setting>: <msg>", and with
// verbose also the infos; it returns the number of each.
func printNotes(w io.Writer, res *renovate.Result, verbose bool) (warns, infos int) {
	for _, n := range res.Notes {
		if n.Level == renovate.Warn {
			warns++
			fmt.Fprintf(w, "%-8s%s: %s\n", "warn", n.Path, n.Msg)
			continue
		}
		infos++
		if verbose {
			fmt.Fprintf(w, "%-8s%s: %s\n", "info", n.Path, n.Msg)
		}
	}
	return warns, infos
}

func newMigrate(o *rootOpts) *cli.Command {
	var output string
	var force, verbose bool
	return &cli.Command{
		Name:        "migrate",
		Usage:       "Translate the Renovate config into .deps.yaml",
		Description: helpText("migrate"),
		Metadata: map[string]any{docgen.MetaExample: "  deps migrate\n" +
			"  deps migrate --config .github/renovate.json5 --output -"},
		ArgValidator: noArgs,
		Flags: []cli.Flag{
			dirFlag(o),
			&cli.StringFlag{Name: "config", Destination: &o.config, Usage: "Renovate config file, which must exist (when not set: the first Renovate config file in <dir>, see below)"},
			concurrencyFlag(o),
			&cli.StringFlag{Name: "output", Destination: &output, Usage: "file to write (when not set: <dir>/.deps.yaml; - writes to stdout)"},
			&cli.BoolFlag{Name: "force", Destination: &force, Usage: "overwrite an existing output file"},
			&cli.BoolFlag{Name: "verbose", Destination: &verbose, Usage: "also print the info notes (settings without effect on which updates or PRs exist)"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return migrate(ctx, cmd, o, output, force, verbose)
		},
	}
}

func migrate(ctx context.Context, cmd *cli.Command, o *rootOpts, output string, force, verbose bool) error {
	stderr := cmd.Root().ErrWriter
	root, err := filepath.Abs(o.dir)
	if err != nil {
		return err
	}
	out := output
	if out == "" {
		out = filepath.Join(root, ".deps.yaml")
	}
	if out != "-" && !force {
		if _, err := os.Stat(out); err == nil {
			return &usageError{fmt.Errorf("%s exists; use --force to overwrite it or --output to write elsewhere", out)}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	res, err := loadRenovate(ctx, root, o.config, o.concurrency)
	if err != nil {
		return err
	}
	cfg, err := config.Parse(res.YAML, res.Path)
	if err != nil {
		return err
	}
	warns, infos := printNotes(stderr, res, verbose)
	if out == "-" {
		if _, err := cmd.Root().Writer.Write(res.YAML); err != nil {
			return err
		}
	} else if err := os.WriteFile(out, res.YAML, 0o644); err != nil { //nolint:gosec // a config file, readable like the Renovate config
		return err
	}
	fmt.Fprintf(stderr, "wrote %s from %s: %d rules, %d custom managers, %d custom datasources; %d warnings, %d notes\n",
		out, res.Path, len(cfg.Rules), len(cfg.Custom), len(cfg.CustomDatasources), warns, infos)
	if len(res.Windows) > 0 {
		fmt.Fprintf(stderr, "schedule windows: %s\n%s\n", strings.Join(res.Windows, "; "), renovate.WindowAdvice)
	}
	return nil
}

package gotool

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/open-component-model/deps/internal/dep"
)

// TestTidyKeepsReleases bumps an untagged module (exp) to a commit that requires an untagged
// commit of a module the go.mod requires at a release (tools): tidy moves tools onto the
// pseudo-version, so the update is skipped unless AllowReleaseToPseudo is set.
func TestTidyKeepsReleases(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not in PATH")
	}
	const (
		toolsPseudo = "v1.0.1-0.20261126161324-9b1bd87ef490"
		expOld      = "v0.0.0-20261121134650-aaaaaaaaaaaa"
		expDrags    = "v0.0.0-20261206190424-bbbbbbbbbbbb"
		expClean    = "v0.0.0-20261207100000-cccccccccccc"
	)
	proxy := t.TempDir()
	tools := map[string]string{"a.go": "package tools\n\nconst V = 1\n"}
	publish(t, proxy, "example.com/tools", "v1.0.0", "module example.com/tools\n", tools)
	publish(t, proxy, "example.com/tools", toolsPseudo, "module example.com/tools\n", tools)
	exp := map[string]string{"a.go": "package exp\n\nconst V = 1\n"}
	expMod := func(toolsVersion string) string {
		return "module example.com/exp\n\nrequire example.com/tools " + toolsVersion + "\n"
	}
	publish(t, proxy, "example.com/exp", expOld, expMod("v1.0.0"), exp)
	publish(t, proxy, "example.com/exp", expDrags, expMod(toolsPseudo), exp)
	publish(t, proxy, "example.com/exp", expClean, expMod("v1.0.0"), exp)
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(proxy))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Cleanup(func() { _ = exec.Command("go", "clean", "-modcache").Run() })
	dir := t.TempDir()
	src := "package main\n\nimport (\n\t\"example.com/exp\"\n\t\"example.com/tools\"\n)\n\nfunc main() { _, _ = exp.V, tools.V }\n"
	mod := func(expVersion string) string {
		return "module example.com/x\n\ngo 1.21\n\nrequire (\n\texample.com/exp " + expVersion + "\n\texample.com/tools v1.0.0\n)\n"
	}
	for name, content := range map[string]string{"main.go": src, "go.mod": mod(expOld)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tidy := func(tidier Tidier, expVersion string) (map[string][]byte, error) {
		return tidier.Process(context.Background(), dir, map[string][]byte{"go.mod": []byte(mod(expVersion))}, map[string][]byte{})
	}

	_, err := tidy(Tidier{}, expDrags)
	want := "moves example.com/tools from v1.0.0 to pseudo-version " + toolsPseudo
	if skip, ok := errors.AsType[*dep.SkipError](err); !ok || skip.Reason != want {
		t.Errorf("drags tools: %v, want skip %q", err, want)
	}

	out, err := tidy(Tidier{AllowReleaseToPseudo: true}, expDrags)
	if err != nil {
		t.Fatalf("AllowReleaseToPseudo: %v", err)
	}
	if m := string(out["go.mod"]); !strings.Contains(m, "example.com/tools "+toolsPseudo) {
		t.Errorf("AllowReleaseToPseudo go.mod:\n%s", m)
	}

	if _, err := tidy(Tidier{}, expOld); err != nil {
		t.Errorf("unchanged go.mod: %v", err)
	}
	// exp itself moves from one pseudo-version to a newer one: that is the update.
	if _, err := tidy(Tidier{}, expClean); err != nil {
		t.Errorf("pseudo to pseudo: %v", err)
	}
}

func TestReleasesToPseudo(t *testing.T) {
	const pseudo = "v1.0.1-0.20261126161324-9b1bd87ef490"
	for name, tt := range map[string]struct {
		before, after string
		want          []string
	}{
		"none": {
			before: "module x\n\nrequire a.com/a v1.0.0\n",
			after:  "module x\n\nrequire a.com/a v1.1.0\n",
		},
		"indirect, sorted": {
			before: "module x\n\nrequire (\n\tb.com/b v1.0.0 // indirect\n\ta.com/a v1.0.0\n)\n",
			after:  "module x\n\nrequire (\n\ta.com/a " + pseudo + "\n\tb.com/b " + pseudo + " // indirect\n)\n",
			want: []string{
				"moves a.com/a from v1.0.0 to pseudo-version " + pseudo,
				"moves b.com/b from v1.0.0 to pseudo-version " + pseudo,
			},
		},
		"added and dropped": {
			before: "module x\n\nrequire a.com/a v1.0.0\n",
			after:  "module x\n\nrequire b.com/b " + pseudo + "\n",
		},
		"already pseudo": {
			before: "module x\n\nrequire a.com/a v0.0.0-20261121134650-aaaaaaaaaaaa\n",
			after:  "module x\n\nrequire a.com/a v0.0.0-20261206190424-bbbbbbbbbbbb\n",
		},
		// listed twice (a merge leftover): the go command already selects the pseudo-version
		"duplicate": {
			before: "module x\n\nrequire a.com/a v1.0.0\n\nrequire a.com/a " + pseudo + "\n",
			after:  "module x\n\nrequire a.com/a " + pseudo + "\n",
		},
		"replace": {
			before: "module x\n\nrequire a.com/a v1.0.0\n\nreplace a.com/a => a.com/a v1.0.0\n",
			after:  "module x\n\nrequire a.com/a v1.0.0\n\nreplace a.com/a => a.com/a " + pseudo + "\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			moves, err := releasesToPseudo([]byte(tt.before), []byte(tt.after))
			var got []string
			for _, m := range moves {
				got = append(got, m.String())
			}
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("releasesToPseudo = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
	if _, err := releasesToPseudo([]byte("require a.com/a\n"), nil); err == nil {
		t.Error("want error for an invalid go.mod")
	}
	if _, err := releasesToPseudo([]byte("module x\n"), []byte("require a.com/a\n")); err == nil {
		t.Error("want error for an invalid tidied go.mod")
	}
}

// TestTidyKeepsReleasesUntidyBase: the base go.mod is untidy, exp already requires an untagged
// tools commit while go.mod still says tools v1.0.0. An update that does not move tools (c)
// is not blamed for tidy's fix-up of the base.
func TestTidyKeepsReleasesUntidyBase(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not in PATH")
	}
	const (
		toolsPseudo = "v1.0.1-0.20261126161324-9b1bd87ef490"
		expDrags    = "v0.0.0-20261206190424-bbbbbbbbbbbb"
	)
	proxy := t.TempDir()
	tools := map[string]string{"a.go": "package tools\n\nconst V = 1\n"}
	publish(t, proxy, "example.com/tools", "v1.0.0", "module example.com/tools\n", tools)
	publish(t, proxy, "example.com/tools", toolsPseudo, "module example.com/tools\n", tools)
	publish(t, proxy, "example.com/exp", expDrags, "module example.com/exp\n\nrequire example.com/tools "+toolsPseudo+"\n",
		map[string]string{"a.go": "package exp\n\nconst V = 1\n"})
	writeModule(t, proxy, "example.com/c", "v1.0.0")
	writeModule(t, proxy, "example.com/c", "v1.1.0")
	t.Setenv("GOPROXY", "file://"+filepath.ToSlash(proxy))
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Cleanup(func() { _ = exec.Command("go", "clean", "-modcache").Run() })
	dir := t.TempDir()
	src := "package main\n\nimport (\n\tc \"example.com/c\"\n\t\"example.com/exp\"\n\t\"example.com/tools\"\n)\n\nfunc main() { _, _, _ = c.V, exp.V, tools.V }\n"
	mod := func(cVersion string) string {
		return "module example.com/x\n\ngo 1.21\n\nrequire (\n\texample.com/c " + cVersion + "\n\texample.com/exp " + expDrags + "\n\texample.com/tools v1.0.0\n)\n"
	}
	for name, content := range map[string]string{"main.go": src, "go.mod": mod("v1.0.0")} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := Tidier{}.Process(context.Background(), dir, map[string][]byte{"go.mod": []byte(mod("v1.1.0"))}, map[string][]byte{})
	if err != nil {
		t.Fatalf("update of c, which does not move tools: %v", err)
	}
	if m := string(out["go.mod"]); !strings.Contains(m, "example.com/c v1.1.0") {
		t.Errorf("go.mod:\n%s", m)
	}
	// A base go.mod that cannot be tidied keeps the skip: the move cannot be told apart.
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/x\n\ngo 1.21\n\nrequire example.com/tools v9.9.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Tidier{}.Process(context.Background(), dir, map[string][]byte{"go.mod": []byte(mod("v1.1.0"))}, map[string][]byte{})
	if _, ok := errors.AsType[*dep.SkipError](err); !ok {
		t.Errorf("untidyable base: %v, want skip", err)
	}
}

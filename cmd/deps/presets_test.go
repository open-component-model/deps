package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/open-component-model/deps/internal/renovate"
)

// Only an exact release tag names the presets file of a build; git describe output (other
// commits, a dirty tree), Go pseudo-versions and Go's +dirty module version of a tagged
// checkout with local changes do not exist upstream as tags.
func TestReleaseTag(t *testing.T) {
	for v, want := range map[string]bool{
		"v0.21.0": true, "v0.21.0-rc.1": true, "dev": false, "(devel)": false, "": false,
		"v0.20.0-3-g1a2b3c4": false, "v0.20.0-3-g1a2b3c4-dirty": false, "v0.21.0-dirty": false,
		"v0.21.0+dirty": false, "v0.21.0-rc.1+dirty": false, "v0.21.1-0.20261216120000-1a2b3c4d5e6f": false,
	} {
		if got := releaseTag(v); got != want {
			t.Errorf("releaseTag(%q) = %v, want %v", v, got, want)
		}
	}
}

// The presets file the release archives (renovate/ beside the binary) and the packages
// (<prefix>/share/deps/renovate/) ship is used before any download, pinned to the digest of the
// file the binary was built with; $DEPS_RENOVATE_PRESETS overrides both, unpinned.
func TestPresetsFor(t *testing.T) {
	noEnv := func(string) string { return "" }
	for _, layout := range []struct{ exe, presets string }{
		{"deps", "renovate/presets.json"},
		{"bin/deps", "share/deps/renovate/presets.json"},
	} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{layout.presets: "{}"})
		p := presetsFor(noEnv, filepath.Join(dir, layout.exe), nil)
		if p.Source != filepath.Join(dir, filepath.FromSlash(layout.presets)) || p.SHA256 != renovate.PresetsSHA256 {
			t.Errorf("%s: source %s, sha256 %q", layout.exe, p.Source, p.SHA256)
		}
	}
	if p := presetsFor(noEnv, filepath.Join(t.TempDir(), "deps"), nil); !strings.HasPrefix(p.Source, "https://raw.githubusercontent.com/open-component-model/deps/") || p.SHA256 != renovate.PresetsSHA256 {
		t.Errorf("nothing shipped: source %s, sha256 %q", p.Source, p.SHA256)
	}
	env := func(k string) string {
		if k == renovate.PresetsEnv {
			return "/mirror/presets.json"
		}
		return ""
	}
	if p := presetsFor(env, "", nil); p.Source != "/mirror/presets.json" || p.SHA256 != "" {
		t.Errorf("env: source %s, sha256 %q", p.Source, p.SHA256)
	}
}

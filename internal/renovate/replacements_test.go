package renovate

import (
	"slices"
	"strings"
	"testing"

	"github.com/open-component-model/deps/internal/config"
)

func TestLoadReplacements(t *testing.T) {
	nuget, _, _ := strings.Cut(config.ReplacementsSkipped[0], "[") // the nuget preset deps cannot apply
	allNotes := "info replacements:all: deps' built-in replacements cover it (builtins.replacements: true)" +
		"|info replacements:all: deps cannot apply " + config.ReplacementsSkipped[0]
	tests := []struct {
		name, src string
		on        bool
		rules     string
		prefix    bool   // rules are only the first translated rules
		notes     string // the replacement notes, joined by |
	}{
		{
			name:  "no replacements preset switches the built-in list off",
			src:   `{}`,
			rules: strings.TrimPrefix(defaultExclusions, "\n"),
		},
		{
			name:  "replacements:all keeps the built-in list",
			src:   `{extends: ['replacements:all']}`,
			on:    true,
			rules: strings.TrimPrefix(defaultExclusions, "\n"),
			notes: allNotes,
		},
		{
			name: "config:recommended extends replacements:all",
			src:  `{extends: ['config:recommended']}`,
			on:   true,
			rules: `  - # :semanticPrefixFixDepsChoreOthers packageRules[0]
    names: ['**']
    commitType: chore`,
			prefix: true,
			notes:  allNotes,
		},
		{
			name:  "single presets next to replacements:all are covered",
			src:   `{extends: ['replacements:all', 'replacements:clang-format-to-maintenance-fork', 'replacements:k8s-registry-move']}`,
			on:    true,
			rules: strings.TrimPrefix(defaultExclusions, "\n"),
			notes: "info replacements:all: deps' built-in replacements cover it (builtins.replacements: true)" +
				"|info replacements:all: deps cannot apply " + config.ReplacementsSkipped[0] +
				"|info replacements:clang-format-to-maintenance-fork: deps' built-in replacements cover it (builtins.replacements: true)" +
				"|info replacements:k8s-registry-move: deps' built-in replacements cover it (builtins.replacements: true)",
		},
		{
			name: "single presets become rules",
			src:  `{extends: ['replacements:k8s-registry-move', 'replacements:cpx-to-maintenance-fork', 'replacements:` + nuget + `', 'replacements:nope']}`,
			rules: `  - # replacements:k8s-registry-move
    managers: [docker, gitlabci, kustomize, terraform, devcontainer, bitbucket-pipelines, woodpecker, crow, droneci, circleci, azure-pipelines, cloudbuild, velaci, buildkite, quadlet, crossplane, tekton]
    names: [/^k8s\.gcr\.io/.+$/]
    replacementName: registry.k8s.io/
    replacementPrefix: k8s.gcr.io/
  - # replacements:cpx-to-maintenance-fork
    managers: [npm]
    names: [cpx]
    replacementName: cpx2
    replacementVersion: 2.0.0` + defaultExclusions,
			notes: "info replacements:k8s-registry-move: translated into rules from deps' built-in replacements" +
				"|info replacements:cpx-to-maintenance-fork: translated into rules from deps' built-in replacements" +
				"|warn replacements:" + nuget + ": deps cannot apply " + config.ReplacementsSkipped[0] + "; skipped" +
				"|warn replacements:nope: not in deps' built-in replacements; skipped",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := load(t, tt.src)
			if err != nil {
				t.Fatal(err)
			}
			want := "\n  replacements: false\n"
			if tt.on {
				want = "\n  replacements: true\n"
			}
			if !strings.Contains(string(res.YAML), want) {
				t.Errorf("want %q in\n%s", want, res.YAML)
			}
			if got := section(t, res, "rules"); got != tt.rules && (!tt.prefix || !strings.HasPrefix(got, tt.rules+"\n")) {
				t.Errorf("rules:\n%s\nwant:\n%s", got, tt.rules)
			}
			var got []string
			for _, n := range noteLines(res) {
				if strings.Contains(n, "replacements") {
					got = append(got, n)
				}
			}
			var wantNotes []string
			if tt.notes != "" {
				wantNotes = strings.Split(tt.notes, "|")
			}
			if !slices.Equal(got, wantNotes) {
				t.Errorf("notes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantNotes, "\n"))
			}
		})
	}
}

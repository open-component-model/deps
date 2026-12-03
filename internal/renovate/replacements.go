package renovate

import (
	"slices"
	"strings"

	"github.com/open-component-model/deps/internal/config"
)

// replacementPresets are the replacements:* presets of the resolved chain.
type replacementPresets struct {
	all     string   // the extends entry of replacements:all, "" when absent
	entries []string // extends entries of the other replacements:<name> presets, in order
	names   []string // their names
}

func (p *replacementPresets) add(entry, name string) {
	if name == "all" {
		if p.all == "" {
			p.all = entry
		}
		return
	}
	if !slices.Contains(p.names, name) {
		p.entries, p.names = append(p.entries, entry), append(p.names, name)
	}
}

// replacements translates the replacements:* presets: it returns the top-level replacements
// switch and adds the rules it needs before every other rule (Renovate merges presets first).
//
// deps' built-in list (config.Replacements) is Renovate's lib/data/replacements.json as far
// as deps can write it, behind one switch. Renovate only replaces through presets and rules:
//   - replacements:all (in config:recommended): builtins.replacements: true, as it extends every
//     preset of Renovate's replacements file, so the whole built-in list applies;
//   - only single presets: builtins.replacements: false, plus rules with replacementName for the
//     built-in entries of those presets;
//   - no replacements preset: builtins.replacements: false.
func (t *translator) replacements(p replacementPresets) bool {
	skipped := func(name string) []string {
		var out []string
		for _, s := range config.ReplacementsSkipped {
			if n, _, _ := strings.Cut(s, "["); n == name {
				out = append(out, s)
			}
		}
		return out
	}
	known := func(name string) bool {
		return slices.ContainsFunc(config.Replacements, func(r config.Replacement) bool { return r.Name == name })
	}
	if p.all != "" {
		t.n.info(p.all, "deps' built-in replacements cover it (builtins.replacements: true)")
		var seen []string
		for _, s := range config.ReplacementsSkipped {
			name, _, _ := strings.Cut(s, "[")
			if slices.Contains(seen, name) {
				continue
			}
			seen = append(seen, name)
			t.n.info(p.all, "deps cannot apply %s", strings.Join(skipped(name), "; "))
		}
	}
	for i, name := range p.names {
		e := p.entries[i]
		switch s := skipped(name); {
		case known(name) && p.all != "":
			t.n.info(e, "deps' built-in replacements cover it (builtins.replacements: true)")
		case known(name):
			t.n.info(e, "translated into rules from deps' built-in replacements")
			if len(s) > 0 {
				t.n.warn(e, "deps cannot apply %s", strings.Join(s, "; "))
			}
			t.replacementRules(e, name)
		case len(s) > 0:
			t.n.warn(e, "deps cannot apply %s; skipped", strings.Join(s, "; "))
		default:
			t.n.warn(e, "not in deps' built-in replacements; skipped")
		}
	}
	return p.all != ""
}

// replacementRules adds one rule applying each built-in entry of preset name, for its managers.
func (t *translator) replacementRules(origin, name string) {
	for _, r := range config.Replacements {
		if r.Name != name {
			continue
		}
		names := slices.Clone(r.Names)
		for _, p := range r.Patterns {
			names = append(names, "/"+p+"/")
		}
		b := omap{{"managers", slices.Clone(r.Managers)}, {"names", names}}
		if r.CurrentVersion != "" {
			b.set("currentVersion", r.CurrentVersion)
		}
		b.set("replacementName", r.To)
		if r.Version != "" {
			b.set("replacementVersion", r.Version)
		}
		if r.Prefix != "" {
			b.set("replacementPrefix", r.Prefix)
		}
		t.addRule(origin, b)
	}
}

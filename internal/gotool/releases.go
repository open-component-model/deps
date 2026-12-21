package gotool

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/open-component-model/deps/internal/dep"
)

// pseudoMove is a require that go mod tidy moved from a release onto a pseudo-version.
type pseudoMove struct{ path, from, to string }

func (m pseudoMove) String() string {
	return fmt.Sprintf("moves %s from %s to pseudo-version %s", m.path, m.from, m.to)
}

// releasesToPseudo lists the requires of the go.mod before that are on a release and that the
// go.mod after has on a pseudo-version (an untagged commit), sorted by module path; nil when
// none. Requires that were pseudo-versions already (a path listed twice counts as one if
// either is), that after adds or drops, and replace directives do not count.
func releasesToPseudo(before, after []byte) ([]pseudoMove, error) {
	b, err := modfile.ParseLax("go.mod", before, nil)
	if err != nil {
		return nil, err
	}
	a, err := modfile.ParseLax("go.mod", after, nil)
	if err != nil {
		return nil, err
	}
	released := make(map[string]string, len(b.Require))
	pseudo := map[string]bool{}
	for _, r := range b.Require {
		if module.IsPseudoVersion(r.Mod.Version) {
			pseudo[r.Mod.Path] = true
		} else {
			released[r.Mod.Path] = r.Mod.Version
		}
	}
	var moves []pseudoMove
	for _, r := range a.Require {
		if old, ok := released[r.Mod.Path]; ok && !pseudo[r.Mod.Path] && module.IsPseudoVersion(r.Mod.Version) {
			moves = append(moves, pseudoMove{r.Mod.Path, old, r.Mod.Version})
		}
	}
	slices.SortFunc(moves, func(x, y pseudoMove) int { return strings.Compare(x.path, y.path) })
	return moves, nil
}

// releaseSkip returns the skip of a tidy of the module in dir that moved a require of the
// patched go.mod mod onto a pseudo-version (tidied: the result), or nil. A move that tidy of
// the unpatched go.mod (dir's, with sum) makes as well is the base's, not the update's: the
// build list of an untidy go.mod already has the pseudo-version. That second tidy only runs
// when the patched one moved something; when it fails, every move counts.
func releaseSkip(ctx context.Context, dir string, mod, tidied, sum []byte) (*dep.SkipError, error) {
	moves, err := releasesToPseudo(mod, tidied)
	if err != nil || len(moves) == 0 {
		return nil, err
	}
	if base, err := baseMoves(ctx, dir, sum); err != nil {
		slog.DebugContext(ctx, "go mod tidy of the unpatched go.mod failed; counting every move to a pseudo-version", "dir", dir, "err", err)
	} else {
		moves = slices.DeleteFunc(moves, func(m pseudoMove) bool { return base[m.path] })
	}
	if len(moves) == 0 {
		return nil, nil
	}
	parts := make([]string, len(moves))
	for i, m := range moves {
		parts[i] = m.String()
	}
	return &dep.SkipError{Reason: strings.Join(parts, "; ")}, nil
}

// baseMoves tidies dir's go.mod (with sum) in a temporary directory and returns the paths of
// the requires that tidy moves from a release onto a pseudo-version.
func baseMoves(ctx context.Context, dir string, sum []byte) (map[string]bool, error) {
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "deps-tidy-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	tidied, _, _, err := tidyIn(ctx, tmp, dir, mod, sum, nil)
	if err != nil {
		return nil, err
	}
	moves, err := releasesToPseudo(mod, tidied)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]bool, len(moves))
	for _, m := range moves {
		paths[m.path] = true
	}
	return paths, nil
}

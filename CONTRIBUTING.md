# Contributing to deps

For the general contribution process (fork-and-pull workflow, code of conduct and more), see the
[central contributing guide](https://ocm.software/community/contributing/).

## Developer Certificate of Origin

Every commit of a pull request must carry a `Signed-off-by:` trailer, which certifies the
[Developer Certificate of Origin](https://developercertificate.org):

```sh
git commit -s -m "fix: do not drop the lockfile comment"
```

The `DCO` check on the pull request enforces this. Commits created by the dependency and release
bots are exempt. If you forgot the trailer, add it with `git commit --amend -s` (or
`git rebase --signoff <base>` for several commits) and force-push the branch.

Commit subjects follow [Conventional Commits](https://www.conventionalcommits.org) (`feat:`, `fix:`,
`perf:`, `docs:`, `ci:`, `chore:`, …); the release notes and `CHANGELOG.md` are generated from them
([`cliff.toml`](cliff.toml)).

## Prerequisites

- **Go** at the version in [`go.mod`](go.mod)
- **[Task](https://taskfile.dev)** — runs every build, test and lint command
- `git`, and `xz` for the release archives

Everything else (golangci-lint, nfpm, syft, git-cliff) is pinned in [`.env`](.env) and installed
on demand by the Taskfile into `${TMPDIR:-/tmp}/deps-tools`.

## Checks

```sh
task check   # lint, gofmt, go mod tidy and the generated docs (docs:check)
task cover   # race tests with the coverage gate (90%)
task ci      # both plus replacements:check, as CI runs them
```

`task check` fails if `deps.schema.json` or `docs/reference/*.md` are stale: they are generated from
the code, so run `task docs` after changing flags, config keys, managers or datasources, and commit
the result. Never edit the generated files by hand.

`task replacements:check` (network) fails if `internal/config/renovate-replacements.json` differs
from Renovate's `lib/data/replacements.json` at the `RENOVATE_VERSION` pinned in `.env`, or if the
generated list beside it is stale. deps opens a PR for each Renovate release; run
`task replacements:update` in that PR and commit both files.

## Pull requests

- The `check`, `test`, `trivy` and `DCO` checks must pass; a maintainer review is required.
- Branch protection does not allow maintainer topic branches in this repository: open pull requests
  from a fork.
- [`docs/design.md`](docs/design.md) is the architecture reference; keep it current when behaviour
  changes.

## Releases

Releases are cut by maintainers with the `tag` workflow; see
[Releases (maintainers)](docs/ci.md#releases-maintainers).

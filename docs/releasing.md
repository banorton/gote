# Releasing gote

How to cut a release. Keep this file current: when a release teaches you
something (a new check, a new trap), add it here in the same PR as the fix.

## Versioning

- Tags are `vMAJOR.MINOR.PATCH` and are created from `main` only.
- Patch: bug fixes, docs, test or CI changes.
- Minor: new features. Breaking changes also ship as a minor release with a
  **Breaking changes** section in the release notes. gote stays on major
  version 1 on purpose: a `v2` tag would force the module path to
  `github.com/banorton/gote/v2`, and gote exposes no importable packages
  (everything is under `internal/`), so the version number protects no API
  consumer.
- Never move or reuse a tag after its release exists. If a release is broken,
  fix it on `main` and cut the next patch.

## 1. Land the changes

Every change reaches `main` through a pull request:

```sh
git switch -c <branch> origin/main
# commit (Conventional Commits), then
git push -u origin <branch>
gh pr create --base main --head <branch> --title "..." --body "..."
```

CI (`.github/workflows/ci.yml`) runs on the PR: Go tests on ubuntu and macos,
the race detector, the offline Linux container run, cross builds, the web
bundle check, the Playwright e2e suite, and a vulnerability scan
(govulncheck on source and on the built binary, plus `npm audit`). A known
vulnerability blocks the release. Merge only when every check is
green:

```sh
gh pr checks <number>
gh pr merge <number> --merge --delete-branch
```

Local equivalents, useful before pushing:

| Check | Command |
|---|---|
| Go tests | `CGO_ENABLED=0 go test -count=1 ./...` (`-short` skips the slow ones) |
| Committed web bundle matches source | `make web-check` |
| Browser e2e | `make e2e` |
| Cross builds | `make cross` |
| Linux, no network (Docker) | `make test-linux` |

## 2. Tag

```sh
git switch main
git fetch origin
git merge --ff-only origin/main
test "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)"   # never tag an unsynced main
git status --short                                               # must be empty
git tag -a vX.Y.Z -m "gote vX.Y.Z"
git push origin vX.Y.Z
```

## 3. Let CI publish

Pushing a `v*` tag runs the full CI pipeline. When every test job passes, the
`release` job builds `gote-{darwin,linux}-{amd64,arm64}` with the tag as the
version, writes `SHA256SUMS`, and creates the GitHub release with generated
notes.

```sh
gh run list --branch vX.Y.Z --limit 1
gh run watch <run-id>
```

If a test job fails, no release is created. Fix the problem on `main`
through a PR, then tag the next patch version.

## 4. Verify

```sh
gh release view vX.Y.Z --json assets -q '.assets[].name'
d=$(mktemp -d)
gh release download vX.Y.Z -p "gote-$(go env GOOS)-$(go env GOARCH)" -p SHA256SUMS -D "$d"
# macOS: shasum -a 256 -c SHA256SUMS; Linux: sha256sum -c --ignore-missing SHA256SUMS
(cd "$d" && sha256sum -c --ignore-missing SHA256SUMS && chmod +x gote-* && ./gote-* --version)
gh attestation verify "$d"/gote-* --repo banorton/gote
```

The binary must print `gote vX.Y.Z`, and `gh attestation verify` must report
the build provenance signed by this repository's `ci.yml` workflow. On macOS
`sha256sum` is not installed by default and `shasum -a 256 -c` has no
`--ignore-missing`: check the one line by hand, for example
`grep "gote-$(go env GOOS)-$(go env GOARCH)" SHA256SUMS | shasum -a 256 -c`.

## 5. Release notes

The generated notes list merged PRs. Add a short summary at the top, and a
**Breaking changes** section whenever behavior, stored data or command output
changed incompatibly (what changed, what users must do):

```sh
gh release view vX.Y.Z --json body -q .body > notes.md
# edit notes.md
gh release edit vX.Y.Z --notes-file notes.md
```

## 6. After the release

- Install from source: `git pull && make build`. Release binaries:
  `gote update`, which also restarts an idle running server on the new
  version. With a browser note/editor tab open (`web_clients > 0`) it keeps the
  old server, which restarts on the next command (version handshake). A server
  older than this feature does not report `web_clients`, so updating from it
  restarts even with a tab open.
- If commands, flags, output or frontmatter changed, the docs already had to
  match before merge (the README, `skill/gote/SKILL.md` and
  `skill/template/SKILL.md` are test-checked). Agent skills built from the
  template outside this repo may need the same update.

## Ongoing vulnerability checks

- CI's `vuln` job gates every PR and release.
- `.github/workflows/vuln-daily.yml` rescans `main` every day at 11:00 UTC
  (latest govulncheck, so new advisories surface without a commit); GitHub
  emails on failure.
- Dependabot alerts and security updates are enabled for the repository.
- A Claude Code cloud routine ("gote daily vulnerability fix", 12:00 UTC)
  scans and, if anything is found, opens a `vuln/<date>` PR with the fix (or
  an issue if it can't make everything green). It never merges, tags or
  releases; cut the release with this document as usual.

## Traps

- `web/dist` is committed. Any change under `web/src` needs `make web`; CI
  fails if the bundle doesn't match the source.
- `skill/gote/SKILL.md` examples are compared against real output. Regenerate
  them with `skill/capture.sh <gote-binary>` (it pins `TZ=UTC` and fixture
  mtimes) and paste the changed blocks.
- Timing budgets in `e2e/` triple when `CI` is set; `make test-linux` passes
  `CI` into the container.
- Unix socket paths are limited to about 104 bytes. Tests keep state in short
  `/tmp` directories.
- Tests that check mtime-based conflict detection must backdate the file
  first: in CI containers two quick writes can share one timestamp tick.
  (v1.3.0 failed its release run on exactly this.)
- Keep the `go` directive in `go.mod` on the latest Go patch release: CI
  builds release binaries with that exact version. Check with
  `go run golang.org/x/vuln/cmd/govulncheck@latest -mode=binary <built gote>`.
- A killed server can linger as a zombie in containers. Tests treat zombies as
  dead (`e2e/main_test.go`).
- `go install github.com/banorton/gote/cmd/gote@vX.Y.Z` builds report version
  `dev` (no ldflags). Release binaries and `make build` report the tag.

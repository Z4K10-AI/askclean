# Contributing to askclean

Thank you for helping. askclean runs on other people's computers and can
delete their files, so the bar is simple: **a change must never make it
possible to lose data without a clear, informed "yes" from the person.**
Read the safety rules in [docs/DESIGN.md](docs/DESIGN.md#safety-rules-non-negotiable-every-package-must-respect-them)
before you start. They are not negotiable, and every package follows them.

## Building and testing

You need [Go](https://go.dev/dl/), the version named in `go.mod` or newer.
Nothing else: askclean is pure Go (no cgo), and its only dependency is
`golang.org/x/sys`.

```sh
git clone https://github.com/Z4K10-AI/askclean.git
cd askclean

go build ./cmd/askclean        # builds ./askclean (askclean.exe on Windows)
./askclean --dry-run           # try it; --dry-run never changes anything

go test ./...                  # run the tests
go test -race ./...            # with the race detector (needs cgo on Linux)
go vet ./...
gofmt -l .                     # must print nothing
```

askclean is built for macOS, Linux, Windows and FreeBSD. Before you open a
pull request, check that the other systems still compile:

```sh
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 \
              windows/amd64 windows/arm64 freebsd/amd64 freebsd/arm64; do
  GOOS=${target%/*} GOARCH=${target#*/} CGO_ENABLED=0 go vet ./... || echo "FAILED: $target"
done
```

CI runs all of this on every pull request (see
[.github/workflows/ci.yml](.github/workflows/ci.yml)).

### Rules for code

- **Tests never touch real data.** No test may read or change the real home
  folder's contents, the real Trash / Recycle Bin, or the real settings
  folder. Use `t.TempDir()`, and make folders injectable through unexported
  variables or functions so a test can point them at a temporary folder.
- **No new dependencies** and no cgo. If you think one is needed, open an
  issue first.
- **OS-specific code goes in OS-specific files** (`_windows.go`,
  `_darwin.go`, `_linux.go`, or build tags). Keep the logic in untagged
  files where possible, so it is tested on every system.
- **Never follow symbolic links** when measuring, copying or deleting.
- **Write doc comments in plain English.** Many askclean users are not
  programmers, and the comments often end up as the words they read.

## Adding a rule

Rules are askclean's knowledge of what takes up space. They live in
`internal/rules`:

| File | Rules for |
| --- | --- |
| `catalog_mac.go` | macOS |
| `catalog_win.go` | Windows |
| `catalog_linuxbsd.go` | Linux and FreeBSD (the other BSDs share them) |
| `catalog_common.go` | things that exist on several systems (browser caches, developer tool caches, emulators, ...), plus project build folders |

### The accuracy bar

A wrong rule is worse than a missing one, because people trust what askclean
tells them. Only add a rule if all of these are true:

- **You are sure what the folder is**, and that nothing else is commonly
  stored there.
- **You are sure about `Regen`.** `RegenYes` means the app recreates it by
  itself, with no action from the person and nothing personal lost. If
  you are not sure it comes back, it is not `RegenYes`.
- **The risk is honest.** If deleting it loses anything the person might
  care about (logins, offline files, settings, a long re-download), it is
  `RiskCaution`. If it is personal or can't be recreated, it is
  `RiskCareful`. When in doubt, choose the more careful one.
- **It never points at personal documents**, and never at a protected
  location (see the safety rules).
- **It is AdviceOnly if it needs admin rights or the app's own command.**
  For example, Docker images should be cleaned with `docker system prune`,
  not by deleting files under Docker's feet. Set `AdviceOnly: true` and put
  the exact command or setting in `Advice`.

In the pull request, say how you know: link to the app's documentation, or
describe how you checked that the folder comes back after deleting it.

### Every rule explains itself

Each rule must have `What`, `Effect` and `Reason`, written for someone who
is not technical:

- **What**: what this is, in plain words. "Build products, indexes and
  logs Xcode keeps for every project you have opened."
- **Effect**: what happens if it is deleted, including what is lost and
  what comes back. "Xcode rebuilds what it needs the next time you build a
  project; that first build and indexing are slower."
- **Reason**: why askclean recommends what it recommends. "Pure cache, and
  it often grows to tens of GB from projects you no longer work on."
- **Advice** (optional): extra steps, such as "Quit Xcode first", or, for
  `AdviceOnly` rules, the exact command or setting to use.

Use short sentences and no jargon, and don't oversell: say "usually" when it
is usually.

### The fields of a Rule

```go
mac(Rule{
    ID: "mac-xcode-deriveddata", Title: "Xcode build cache (DerivedData)",
    Paths:    []string{"~/Library/Developer/Xcode/DerivedData"},
    Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
    What:   "Build products, indexes and logs Xcode keeps for every project you have opened.",
    Effect: "Xcode rebuilds what it needs the next time you build a project; that first build and indexing are slower.",
    Reason: "Pure cache, and it often grows to tens of GB from projects you no longer work on.",
    Advice: quit("Xcode"),
}),
```

| Field | Meaning |
| --- | --- |
| `ID` | Stable kebab-case name, e.g. `mac-xcode-deriveddata`. It is part of each item's key, which is used to resume saved checklists, so **never change it after a release**. |
| `Title` | Short name people recognise, e.g. "Chrome cache". |
| `Group` | Set when the rule can find many items (with `Each`), so the checklist numbers them #9a, #9b, ... |
| `OS` | The systems (GOOS values) the rule applies to. The `mac(...)`-style helpers in each file fill this in. |
| `Paths` | Where to look. Each starts with `~`, an environment variable (`$XDG_CACHE_HOME`, `%LOCALAPPDATA%`, ...) or `/`, followed by `/` and a relative part with forward slashes. Segments may use `*`, `?` and `[abc]`. Symbolic links are never matched or followed. A rule without `Paths` is a tip that only `askclean rules` shows. |
| `Exclude` | Base-name patterns to skip, e.g. folders that a more specific rule explains better. |
| `Kind` | `AnyKind`, `DirKind` (folders only) or `FileKind` (files only). |
| `Each` | `true`: one checklist item per match (every emulator, every installer). `false`: one item covering all matches. |
| `Label` | For `Each` rules, names the item for one path. If not set, the base name is used. |
| `Category` | Table column: `CatCache`, `CatBuild`, `CatInstaller`, `CatLogs`, `CatTrash`, `CatVM`, `CatApp`, `CatMedia`, ... |
| `Risk` | `RiskSafe`, `RiskCaution` or `RiskCareful` (see the accuracy bar). |
| `Regen` | `RegenYes`, `RegenPartly`, `RegenNo` or `RegenUnknown`. |
| `Recommend` | `RecDelete`, `RecKeep`, `RecMove`, `RecReview` (no opinion) or `RecAdvice` (askclean will not delete it; follow `Advice`). |
| `What`, `Effect`, `Reason`, `Advice` | The explanation (see above). |
| `AdviceOnly` | `true` if askclean must not delete it itself. |
| `MinSize` | Replaces the minimum size for this rule only. |

Project build folders (`node_modules`, `target`, `.venv`, ...) use
`ProjectRule`. It has the same explanation fields, plus `Names` (folder
names to look for), `Markers` (files that must exist next to the folder,
such as `package.json` for `node_modules`) and `Inside` (files that must
exist inside it, such as `pyvenv.cfg` for a Python virtual environment).
Markers stop askclean from treating any folder that happens to be named
`build` as junk. Always give a project rule a marker.

### Testing a rule

- Add or extend a table-driven test in `internal/rules` that builds the
  folder layout in `t.TempDir()` and checks that `Detect` finds it, and also
  checks something it must *not* match.
- Try it on a real machine with `askclean rules` (the explanation reads
  well) and `askclean scan` (it finds the right thing). Neither command
  changes anything.

## Pull requests

- Keep each pull request to one topic, and explain *why* as well as *what*.
- Make sure `go test ./...`, `go vet ./...` and `gofmt -l .` are clean, and
  the cross-compile loop above passes.
- If your change touches deleting, moving, the Trash or protected paths,
  say so at the top of the description so it gets a careful review.

## Releases (maintainers)

Releases are built by [GoReleaser](https://goreleaser.com) when a version
tag is pushed:

```sh
git tag -a v1.2.3 -m "askclean v1.2.3"
git push origin v1.2.3
```

The [release workflow](.github/workflows/release.yml) first runs every CI
check on the tagged commit: the tests on Linux, macOS and Windows, the
install-script tests, `govulncheck` and the snapshot build. Only if all of
them pass does it build every platform with the newest Go 1.26 patch
release (the Mac programs with Go 1.24.13, the last Go for macOS 11), write `checksums.txt`, publish the GitHub release and sign a build
provenance attestation for every archive. The install scripts pick up the
new version automatically. To try the packaging locally without publishing:
`goreleaser release --snapshot --clean`.

Keeping it up to date:

- The workflows pin every action to a full commit SHA. Dependabot proposes
  updates; check the action's changes before merging one.
- `GO_VERSION` in both workflows names the Go version (`1.26.x`: always its
  newest patch release). A new Go version can drop old systems: then also
  update the table under "What you need" in the README and the checks in
  `install.sh` (`check_os_version`) and `install.ps1`.
- The Mac programs are built with Go 1.24.13 (`.goreleaser.yaml`), the last
  Go that runs on macOS 11 Big Sur, so `go.mod` says `go 1.24.0` and CI also
  runs the tests with Go 1.24.13 on macOS: don't use standard library
  functions newer than Go 1.24, or a newer `golang.org/x/sys` (v0.41.0 is the
  last for Go 1.24). Go 1.24 gets no more fixes, so `release.yml` checks the
  Mac build with `govulncheck` under Go 1.24.13 and stops on any issue not
  on its reviewed list.
- The GoReleaser version is pinned in `release.yml` and `ci.yml`; raise both
  together.

### Checking a release by rebuilding it

Releases are reproducible: the same commit built with the same Go version
gives byte-for-byte the same archives, whoever builds them and wherever.
The program's `askclean version` date is the commit's date, and every file
in the archives gets the commit's time and the same owner and permissions.
To check a release (Go version from `go version askclean`, or the release
workflow's log):

```sh
git checkout v1.2.3
goreleaser release --clean --skip=publish
cat dist/checksums.txt   # the same as the release's checksums.txt
```

CI builds every commit twice in different folders and fails if the two
differ.

### Testing the install scripts

`install.sh` and `install.ps1` are tested end to end against a fake GitHub,
without going online and without touching your home folder, shell settings
or PATH:

```sh
sh .github/installer-tests/test-install.sh
```

```powershell
go build -ldflags "-X main.version=9.9.9" -o askclean.exe ./cmd/askclean
powershell -NoProfile -ExecutionPolicy Bypass -File .github\installer-tests\test-install.ps1 -Exe askclean.exe
```

CI runs them on Linux and macOS, and on Windows with both Windows
PowerShell 5.1 and PowerShell 7. A change to either installer should come
with a case there.

## Security

Please don't report security problems in public issues. See
[SECURITY.md](SECURITY.md).

## License

By contributing, you agree that your contributions are licensed under the
[MIT License](LICENSE).

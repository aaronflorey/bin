# Testing

## Primary test command

```bash
go test ./...
```

This is also the command used by CI (`.github/workflows/build.yml`).

Additional CI verification runs:

```bash
go test -race ./...
go test -coverprofile=coverage.out ./...
```

## Related checks

```bash
mise run fmt
mise run tidy
mise run lint
mise run verify
mise run coverage
```

`mise run fmt` runs `gofmt -w -s ./.` and `mise run tidy` runs `go mod tidy` when you need to fix local drift. `mise run lint` is non-mutating and runs `gofmt -l -s ./.` plus `go vet ./...`. `mise run verify` is also non-mutating: it adds `go mod download`, `go mod tidy -diff`, and `golangci-lint run`. `mise run coverage` writes `coverage.out` in the repo root.

## What the test suite covers

- Command behavior, fetched-stream cleanup, and run-cache containment in `cmd/*_test.go`
- Config path resolution and hook execution in `pkg/config/*_test.go`
- Provider normalization, untrusted remote-name rejection, and asset selection in `pkg/providers/*_test.go`
- Portable executable-name and archive-member validation in `pkg/assets/*_test.go`
- System package support in `pkg/systempackage/*_test.go`
- Managed completion sync, bounded native generation, ownership cleanup, and
  automatic-refresh policy in `cmd/*_test.go` and `pkg/assets/*_test.go`

## Managed-completion native smoke expectations

Completion tests use a controlled helper executable and disposable config,
install, and temporary directories. They must not fetch a live release, use a
privileged package operation, read a developer config, or alter persistent
shell startup files.

When exercising shell loading outside the Go suite, use a disposable `HOME` and
`BIN_CONFIG` and configure the shell explicitly. The isolated smoke expectation
is that Bash can source the owned Bash file, Zsh has the owned Zsh directory in
`fpath` before `compinit` and accepts a file whose first line is `#compdef
<command>`, and Fish has the owned Fish directory in `fish_complete_path`. Do
not rely on a developer's shell initialization or completion directories.

The workflow runs the Go suite on `ubuntu-latest`, `macos-latest`, and
`windows-latest`; its race and coverage suites remain on `ubuntu-latest`. This
provides native Linux, macOS, and Windows Go-suite evidence; the Windows job
covers runtime-path, executable, and process behavior without live installs.
The isolated shell-loading subtests skip and report unavailable shells as
untested; unavailable platforms are likewise untested.

## CI smoke coverage

The GitHub Actions workflow also runs install and action smoke tests for:

- provider installs from GitHub release assets
- system-package installs
- pinned installs
- the composite GitHub Action (`action.yml`)

## Installation reliability workflows

Every pull request runs the pinned compatibility fixtures through `go test
./...` on Linux, macOS, and Windows. The release workflow repeats that matrix on
the exact branch revision and waits for it before release-please can publish a
tag or release. The Linux build job captures JSON from a fresh run of
`TestCompatibilityCorpus` and reports actual passes over attempted cases by
target, recorded packaging pattern, batch, and resolution path. The summary
lists failures and skipped, blocked, or missing cases as unverified, and counts
the two explicit DMG selections separately. It also keeps manifest expectations
(default resolutions, ambiguities assisted with `--select`, and refusals) apart
from observed Go test results. These tests exercise release selection and
payload resolution, not installs or lifecycle operations. The
[compatibility manifest](../pkg/assets/testdata/compatibility/manifest.json)
contains the individual releases and expectations. The live release checks do
not gate ordinary pull requests.

`.github/workflows/install-reliability.yml` runs weekly and on manual dispatch.
Its discovery job uses GitHub repository/release metadata to select ten
previously unseen repositories with downloadable release assets, then invokes
`bin inspect --json` against each exact latest tag. It never checks out or runs
the projects' code. The summary records each inspect status and diagnostic,
counts resolved, unresolved, and provider/infrastructure failures against the
selected denominator, compares latest tags for repositories in
`pkg/assets/testdata/compatibility/manifest.json`, and inspects only changed
pinned releases. A failed or invalid inspect is not counted as resolved.

Those figures describe read-only artifact resolution. They do not establish
that an install flag works, the bundle or executable can be published, or a
lifecycle operation succeeds. The separate macOS Tart smoke installs the
pinned 2.43.0 app release into a fresh hosted runner, checks the exact source
asset, bundle and app record, deletes that verified bundle and runs `ensure`
in a new process, then removes it. It also installs the unpinned repository
URL with `--package-type app` and checks the installed version against the
GitHub latest tag before and after installation to account for a release
changing mid-run. Neither Tart executable is run.
Weekly repository history uses the GitHub Actions cache and can be evicted, so
it is a rotation aid rather than a permanent ledger; the checked-in manifest is
the durable pinned corpus. Keep live provider availability separate from the
deterministic PR and release gates.

The `selection-eval` job measures asset selection on releases the pinned corpus
does not hold. `.github/scripts/release-sample.mjs` samples the latest releases
of repositories returned by GitHub search, and `TestSelectionEval` compares the
resolver with an independent name scorer for Linux amd64 and arm64, macOS arm64,
and Windows amd64. A target fails when the resolver refuses enough of the
releases the scorer can resolve to leave its resolved share below
`BIN_SELECTION_MIN_RESOLVED` percent (default 90). Run it with
`GITHUB_TOKEN="$(gh auth token)" mise run selection-eval`. `differs` lines, where
the two picked different assets, do not fail the test; review them for wrong
selections.

The installer script (`install.sh`) always installs the latest published
release, so its smoke test (`.github/workflows/install-script.yml`) runs when the
script changes and after each release has finished uploading assets.

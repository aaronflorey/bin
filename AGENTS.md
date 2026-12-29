# AGENTS.md

## Project overview

`bin` is a cross-platform Go 1.24 CLI for installing and managing binaries from release providers, Docker images, `go install`, generic URLs, and selected system-package artifacts. Cobra commands orchestrate provider lookup, asset selection, installation lifecycle, and persistent JSON config. The repository also ships a dependency-free Node 20 composite GitHub Action and a POSIX installer script.

## Source of truth

- Tool versions and local tasks: `mise.toml`
- Lint policy: `.golangci.yml`
- Git hooks: `hk.pkl`
- CI and smoke tests: `.github/workflows/build.yml`, `.github/workflows/install-script.yml`
- Release pipeline: `.github/workflows/release.yaml`, `release-please-config.json`, `.goreleaser.yml`
- Runtime behavior: `docs/architecture.md`, `docs/cli.md`, `docs/configuration.md`
- Test workflow: `docs/testing.md`

## Commands

`mise.toml` defines these tasks and pins Go 1.24; `golangci-lint`, `hk` and the other tools track `latest`. Other checks run the Go tools directly, as CI does.

| Purpose | Command | When to run |
| --- | --- | --- |
| Install tools | `mise install` | First checkout or tool-version changes |
| Build CLI | `mise run build` | After command or packaging changes (writes `bin/bin`) |
| Run all Go tests | `mise run test` (`go test ./...`) | Before final handoff |
| Run one Go package | `go test ./cmd` or `go test ./pkg/providers` | While iterating in that package |
| Run one Go test | `go test ./cmd -run '^TestName$'` | Focused iteration |
| Run race detector | `mise run test-race` | Concurrency, config locking, or final CI-level validation |
| Run Action tests | `node --test action/setup.test.js` | After changes under `action/` or `action.yml` |
| Lint staged / all files | `mise run lint` / `mise run lint-all` (`hk check`) | After edits; runs the `hk.pkl` linters, including `gofmt`, `golangci-lint` formatting and `go mod tidy` |
| Format staged / all files | `mise run fmt` / `mise run fmt-all` (`hk fix`) | Only when checks report drift |
| Evaluate asset selection | `mise run selection-eval` | After asset-selection changes; needs network access and `GITHUB_TOKEN` |
| Coverage | `mise run coverage` | When coverage inspection is useful; writes `coverage.out` |
| Vet | `go vet ./...` (also `GOOS=windows`, `GOOS=darwin`) | After Go edits, especially to platform files |
| Lint rules | `golangci-lint run ./...` | Before final handoff; CI runs it with `.golangci.yml` |
| Module drift | `go mod tidy -diff` | After dependency changes |

There are no `download`, `verify`, `check`, `fix`, `mod-check` or `hooks` tasks. Install Git hooks with `hk install --mise`. `hk check` does not run tests or `go vet`, so run them separately.

CI additionally exercises `install.sh` and live provider/system-package installs. Those jobs require network access, GitHub tokens, and sometimes `sudo`; do not treat them as routine local unit tests.

## Architecture and control flow

- `main.go` supplies build metadata and delegates all execution to `cmd.Execute`.
- `cmd/` owns the Cobra surface and orchestration. `cmd/root.go` configures logging and starts the spinner. It loads config for every command except the read-only ones (`version`, `search`, `inspect`, `browse`, marked with `markReadOnly`); those read the existing file through `config.LoadExisting`, never create or lock it, and refuse `--log-file`. Command files execute lifecycle hooks and delegate provider/asset/system-package work.
- `pkg/providers/` detects sources and implements a shared `Provider` contract (`Fetch`, latest-version lookup, ID); cleanup is the optional `CleanupProvider`. `providers.go` holds the one source table (provider id, scheme or host, constructor) and `fetch.go` the shared release fetch, including release-lane resolution (`LatestInLane`). Release-history support is optional: a provider that can list releases implements an unexported history interface that callers check by type assertion.
- `pkg/assets/` performs platform filtering, name ranking, archive extraction, checksum handling, and executable validation. Keep provider transport concerns out of this package and asset-selection concerns out of command handlers.
- `pkg/config/` owns config-path resolution, locking, JSON persistence, lifecycle hooks, and stored binary metadata. Loading drops null `bins` entries, rejects a record whose `path` differs from its map key (an empty `path` takes the key) and rejects an invalid `default_chmod`, so readers need no nil, key or parse guards; `config.Get().DefaultMode()` exposes the parsed mode.
- `pkg/systempackage/` holds the package-type table and the operations on system packages (`Manager`: install, uninstall, DMG and app-archive bundles); `pkg/assets` classifies assets into kinds (`assets.Kind`) and ranks them together, and the command-side lifecycle strategies in `cmd/install_mode.go` install the selected asset as a direct binary or a system package.
- `pkg/binfs/` performs the filesystem operations bin needs on installed binaries (stage, publish, rollback, remove), escalating through sudo when the destination is not writable, and owns portable filename validation.
- `pkg/completion/` owns shell completion rules (shells, filenames, text limits, bundled-script layout) and installing and cleaning up managed completions. `pkg/assets` imports it only for those rules, `pkg/binfs` must not import it, and it depends on `pkg/binfs` and `pkg/config`.
- `pkg/digest/` is the one place that hashes and compares SHA-256 digests.
- `pkg/prompt/` and `pkg/spinner/` isolate terminal interaction.
- `action.yml` invokes `action/setup.js` to install `bin`, then `action/install.js` for requested tools. These scripts intentionally use only Node built-ins.

Typical install flow: root loads config, the command normalizes the request, provider detection fetches release metadata, asset filtering picks one compatible asset, an install-mode lifecycle strategy installs it, and config persists provider, archive path, release lane, pinning, and package metadata for future `update`, `ensure`, and `remove` calls.

## Code conventions

- Follow standard `gofmt -s` formatting and package-local naming patterns. Lint intentionally permits capitalized error text and legacy initialisms such as `Url`; do not rename established APIs solely to satisfy generic Go style advice.
- Cobra constructors are named `new<Name>Cmd`, return a small wrapper containing `*cobra.Command` and options, use `RunE` (the exception is `version`, which uses `Run`), and set `SilenceUsage`/`SilenceErrors`. Register new top-level commands in `cmd/newRootCmd`.
- Return errors to the root command rather than printing and exiting inside command handlers. Root maps `exitError` values to specific exit codes and logs failures once.
- Use `github.com/caarlos0/log` for runtime diagnostics. Preserve spinner-aware stdout/stderr behavior when changing command output or logging.
- Provider-specific behavior belongs behind the interfaces in `pkg/providers/providers.go`. Provider errors used for branching are sentinel errors wrapped with `%w` and checked with `errors.Is`.
- Persist all information needed for later lifecycle operations in `config.Binary`; install/update/ensure/remove must agree on fields such as `InstallMode`, `PackageType`, `AppBundle`, `PackagePath`, and `ReleaseTagPrefix`.
- Platform-specific behavior uses `_unix.go` and `_windows.go` files. Keep Linux/macOS and Windows semantics covered when changing paths, locking, executable handling, or process invocation.

## Testing patterns

- Go tests are colocated as `*_test.go` and use the standard `testing` package, table tests where appropriate, `t.TempDir`, `t.Setenv`, `t.Cleanup`, and `httptest` rather than external services.
- Command tests share `setupTestConfig` from `cmd/export_import_test.go`. It points `BIN_CONFIG` at a temporary file and resets the package-global config; use it before command tests that load or mutate config to avoid touching user state.
- External effects are exposed through package variables: in cmd `newProvider` (the one provider factory), `lifecycleRegistry`, `isPromptInteractive`/`confirmPrompt`/`selectMultiplePrompt`, `execCommand`, `lookPathCommand`; some commands instead hold the seam in a struct field (`update` `selectItems`, `remove` `selectTargets`, `browse` `isInteractive`/`selectRelease`, `run` `userCacheDir`, `import` `runEnsure`); in packages `binfs` exec/prompt seams, `systempackage.LookPath` and `Manager` fields, `providers.runGHAuthToken`. cmd tests use the helpers in `cmd/seams_test.go` (none for `lookPathCommand`); elsewhere replace and restore with `t.Cleanup`.
- Global config and injectable package variables make many tests unsafe for `t.Parallel`; follow the surrounding package before introducing parallel tests.
- Asset/provider tests should use local `httptest` servers and in-memory archives. Test both success and rejection paths because downloaded payloads must never be trusted based on filenames alone.
- Action tests synthesize tar/zip fixtures and mock HTTPS behavior in `action/setup.test.js`; keep archive and redirect security cases covered when changing extraction or downloads.

## State, security, and compatibility gotchas

- Never run the built CLI casually against the developer's normal environment during tests. Most commands load or create config and may install/remove files. Isolate manual runs with temporary `BIN_CONFIG`, `BIN_EXE_DIR`, and `HOME` values.
- Config contains executable lifecycle hooks, is locked during mutation, and is written as `0600` on non-Windows systems. Preserve atomic/locked mutation paths instead of writing JSON directly.
- Missing `use_gh_for_github_token` means `true`, while explicit `false` must remain false. Loading pre-seeds `true` before decoding, and the field is written without `omitempty` so an explicit `false` survives writes.
- Hooks use `exec.Command(command, args...)`; shell expansion occurs only when the configured command explicitly invokes a shell. Hook failures block the surrounding lifecycle operation.
- Generic plain HTTP downloads are rejected unless `--allow-insecure-http` opts in. Do not bypass `newProviderWithPolicy` when creating providers from command code.
- The Action (`action/setup.js`) binds authentication to the request origin and refuses cross-origin and insecure redirects. The Go code sets no `CheckRedirect`: downloads use `net/http` defaults (up to 10 redirects, with `Authorization` dropped when the redirect leaves the host) and do not refuse `http://` redirect targets; generic plain-HTTP sources are refused up front instead. Preserve these boundaries when changing HTTP handling.
- Asset selection must preserve non-interactive safety: among compatible assets the name adding the fewest words to the requested name wins, and when the closest names add different words they are different tools and selection fails instead of silently choosing. Release lanes are never prompted for: an install without a version tracks the latest release's lane. `--select` bypasses ranking, not platform or executable validation.
- Explicit release URLs and discovered release-tag prefixes represent release lanes. Preserve `ReleaseTagPrefix` through install/update/ensure flows so multi-track repositories do not jump lanes.
- `install` selects once among every asset kind (direct binary, system package, app bundle); `--prefer-system-package` reorders the kinds and `--system-package` filters them, and there is no retry in another install mode after a failure. `update` and `ensure` restrict selection to the stored kind. System-package installs have different path and removal semantics; macOS DMG and app-archive installs persist the app bundle name.
- `update` defaults to continuing after per-binary failures and exits with code 4 if any failed; pre/post update hooks remain global blockers. Non-interactive updates require `--yes` or `--dry-run` when updates exist.
- A no-argument invocation behaves as `bin list`; unknown first arguments are errors rather than implicit install targets.

## Dependencies, generated output, and releases

- Manage dependencies with Go modules and commit both `go.mod` and `go.sum` changes. Use `go mod tidy -diff` to verify tidy state without rewriting files.
- `coverage.out`, `bin`, `dist/`, and `__debug_bin` are local outputs and ignored. Release archives are generated by GoReleaser; do not edit `dist/` artifacts.
- `main.go` has no `go:generate` directives; lint tools come from `mise.toml`.
- Releases are driven by Conventional Commits through release-please. The release workflow builds tagged `darwin`, `linux`, and `windows` binaries for `amd64` and `arm64`, with `CGO_ENABLED=0`, then publishes archives/checksums and updates the Homebrew tap.
- Changes to `action.yml`, `action/setup.js`, or `action/install.js` require Node 20 compatibility and `node --test action/setup.test.js`; there is no npm package or dependency-install step.

## Change-aware validation

1. Inspect `git status --short` and select the smallest relevant package or named test.
2. After Go changes, run the focused test, then `go vet ./...` (plus `GOOS=windows` and `GOOS=darwin` after platform-file changes) and `mise run lint`.
3. After config locking, shared state, concurrent update, or filesystem changes, add `mise run test-race`.
4. After Action changes, run `node --test action/setup.test.js` in addition to Go checks if Go code also changed.
5. Before final handoff, run `mise run test`, `golangci-lint run ./...` and `go mod tidy -diff`; add `mise run build` for CLI/build-metadata changes.
6. Do not run deploy/release commands or system-package/live-install smoke tests unless explicitly required and an isolated environment is available.

## Reuse map

Check here before writing a helper; each capability has one owner.

| Capability | Owner |
| --- | --- |
| SHA-256 hashing and digest comparison | `pkg/digest` (`File`, `Reader`, `Bytes`, `Matches`) |
| Prompts: confirm, select, select-or-enter, multi-select | `pkg/prompt` |
| Platform aliases and the host target | `pkg/assets/platform.go` |
| System package types, suffixes, and operations | `pkg/systempackage` (package-type table, `Manager`) |
| Release byproduct names (signatures, checksums) | `assets.IsSignatureFile`, `assets.HasChecksumSuffix` |
| Provider ids and hosts | the source table in `pkg/providers/providers.go` |
| Release lane resolution for an update | `providers.LatestInLane` |
| `FetchOpts` to asset filter options | `(*providers.FetchOpts).FilterOpts` |
| Closing a fetched stream | `(*providers.File).Close` |
| Sudo-capable file operations, staging and publication | `pkg/binfs` |
| Portable filename validation | `binfs.ValidatePortableName` |
| Completion shells, filenames, text and bundle-layout rules | `pkg/completion` |
| Resolving a user argument to a managed binary | `cmd/managed.go` (`lookupManagedBinary`, `resolveBinsToProcess`) |
| Stored-path expansion | `(*config.Binary).ExpandedPath`, `config.ExpandStoredPath` |
| Direct binary or system package check | `(*config.Binary).IsSystemPackage` |
| Atomic config writes | `writeFileAtomic` in `pkg/config`, built on `moby/sys/atomicwriter` |
| HTTP client for artifact downloads | `assets.DownloadClient` |
| Version comparison | `hashicorp/go-version`, through `isNewerVersion` in `cmd/update.go` |

## Agent skills

### Issue tracker

Issues and specs live as markdown files under `.scratch/<feature>/`. See `docs/agents/issue-tracker.md`.

### Triage labels

Five canonical roles, each mapped to a default label string. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `CONTEXT.md` + `docs/adr/` at the repo root. See `docs/agents/domain.md`.

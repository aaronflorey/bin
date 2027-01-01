# CLI reference

`bin` uses Cobra. If you run it with no arguments, it behaves like `bin list` (`cmd/root.go`).

## Global flags

| Flag | Effect |
| --- | --- |
| `--verbose` / `--debug` | Enable verbose logging. |
| `--log-file <path>` | Write logs to a file. |

## Commands

| Command | Purpose | Notes |
| --- | --- | --- |
| `install` | Install a binary from a release, image, `goinstall://`, or URL | Alias: `i`. Supports `--force`, `--provider`, `--select`, `--all`, `--min-age-days`, `--pin`, `--system-package`, `--prefer-system-package`, `--package-type`, `--non-interactive`, and `--completions=bash|zsh|fish|off`. |
| `run` | Download a binary into the user cache and execute it | Supports passthrough args after `--`. Cached files live under `os.UserCacheDir()/bin`; provider versions remain cache identities even when encoded for safe filenames. |
| `ensure` | Reinstall tracked binaries when they are missing or mismatched | Alias: `e`. |
| `outdated` | Show tracked binaries with newer versions available | `--format=text|json` (default `text`). |
| `update` | Update one or more tracked binaries | Alias: `u`. Supports `--yes`, `--dry-run`, `--all`, `--select`, `--parallelism`, `--skip-path-check`, `--continue-on-error`. `--select` requires exactly one update target and explicitly chooses its release asset; persisted member and payload validation still apply. Defaults to `--continue-on-error=true`: later binaries still run after a per-binary failure, but the command exits with code `4` if any update failed. Use `--continue-on-error=false` to stop on the first per-binary failure. |
| `set-config` | Update supported config keys | Only `default_path` and `use_gh_for_github_token`. |
| `export` | Write managed binaries as JSON | Writes to stdout unless a file is passed. |
| `import` | Read managed binaries from JSON | `--skip-ensure` skips the post-import ensure step. |
| `pin` / `unpin` | Toggle update pinning | Accept binary names or paths. |
| `move` | Move a tracked binary to another directory or path | Alias: `mv`. The destination is a directory (keeps the filename) or a full file path; both `/usr/local/bin` and `/usr/local/bin/tool` land at the same place. Asks to use `sudo` when the destination is not writable. Fails if the destination exists or is managed. Rejects system-package installs. Completions are left in place. |
| `remove` | Uninstall tracked binaries | Aliases: `rm`, `r`, `uninstall`. With no args, opens an interactive picker. `--yes` is required for system-package removals in non-interactive mode. |
| `list` | List tracked binaries | Alias: `ls`. `--format=table|json`. |
| `prune` | Remove config entries whose binaries no longer exist | `--force` skips the confirmation prompt. |
| `completions sync <binary> <shell> [-- <generator-args...>]` | Install or refresh a completion for an existing managed direct binary | `<shell>` is exactly `bash`, `zsh`, or `fish`. |
| `completion <shell>` | Generate a completion script for `bin` itself | This is Cobra's built-in singular command, not managed-tool completion sync. |
| `inspect` | Resolve a supported release or generic-URL source read-only and report artifact decisions | Requires `--json`, which is the only supported output and writes the stable automation report to stdout. Never prompts, runs no hooks, package managers, or completion work, and rejects effectful Docker, Go-install, and forced non-release providers without creating config, cache, log, or install state. |
| `search <query>...` | Search GitHub repository metadata | Prints up to the first 20 results with name, stars, description, and a `browse` hint. |
| `browse <source>` | Browse recent releases without installing | Supports GitHub, GitLab, Codeberg, and Forgejo release-history providers; compatible assets are determined from metadata only. |
| `version` | Print the `bin` version | Useful for installation checks. |

## Notes

- `install` rejects multiple binaries plus custom paths; custom paths are only valid for a single target (`cmd/install.go`).
- Environment variables expand in explicit install destinations only; provider-derived names remain literal portable filename components.
- `install` makes one selection pass per release. Every asset is classified as a direct binary (a standalone executable or an archive holding one), a system package (`deb`, `rpm`, `apk`, `flatpak`, `dmg`, limited to types whose package manager is present) or an app bundle (a supported archive holding one top-level macOS `.app`; macOS only). Platform filtering and signature/checksum exclusion apply to all kinds, and the candidates are ranked together. Install modes are not tried one after another: a candidate that fails to install is an error, not a cue to retry another kind. The one exception to failing outright is a downloaded release asset that holds nothing runnable on this host: the next best asset of the same kind is tried, up to three assets in total, unless the asset was chosen with `--select` or at a prompt.
- By default a direct binary wins when one is compatible; otherwise a system package is chosen over an app bundle. `--prefer-system-package` reverses the order of the kinds (system package, then app bundle, then binary) without changing any other ranking rule. `--system-package` admits only system packages and app bundles, and `--package-type` restricts which system package type (`deb`, `rpm`, `apk`, `flatpak`, `dmg`, `app`) is a candidate. `--package-type app` requires an app even when a release also has a CLI. On macOS, an otherwise eligible generic archive can be selected as an app when its contents hold one top-level `.app` bundle; the source asset name and checksum remain tied to the original release file. Equally ranked packages for different package managers, such as a `deb` and an `rpm`, are ambiguous: they prompt interactively and fail with `--non-interactive`.
- `install --all` lists every compatible current-platform candidate of every kind and labels system packages and app bundles, for example `tool_1.0_universal.dmg (system package: dmg)` and `tool.app.tar.gz (app bundle)`. It still excludes unsupported artifact shapes and does not bypass payload validation.
- `install --select <token>` chooses an exact compatible asset before name ranking, whatever its kind. It does not bypass platform or executable validation.
- `install --new` selects another package from a source instead of updating its existing entry. Use a distinct name or path for another direct binary, or `--new --system-package --package-type dmg` to add a macOS app alongside its CLI. Existing destination overwrite checks still apply; `--new` does not imply `--force`.
- When a release offers several assets, a binary candidate must look executable: a packaging or archive suffix, no extension, or a final dot that belongs to a version or platform (Windows hosts also accept `.bat` and `.cmd`). `--select`, `--all` and updates with a recorded selection are not held to this.
- Among compatible assets, names stating an OS or architecture beat names stating neither, then the names adding the fewest words to the repository (or recorded) name win, and of those the shorter name. If the closest names add different words they are different tools: `bin` prompts interactively and fails in non-interactive mode rather than selecting alphabetically.
- A URL without a version tracks the release lane of the latest release. If that release has no asset for this platform, the lane comes from the newest of the last 10 releases that has one, preferring releases not marked as prereleases. An explicit release URL selects another lane.
- On macOS, GUI app releases that ship a `.dmg` or app archive are installed with `--prefer-system-package` (or `--system-package` to require one), for example `bin install --system-package --package-type dmg github.com/getpaseo/paseo Paseo`. Windows `.exe` installers are never candidates on other platforms.
- An app bundle archive is unpacked with the same member-name checks as release archives (no absolute paths, `..`, or duplicates; symbolic links must stay inside the bundle; hard links and special files are rejected) and must hold exactly one top-level `.app`. The bundle is copied into `/Applications` like a `.dmg` bundle and recorded with `package_type` `app` and its `app_bundle` name, so `update`, `ensure` and `remove` treat it like a `dmg` install. `update` and `ensure` only select an asset of the kind that was installed.
- `.dmg` images with an embedded license agreement are attached non-interactively: `bin` answers the agreement for `hdiutil` and disables its pager.
- `update` requires `--yes` or `--dry-run` in non-interactive mode when updates are available (`cmd/update.go`).
- `update` pre/post hooks are global blockers: if either hook fails, the command stops instead of continuing per binary (`cmd/update.go`).
- Direct-binary installs, updates, ensures, and removals offer a sudo retry on Unix when a filesystem operation fails with a permission error and `sudo` is available. The prompt defaults to no and requires an interactive terminal; `install --non-interactive` disables it, and `--yes` or `--force` does not approve sudo. Consent applies to one binary's filesystem changes, including rollback. Downloads, config writes, and lifecycle hooks still run as the invoking user. Windows and system-package operations do not use this retry.
- `remove` without arguments requires an interactive terminal (`cmd/remove.go`).
- Before `update`, `ensure`, or `remove` acts on a direct binary, it checks whether that command now resolves to a mise shim. If mise has taken over, `bin` warns and forgets its stale registry entry without deleting the old executable or managed completion files. `update --dry-run` only reports what would be forgotten.
- `--package-type flatpack` is normalized to `flatpak` (`pkg/systempackage/systempackage.go`).

## Search and browse

`search` accepts a GitHub repository search query. Quote the query when it
contains spaces or shell-sensitive qualifiers:

```bash
bin search ripgrep
bin search 'ripgrep language:rust stars:>100'
```

Each result includes the repository name, star count, description, and a
`bin browse` command. Search ranks repositories, not installable binaries; a
result is not a guarantee that it publishes a compatible release.

`browse` reads release history from GitHub, GitLab, Codeberg, or Forgejo
(including a forced provider for custom hosts):

```bash
bin browse github.com/sharkdp/hyperfine
bin browse --version 'v1.19.0' github.com/sharkdp/hyperfine
bin browse --non-interactive github.com/sharkdp/hyperfine
bin browse github.com/sharkdp/hyperfine > hyperfine-releases.txt
bin browse --provider gitlab gitlab.com/group/project
bin browse --provider forgejo git.example.com/owner/repo
```

Without `--version`, an interactive terminal prompts to choose one release;
with `--non-interactive` or redirected output, `browse` lists releases instead.
`--version` selects an exact tag only when it appears in the provider's 20 most
recent releases. Compatible asset names are a metadata-only platform match;
`browse` does not download assets or verify that their payloads contain an
executable. For compatible assets it prints a POSIX-shell-quoted `bin install`
command as guidance, but never runs that command. When `--provider` is given,
the printed install command retains it so installation uses the same provider.

Both commands are read-only: they do not load or mutate `bin` configuration or
create install/cache state, and they reject `--log-file`. GitHub authentication
uses the existing environment variables `GITHUB_AUTH_TOKEN` or `GITHUB_TOKEN`;
GitHub Enterprise Server uses `GHES_BASE_URL`, `GHES_UPLOAD_URL`, and
`GHES_AUTH_TOKEN`. These commands do not load the user's `bin` config for GitHub
CLI token settings.

## Managed tool completions

`bin completions sync` manages a completion for one already-installed direct
binary. It does not install the binary and does not support system-package
records. For example, after installing a managed command named `tool`:

```bash
bin completions sync tool bash
```

With no generator arguments, `bin` first uses one exact bundled completion when
available, then invokes the installed executable as `tool completion bash`.
The success output names the file and the relevant setup direction, for example:

```text
Installed completion: /absolute/path/to/completions/bash/tool
Bash: source this file, or add /absolute/path/to/completions/bash to your existing completion setup.
```

To use a command shape the tool supports instead, put the arguments after `--`:

```bash
bin completions sync tool fish -- completion fish
bin completions sync tool zsh -- generate-completion zsh
```

Those trailing values are passed as the installed executable's argv, not parsed
as a shell command, and are not saved. An explicit argv invocation bypasses
bundled discovery. This is also the way to sync a renamed installed command:

```bash
bin completions sync my-tool fish -- completion fish
```

The managed files always live beside the active config file, not in a
shell-managed or package-manager directory. If the active config is
`/home/me/.config/bin/config.json`, the destinations for a command named
`tool` are:

```text
/home/me/.config/bin/completions/bash/tool
/home/me/.config/bin/completions/zsh/_tool
/home/me/.config/bin/completions/fish/tool.fish
```

The command prints the actual destination, which is the path to use below. It
does not edit startup files or load the completion into the current shell.

### Shell startup setup

Add one of these to your own shell startup setup, substituting the directory
printed by `bin completions sync`:

```bash
# Bash: after any bash-completion initialization, or source the printed file directly.
source "/absolute/path/to/completions/bash/tool"
```

```zsh
# Zsh: this must happen before compinit.
fpath=("/absolute/path/to/completions/zsh" $fpath)
autoload -Uz compinit
compinit
```

```fish
# Fish
set -gx fish_complete_path "/absolute/path/to/completions/fish" $fish_complete_path
```

Zsh completion files use the normal first-line registration convention. A Zsh
script intended for `_tool` must begin with `#compdef tool`; `bin` preserves
bundled or generated text and never adds or rewrites that line.

### Automatic refresh and supported discovery

Automatic refresh is off for a new install. Opt in per direct binary with the
shell to refresh after successful installs and updates:

```bash
bin install --completions=bash github.com/example/tool
```

On a later reinstall, omitting `--completions` preserves that local choice.
Disable future automatic refresh explicitly with:

```bash
bin install --completions=off github.com/example/tool
```

An explicit `completions sync` does not change the automatic choice. An actual
reinstall by `ensure` follows the same opt-in behavior; an unchanged binary
does no completion work. Automatic refresh failures are warnings only: the
binary install or update remains successful and keeps its normal exit status.

Bundled discovery is intentionally narrow. It considers only regular entries
in the selected executable's archive scope and accepts one exact match beneath
a `completions`, `autocomplete`, or `complete` directory:

| Shell | Accepted bundled path after that directory |
| --- | --- |
| Bash | `<command>.bash` or `bash/<command>` |
| Zsh | `_<command>` |
| Fish | `<command>.fish` |

Duplicate, malformed, or approximate names are skipped rather than guessed.
`bin` does not rewrite registrations, probe alternate generator commands, or
infer a completion framework. Default discovery and default native generation
are unavailable for a renamed command; automatic refresh skips it. Use explicit
generator argv when the renamed executable supports it. A nonzero generator,
empty/non-text output, or an unsupported tool leaves the existing managed
completion unchanged and reports an error for explicit sync (or a warning for
automatic refresh).

### Trust and repair

Sync authorizes completion code from that installed, managed tool and, when an
exact bundled match is used, from its authorized installed release. Treat that
code as shell code you choose to load. Generation runs the verified installed
executable by absolute path with direct argv, a five-second deadline, and caps
of 1 MiB stdout and 64 KiB stderr. These limits are not a sandbox or a promise
that every descendant process is contained or killed.

`bin` replaces only completion files it recorded as its own and whose contents
still match the recorded digest. If saving that ownership record fails after a
file was published, `bin` reports the exact path; remove that published,
unrecorded file manually before retrying:

```bash
rm -- "/absolute/path/reported-by-bin"
bin completions sync tool bash
```

`remove` and `prune` make a best-effort cleanup of unchanged, recorded files.
They still remove the binary/config record if completion cleanup fails and warn
with every leftover path. Inspect the reported path and remove it manually when
appropriate; `bin` will not delete a modified, unrecorded, conflicting, or
unsafe destination.

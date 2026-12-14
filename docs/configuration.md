# Configuration

`bin` stores state in a JSON config file and also reads a small set of environment variables at runtime.

## Config file path

The config path is resolved in this order:

1. `BIN_CONFIG` if it is set (`pkg/config/config.go`).
2. Legacy `~/.bin/config.json` if it already exists (`pkg/config/config_unix.go`, `pkg/config/config_windows.go`).
3. Unix: `XDG_CONFIG_HOME/bin/config.json` when `XDG_CONFIG_HOME` points to an existing path, otherwise `~/.config/bin/config.json`, otherwise `~/.bin/config.json` (`pkg/config/config_unix.go`).
4. Windows: `%APPDATA%/bin/config.json`, otherwise `~/.bin/config.json` (`pkg/config/config_windows.go`).

The file is created automatically if missing when `bin` starts (`CheckAndLoad`). On non-Windows systems, `bin` creates and rewrites the config with owner-only permissions (`0600`) because hooks can execute commands. Invalid JSON aborts startup with `error loading config file: ...` (`cmd/root.go`, `pkg/config/config.go`).

## Config schema

Defined in `pkg/config/config.go`:

| Key | Type | Notes |
| --- | --- | --- |
| `default_path` | string | Default install directory. |
| `default_chmod` | string | Unix default is `0755` when unset (`pkg/config/config.go`). |
| `use_gh_for_github_token` | bool | Enables `gh auth token` fallback for GitHub.com requests when no GitHub token env var is set. Defaults to `true`; set to `false` to disable. |
| `bins` | object map | Managed binaries keyed by config path. |
| `hooks` | array | Lifecycle hooks (`pre-install`, `post-install`, `pre-update`, `post-update`, `pre-remove`, `post-remove`). |

Hooks are executed directly with `exec.Command`, so shell features are not expanded unless you invoke a shell yourself (`pkg/config/config.go`).

### Example

```json
{
  "default_path": "/home/me/.local/bin",
  "default_chmod": "0755",
  "use_gh_for_github_token": true,
  "bins": {
    "/home/me/.local/bin/jq": {
      "path": "/home/me/.local/bin/jq",
      "remote_name": "jq",
      "source_asset": "jq-linux-amd64.tar.gz",
      "version": "v1.7.1",
      "hash": "...",
      "url": "https://github.com/jqlang/jq",
      "provider": "github"
    }
  },
  "hooks": [
    {
      "type": "pre-install",
      "command": "sh",
      "args": ["-c", "echo installing"]
    }
  ]
}
```

`remote_name` is the stable logical command name. `source_asset`, when present,
records the raw outer release asset selected during the last successful install;
`package_path` continues to identify the selected inner archive entry. Older
configuration files without `source_asset` remain valid.

`selection_intent`, when present, records the portable logical product, target
(including ABI/CPU variant), build variant, and archive-member choice used for managed
updates. It is a selector rather than provenance: `source_asset` and
`package_path` still describe the bytes most recently installed. A versioned
top-level archive wrapper such as `tool-v1/bin/tool` is stored as `bin/tool`,
while meaningful internal directories remain part of the member identity.
Older records without `selection_intent` remain valid; `bin` derives it only
from unambiguous persisted artifact facts when reusing the record.

The optional `variant` field preserves choices such as `static` or an older
glibc build across updates; an empty string explicitly selects the default
build. Missing OS, architecture, or ABI labels use the same compatibility rules
as a fresh install. Conflicting targets, missing variants, and product renames
still fail. Recognized release versions and platform wrappers can change around
the stored member, including when the executable name differs from the product.

`download_integrity` and `installed_integrity` are optional integrity evidence
records. Each records an algorithm, expected and observed digest, source,
scope, and result. `hash` remains the SHA-256 of the installed bytes; older
configuration files without integrity records remain valid.

### Local managed-completion state

Each direct-binary record can also contain local-only `completion_shell` and
`completion_ownership` fields. `completion_shell` is the optional automatic
refresh choice (`bash`, `zsh`, or `fish`); missing means off. A fresh install is
off by default, an install without `--completions` preserves an existing local
choice, and `bin install --completions=off <source>` clears it. The choice is
not changed by `bin completions sync`.

`completion_ownership` records the path and SHA-256 for a file that `bin`
published. It lets `bin` refresh or remove only an unchanged file it owns. Both
completion fields are machine-local: export omits them, and import preserves
the local values already associated with an existing binary record.

Completion destinations are fixed beside the active config file. For an active
config at `/home/me/.config/bin/config.json` and command `tool`, `bin` owns
only these paths:

```text
/home/me/.config/bin/completions/bash/tool
/home/me/.config/bin/completions/zsh/_tool
/home/me/.config/bin/completions/fish/tool.fish
```

There is no configurable destination or shell-directory discovery. `BIN_CONFIG`
therefore also selects the completion root: if it names `/tmp/bin/config.json`,
the owned root is `/tmp/bin/completions`. Use the actual path printed by `bin
completions sync` when configuring a shell or cleaning up a reported leftover.

## Environment variables

### Core runtime variables

| Variable | Effect |
| --- | --- |
| `BIN_CONFIG` | Overrides the config file path. |
| `BIN_EXE_DIR` | Forces the install directory and creates it if needed. If creation fails, `bin` falls back to normal path selection. |
| `XDG_CONFIG_HOME` | Unix config path base. |
| `APPDATA` | Windows config path base. |
| `PATH` | Used to discover a writable default install directory when `default_path` is not set. |
| `SENTRY_DSN` | Optional Sentry DSN for reporting sanitized root command failures. When unset or invalid, error reporting is disabled. |

When `SENTRY_DSN` is valid, `bin` sends the Cobra command path, error type,
and exit code for a failed command. It does not send the error message, command
arguments, config contents, or user data. Reports are flushed for up to two
seconds before the command exits.

### Configurable behavior

`bin set-config` only accepts:

- `default_path`
- `use_gh_for_github_token`

Invalid keys fail with `unsupported config key ...` (`cmd/set_config.go`, `pkg/config/config.go`). Boolean parsing for `use_gh_for_github_token` uses Go boolean parsing and rejects invalid values.

## Precedence

When `default_path` is missing, `CheckAndLoad` uses:

1. `BIN_EXE_DIR`
2. Unix: `~/.local/bin` when it can be prepared; otherwise the first writable directory under `PATH`. Windows: the first writable directory under `PATH`.
3. an interactive prompt to choose a writable PATH directory if automatic discovery fails

## Related source

- `pkg/config/config.go`
- `pkg/config/config_unix.go`
- `pkg/config/config_windows.go`
- `cmd/set_config.go`

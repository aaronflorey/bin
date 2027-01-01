# Architecture

`bin` is organized around a small command layer and provider-specific fetchers.

## Package map

| Path | Responsibility |
| --- | --- |
| `main.go` | Program entry point and version metadata. |
| `cmd/` | Cobra commands, command orchestration, lifecycle hooks, cache handling, and install/update/remove flows. |
| `pkg/config/` | Persistent config file loading, path selection, hooks, and tracked binary metadata. |
| `pkg/providers/` | Provider detection and fetch/update logic for GitHub, GitLab, Codeberg, Forgejo, Docker, HashiCorp, `go install`, and generic URLs. |
| `pkg/assets/` | Target-aware asset resolution, executable validation, archive selection, naming, and checksums. |
| `pkg/systempackage/` | Package-artifact detection and normalization, and system package install, uninstall, and DMG and app-archive bundle handling. |
| `pkg/binfs/` | Staged publication, rollback, and removal of installed binaries, with sudo escalation, and portable filename validation. |
| `pkg/completion/` | Shell completion rules and managed completion install and cleanup. |
| `pkg/digest/` | SHA-256 hashing and comparison. |
| `pkg/prompt/` | Interactive prompts, selections, and multi-select helpers. |
| `pkg/spinner/` | Terminal spinner UI. |

## Data flow

1. `cmd/root.go` loads config and configures logging.
2. The command resolves a provider in `pkg/providers`.
3. The provider picks one compatible asset through `pkg/assets`. Metadata, package artifacts, delta patches, and wrong-platform assets are excluded before scoring; a choice between different tools or CPU variants prompts interactively or fails without a TTY or in non-interactive mode. If the chosen asset turns out to hold nothing runnable on this host, the provider selects again among the remaining assets of the same kind, up to three assets in total, unless the user chose the asset.
4. Provider-derived executable names are untrusted portable single components: raw names are validated before derivation and final names after it. Archive paths stay relative archive identities until a validated leaf is selected. Release downloads are then validated as compatible native executables, shebang scripts, or Windows batch scripts without being run; the final write path validates bytes again before chmod or replacement.
5. The command installs, updates, removes, or runs the binary.
6. The config file is updated with the stable logical command name, raw outer source provenance, and resolved inner archive path when applicable. It also stores optional portable selection intent (logical product, target, and member) so install, update, and ensure retain deliberate choices without treating versioned filenames as constraints. Legacy records without that intent retain compatible behavior; it is derived only from unambiguous artifact facts.

## Behavior worth knowing

- Hooks are part of persisted config and are executed around install/update/remove operations.
- `install` and `update` preserve provider metadata so later runs can use the same provider and artifact selection. `remote_name` is the stable command name; `source_asset` is informational and is never an exact update constraint.
- `selection_intent` is distinct from source provenance. A member identity is recorded only after tar/ZIP traversal; raw filenames and gzip/xz/bzip2/zstd stream names are not archive members. Its identity ignores only a narrow versioned top-level wrapper (`tool-v1/bin/tool` becomes `bin/tool`) whose remaining suffix is made entirely of recognized target tokens, preserving meaningful internal directories while allowing releases to change wrapper versions.
- A destination the user types is expanded as a whole; a stored config path (including one imported from another machine) is expanded in its directory only, so its filename stays literal. `run` encodes unsafe version characters in cache filenames while retaining the original version as its cache identity; command code deterministically closes fetched streams and removes failed temporary package artifacts.
- System-package installs can carry extra metadata such as package type (`dmg` or `app` for app bundles) and macOS app bundle name so later lifecycle commands still work.
- A release is installed from one ranked candidate list. `pkg/assets` classifies each asset as a direct binary, a system package or an app bundle (`assets.Kind`), ranks the kinds together (binary first by default, system packages first with `--prefer-system-package`) and selects one asset. The command layer then runs the lifecycle of that asset's kind (`cmd/install_mode.go`); there is no retry in another install mode. `update` and `ensure` limit the selection to the stored kind.

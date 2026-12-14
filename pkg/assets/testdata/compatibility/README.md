# Compatibility evidence

This report records the frozen release sample in [manifest.json](manifest.json) and the checks completed against it. The pinned release metadata and real archive layouts were used to review expected products, assets, and payloads. The top-level README for each pinned tag was checked. Some point to separate installation instructions, so not all linked guides were audited. The logs replayed actual downloaded release artifacts through temporary Go test overlays for the manifest's target platforms, using the asset filter and archive processor. Release archives and raw API responses remain outside the repository. The manifest pins tags, asset names, targets, packaging patterns, and reviewed expectations without storing upstream executables.

## Pinned sample

The manifest contains 50 repositories: 20 known cases, 15 independently selected cases, and 15 held back for a blind check. These are case counts, not an estimate of ecosystem coverage.

| Final reviewed outcome | Cases |
| --- | ---: |
| Expected default selection | 46 |
| Expected ambiguity, resolved with `--select` | 2 |
| Expected refusal because the release has no installable payload | 2 |

The two ambiguous defaults are Hugo and OPA. Vault's pinned release has no assets, and Helm's pinned release contains only signatures and checksum sidecars. Those refusals are expected outcomes.

| Target | Cases | Packaging patterns in this target |
| --- | ---: | --- |
| macOS arm64 | 45 | 30 tar.gz, 2 tar.xz, 3 ZIP, 3 app archives, 4 raw executables, 1 compressed executable, 2 no-payload releases |
| Linux amd64 glibc | 3 | 3 tar.gz |
| Linux amd64 musl | 1 | 1 tar.gz |
| Windows amd64 | 1 | 1 raw executable |

## Before and after

At baseline revision `1d80456`, the first 35 cases produced the expected default result for 27 of 32 reviewed, unambiguous cases. Five supported inputs were unexpectedly refused:

| First failing stage | Cases | Observed failure |
| --- | --- | --- |
| Archive processing | Tart, Paseo, Ice | The selected archive held a macOS app bundle, but the binary processing path refused it as a standalone executable. |
| Archive member resolution | Nushell | The archive contained the `nu` executable and plugin executables. The resolver treated the members as ambiguous. |
| Release selection | Neovim | The release resolver reported an ambiguous product for the macOS arm64 archive. |

The three other first-batch outcomes were reviewed separately: Hugo and OPA were genuinely ambiguous and required explicit selection. Vault had no release assets. After the changes, all 32 unambiguous first-batch cases selected and processed the reviewed asset. Hugo and OPA both passed with `--select`. Vault continued to refuse because it had no payload.

The first blind run selected the expected result for 12 of 13 downloadable cases. Starship preferred the macOS `.pkg` over the reviewed tarball, exposing package preference leaking into the default CLI choice. Helm was the expected no-payload refusal. The initial LocalSend expectation was incorrect because it assumed there was no macOS CLI. Review found that the explicit arm-64 CLI request was refused as incompatible while default selection chose the DMG. After correcting the expectation and alias handling, default selection chose the CLI, and `--system-package --package-type=dmg` selected the DMG. All 14 supported held-back cases then passed. Helm remained an expected refusal.

Across all 50 pinned expectations, the final reviewed results are 46 correct default selections, two ambiguities resolved with `--select`, and two expected no-payload refusals. No wrong selection or unsafe acceptance was observed in these replay checks.

## Additional artifact and lifecycle checks

- The exact Tart command, `bin i https://github.com/openai/tart --package-type=app`, selected `tart.tar.gz` from release 2.43.0, verified its published SHA-256 digest, and resolved the bundle executable. A second real release, 2.42.0, was used for install followed by update to 2.43.0, then ensure of a deleted bundle and removal. These end-to-end checks ran on Linux with a temporary Darwin arm64 selection overlay and simulated `ditto`/code-signing commands. They did not run on macOS or launch the downloaded application.
- A native Linux amd64 lifecycle used a local HTTP fixture for eza. It checked install, persisted config, ensure, removal, and the extracted executable digest. It did not invoke the downloaded executable.
- Two app releases were explicitly selected as DMGs and their published digests and listed bundle paths were checked without mounting either image.
- Three fresh repositories were checked after the pinned sample. The GitHub CLI and Git LFS ZIP cases passed. AWS SAM CLI's package-only release was refused.

## Limits

The asset-selection and archive-processing results exercise the targets recorded in the manifest, but they do not establish installation on native macOS or Windows. The Tart app lifecycle used a simulated Darwin host and simulated `ditto` and code-signing commands. Native lifecycle coverage is one Linux amd64 project. Linux has four selection cases, Windows has one, and neither platform has broad architecture or packaging-pattern coverage. For example, the Neovim and Helix archives include runtime directories, and AeroSpace bundles a separate app alongside its CLI. Selecting the executable alone does not verify a complete working installation. Keep these results separate from native platform runs.

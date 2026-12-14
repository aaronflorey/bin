# Installation reliability plan

Proposed for release downloads, starting with GitHub on macOS. The first milestone is to find failures on projects nobody has reported, fix them by cause, and prove the result survives the next release. Docker and `go install` have separate execution paths and are outside this first measurement.

## 1. Establish a baseline before changing selection

Freeze a first set of 50 repositories and their release tags. Use 20 known cases from previous fixes, the compatibility audit and the install smoke matrix. Choose 30 more independently from popular CLI and macOS package listings, excluding projects already in the suite. Reserve 15 of those 30 for a blind check after the first fixes. These are starting sample sizes, not an estimate of ecosystem coverage.

Prioritise macOS arm64. Include Linux and Windows targets, both supported architectures, GNU and musl, and at least two unrelated projects per common packaging pattern. Record missing coverage. Count each repository, release, target and invocation separately. Keep the default command separate from runs with an explicit selector or package type.

Before running bin, review the upstream installation instructions, full release listing and archive layout. Record the expected product, asset or acceptable alternatives, executable or bundle, installed name and mode, or the specific reason to refuse. Keep unsupported formats, absent platform builds and genuinely ambiguous releases in the results. Never infer the expected answer from bin's current choice.

Run the current revision on the first 35, then rerun the same inputs after each change. Group misses by the first failing stage, with a concrete example and count per group. Record provider and network failures separately. Start with wrong installs, then failures on supported inputs in descending order of affected projects.

## 2. Make those results repeatable

Use Go table tests, local HTTP fixtures and the existing archive builders. Save small release manifests with provenance and reproduce meaningful archive paths, permissions, links and payload types using controlled bytes. Keep upstream executables out of the repository.

```text
CLI arguments → provider release listing → selection → download and integrity
  → payload validation → installation → reload config → update / ensure / remove
```

Exercise the real provider and resolver together. Replace the network and isolate OS effects at the boundary. Reuse the existing host fixtures for selection coverage, then run representative full lifecycles on native runners with temporary home, config, executable and applications directories. Record simulated and native results separately.

| Cases | Required outcome |
| --- | --- |
| Raw and compressed executables, versioned folders, aliases, platform tokens before or after the name | Correct runnable payload, target, installed name and path |
| Mixed CLI, app, DMG and package releases, generic archive names, signatures and checksums | Intended product and kind, original asset identity and correct checksum binding, independent of listing order |
| Multiple products, helper tools, CPU variants, release lanes | Select only an unambiguous match. Otherwise prompt interactively or refuse with usable choices. Verify the explicit selection too. |
| Missing or changed products, renamed wrappers, new sibling products in the next release | Reload saved state, update the same product and lane, restore a missing install with ensure, remove only the tracked installation |
| Wrong architecture, metadata, corrupt or unsafe archives, digest mismatches | Refuse for the expected reason, leave existing files and managed records intact |

Use a second, unrelated release and a negative control for each fix. Vary one feature at a time, such as a filename, entry order or extra README. Check actual files and persisted state. A zero exit code alone cannot establish success.

## 3. First correction — resolve archive contents consistently

At `1d80456`, a temporary Go test using the Darwin arm64 selection fixture and a synthetic tarball reproduced the Tart failure. The same payload passed the processing step with an `.app.tar.gz` suffix. Strict system-package selection excluded the generic filename before download. Adding a `__MACOSX/._tart.app` sibling caused the binary resolver to return the executable inside the bundle. These are resolver observations, not native installation results.

The [package table](../../pkg/systempackage/systempackage.go) recognises app-specific suffixes. [Filtering](../../pkg/assets/system_package_assets.go) applies the package type only to non-binary candidates. [Processing](../../pkg/assets/artifact_processing.go) can recognise a bundle but rejects it on the binary path. The [provider](../../pkg/providers/fetch.go) and [installer](../../cmd/system_package.go) independently infer classification from names. The [app lifecycle test](../../cmd/app_bundle_test.go) supplies a preclassified app and skips these decisions.

**Proposed decision.** Treat the filename as a hint for supported archives. Preserve one selection and one download. Allow an otherwise eligible generic archive through app filtering on macOS. Validate the selected payload using existing extraction and bundle rules, carry the resolved kind and package type through installation and persistence, and retain the original asset name for integrity and updates. Cover the generic URL provider as well as shared release fetching. Do not rename the input, retry another installer, or introduce repository exceptions.

**Compatibility decision for review.** Make `--package-type=app` require an app even on mixed releases. Today the flag only filters system candidates and can still select a CLI. Keep default CLI preference, binary-only destinations and stored-kind restrictions. A sole valid app in a generic archive should behave like a named app archive on macOS when apps are allowed. Ambiguous generic archives may require explicit selection. Never treat a bundle's internal executable as a standalone CLI. Preserve platform, manager, digest, extraction and executable checks.

**Proof required.** Reproduce `bin i https://github.com/openai/tart --package-type=app` against release 2.43.0 in an isolated macOS environment and check the actual installed bundle, executable and saved record. Exercise the same shape through a second release, ensure and removal. Include tar and ZIP, harmless siblings, internal links, multiple bundles, a real standalone CLI alongside a bundle, a CLI-only archive, and a non-macOS target. Verify that invalid or ambiguous inputs cannot silently change install mode.

## 4. Decide when to ship

- On every PR, run the pinned offline cases through the existing Go jobs on macOS, Linux and Windows. Require the same checks for the revision being released before release-please publishes. The current [release workflow](../../.github/workflows/release.yaml) runs independently of [build checks](../../.github/workflows/build.yml).
- Publish counts by platform and packaging pattern. Report correct default installs over reviewed unambiguous supported attempts, assisted installs, expected refusals, unexpected refusals, wrong installs, and cases blocked by infrastructure. Keep the original denominator visible. A blocked case is unverified.
- Require all pinned expectations to pass, zero wrong installs or unsafe acceptances, and no unexplained failures on supported cases in the blind batch. Report first-run blind results even after fixes. Convert each miss into a fixture and repeat with fresh projects before claiming the class is resolved.
- Weekly, check current releases and rotate in ten previously unseen repositories. Use `bin inspect --json` for read-only discovery, parse its reported outcome, and test actual installs separately on disposable native runners. Inspection cannot establish flag behaviour, publication or lifecycle success. Keep live network availability outside the deterministic PR gate. Reproduce confirmed regressions offline and block release until resolved.
- Close a failure with the before and after results, the independent example, negative control and platforms actually exercised. Keep unsupported layouts visible as gaps. A fixture-only result should say which native verification remains outstanding.

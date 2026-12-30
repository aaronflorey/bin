# Changelog

## [2.10.1](https://github.com/aaronflorey/bin/compare/v2.10.0...v2.10.1) (2026-12-30)


### Bug Fixes

* **assets:** install the latest release and fall back when an asset is not runnable ([1c22d01](https://github.com/aaronflorey/bin/commit/1c22d01463a4b822f6a311ce6f73356ca3524a4b))

## [2.10.0](https://github.com/aaronflorey/bin/compare/v2.9.0...v2.10.0) (2026-12-29)


### Features

* add --new flag to allow multiple bins in a source ([eb64e19](https://github.com/aaronflorey/bin/commit/eb64e19a4fa4f25f81e14666ae42166a926507b4))
* add move command ([af0fd2f](https://github.com/aaronflorey/bin/commit/af0fd2f38b980e7176efa041ae7182cf85948b95))
* **assets:** extract zstandard-compressed artifacts ([cddeb9d](https://github.com/aaronflorey/bin/commit/cddeb9de2c0ca77a03b1d6d5b03f11d13baeca34))
* improve asset ranking ([0003b55](https://github.com/aaronflorey/bin/commit/0003b550d3574a0e3dbb4e671696b1927c2446b8))
* offer sudo retries for binary filesystem permission errors ([c3d1736](https://github.com/aaronflorey/bin/commit/c3d173666150ee58b920199c66aae4b27880117c))


### Bug Fixes

* **assets:** prefer the asset carrying the full requested name in a tie ([c1290a6](https://github.com/aaronflorey/bin/commit/c1290a63502fa06abd165630f5c78a76f04edcf1))
* **assets:** prevent empty-token matching panic ([5e55180](https://github.com/aaronflorey/bin/commit/5e5518034237a71908d49a04ea99d99550227565))
* **assets:** rank and select release assets reliably ([e451a76](https://github.com/aaronflorey/bin/commit/e451a76693ff8c3cfe46e9bc8546f6386d7a0a71))
* **assets:** rank release assets by name instead of refusing on product names ([4e75302](https://github.com/aaronflorey/bin/commit/4e75302cceb161ba184be8204ab1b363f6dcff5d))
* **assets:** strip leading platform tokens from sanitized names ([1d80456](https://github.com/aaronflorey/bin/commit/1d80456061df12f10c1b28a1d5fc801a3445eae3))
* **checksum:** accept a SHA-256 manifest named after the release ([a10e78c](https://github.com/aaronflorey/bin/commit/a10e78cdc2c58f425a71431b7f53b27c746b8c66))
* detect glibc when musl is also installed ([ecce252](https://github.com/aaronflorey/bin/commit/ecce2521499ea796c5fefd14f19fb1cfe6c8ad7b))
* ignore nightly build IDs in release variants ([f966119](https://github.com/aaronflorey/bin/commit/f9661190edbf3c514e66c38d22b691d88654d084))
* **install:** install the latest release instead of asking for a release lane ([d48b08a](https://github.com/aaronflorey/bin/commit/d48b08a21e05eaf604cd8351d37cce270573d238))
* **install:** resolve app archives and release assets consistently ([aabae47](https://github.com/aaronflorey/bin/commit/aabae47b1c4fee9b099766d819ee6f98d20a79fe))
* **install:** try the next release asset when the chosen one holds nothing runnable ([b2a85a9](https://github.com/aaronflorey/bin/commit/b2a85a91645791c00b4ee3427430d81da460248e))
* **move:** close the source before removing it ([84900d3](https://github.com/aaronflorey/bin/commit/84900d319956f0208ecb75c5b0926513ecb2a3a0))
* reconcile binaries taken over by mise ([2f48321](https://github.com/aaronflorey/bin/commit/2f4832164909d85ddbb131b6b8d27e9743d6e1c1))
* restore release-please history boundary ([007f666](https://github.com/aaronflorey/bin/commit/007f6660773900dd5f1c16e47b55a042cc470d7e))

## [2.9.0](https://github.com/aaronflorey/bin/compare/v2.8.0...v2.9.0) (2026-10-20)


### Features

* add --new flag to allow multiple bins in a source ([eb64e19](https://github.com/aaronflorey/bin/commit/eb64e19a4fa4f25f81e14666ae42166a926507b4))


### Bug Fixes

* detect glibc when musl is also installed ([ecce252](https://github.com/aaronflorey/bin/commit/ecce2521499ea796c5fefd14f19fb1cfe6c8ad7b))

## [2.8.0](https://github.com/aaronflorey/bin/compare/v2.7.0...v2.8.0) (2026-10-17)


### Features

* offer sudo retries for binary filesystem permission errors ([c3d1736](https://github.com/aaronflorey/bin/commit/c3d173666150ee58b920199c66aae4b27880117c))


### Bug Fixes

* **assets:** prevent empty-token matching panic ([5e55180](https://github.com/aaronflorey/bin/commit/5e5518034237a71908d49a04ea99d99550227565))
* ignore nightly build IDs in release variants ([f966119](https://github.com/aaronflorey/bin/commit/f9661190edbf3c514e66c38d22b691d88654d084))
* reconcile binaries taken over by mise ([2f48321](https://github.com/aaronflorey/bin/commit/2f4832164909d85ddbb131b6b8d27e9743d6e1c1))
* restore release-please history boundary ([007f666](https://github.com/aaronflorey/bin/commit/007f6660773900dd5f1c16e47b55a042cc470d7e))

## [2.7.0](https://github.com/aaronflorey/bin/compare/v2.6.0...v2.7.0) (2026-09-30)


### Features

* add macos app signing ([cfd883f](https://github.com/aaronflorey/bin/commit/cfd883f59922946429c0c469f4f5c565b463e071))
* add read-only artifact inspection ([3240497](https://github.com/aaronflorey/bin/commit/3240497609397b4fe17562d888cad7c13df91214))
* add repository search and release browsing ([8ee779d](https://github.com/aaronflorey/bin/commit/8ee779d96dcff0ce1a419f35b9138b20708814a7))
* **assets:** expose platform-compatible installable assets ([1471130](https://github.com/aaronflorey/bin/commit/147113080a1b0b66dcfa0aba98ba2b71e8d7ec9c))
* cache github responses ([1c0a3cd](https://github.com/aaronflorey/bin/commit/1c0a3cd47112b76747fa2882cc9b3965506972b6))
* carry bundled completion artifacts ([501e28a](https://github.com/aaronflorey/bin/commit/501e28a02b97a942b5945a9735c5f66fb3775420))
* carry bundled completion artifacts ([4248d9b](https://github.com/aaronflorey/bin/commit/4248d9b2fd045da94e924fe35134db94c8fdbebc))
* **config:** default use_gh_for_github_token to true ([5da1914](https://github.com/aaronflorey/bin/commit/5da1914ab21c9ee3ad36c5b1c0929b89e2515216))
* harden binary payload validation and selection ([4499d08](https://github.com/aaronflorey/bin/commit/4499d087a579b86923afeb08ccadc3a8d59bc845))
* **install:** select compatible products and release lanes ([8322028](https://github.com/aaronflorey/bin/commit/8322028815fc2baa27a5dd462167dd2bada46ac6))
* integrate managed completion lifecycle ([6e12db6](https://github.com/aaronflorey/bin/commit/6e12db615ad2e52f91eb51c12ce531ec2082b84e))
* **logging:** expose GitHub auth/rate-limit state and archive contents in errors ([1a513e1](https://github.com/aaronflorey/bin/commit/1a513e19d4044907ca3aad77ac33089342d94101))
* persist stable selection intent ([3e5145e](https://github.com/aaronflorey/bin/commit/3e5145e856305068bd8b3bfadba20f2e28fd470d))
* prefer bundled managed completions ([2ea9ebb](https://github.com/aaronflorey/bin/commit/2ea9ebbf3e43ae7ae1746465d5abb83022fe31d3))
* prefer bundled managed completions ([d1e0ccc](https://github.com/aaronflorey/bin/commit/d1e0ccc5167b4451d1d927a39970929f4209f01a))
* sync managed binary completions ([2d898a1](https://github.com/aaronflorey/bin/commit/2d898a1930843d5f0c750ce60fd5aa9934940cf9))


### Bug Fixes

* address release binary compatibility audit findings ([e9e7725](https://github.com/aaronflorey/bin/commit/e9e77252b0b5f0f6bfa5e963e5f7d27400405a1e))
* **assets:** log gzip inner name during decompression ([4c78b14](https://github.com/aaronflorey/bin/commit/4c78b14f4b854c8f177f176ea83c9ecf424f5d36))
* **assets:** preserve archive install selection ([1173539](https://github.com/aaronflorey/bin/commit/1173539109cb9371383dc98a276e53b6a148119a))
* bind checksums to exact artifacts ([1d7ef29](https://github.com/aaronflorey/bin/commit/1d7ef2931c50e2b937b15d5f2fae904525ff948e))
* bound artifact processing inventory ([41d8419](https://github.com/aaronflorey/bin/commit/41d84191375653ee48ab6d8649befc941d794089))
* commit binary installs recoverably ([ad8d74b](https://github.com/aaronflorey/bin/commit/ad8d74b6dba21949fb57482c4db8bebed7388473))
* **config:** recreate cached default path if missing ([16a0c67](https://github.com/aaronflorey/bin/commit/16a0c67d3a6574de4001ad14e04eaddee47619fd))
* contain remote artifact names ([11327d2](https://github.com/aaronflorey/bin/commit/11327d26162ce05d249da83c33c90cf66f5429f7))
* improve archive member resolution ([1ae6e0d](https://github.com/aaronflorey/bin/commit/1ae6e0d31f24bb678d0a730e5dc6fed4718e7b40))
* **install:** preserve requested release lane for existing binaries ([2ecd586](https://github.com/aaronflorey/bin/commit/2ecd5862b52e95ced5be2fb069c26b98f5838e2c))
* preserve Go import path separators ([c3750de](https://github.com/aaronflorey/bin/commit/c3750dea9bf2809b82bcfa52e3933ac662b8e1b3))
* process generic URLs through artifact resolver ([a8d392b](https://github.com/aaronflorey/bin/commit/a8d392b0e9260a85b042c9a1d7db05712a5cd0b0))
* replace binaries atomically ([2ab8115](https://github.com/aaronflorey/bin/commit/2ab8115e385930c9a69cd77c8814309016dd69da))
* resolve archive members by identity ([91a8629](https://github.com/aaronflorey/bin/commit/91a8629745cff221ad8ea8d40d38760cfdae38d0))
* resolve managed Windows targets ([e4cb2c5](https://github.com/aaronflorey/bin/commit/e4cb2c556c267b51a31c1161fcfb8fa16e1d2745))
* resolve release products before packaging ([1fbd6e6](https://github.com/aaronflorey/bin/commit/1fbd6e67f059534950fa3686e618f7cd77c1db2d))
* select dmg bundles by managed identity ([5eb2fef](https://github.com/aaronflorey/bin/commit/5eb2fef4cfa04b020a6be00b5a7b85d7a35042e1))
* smoketests failing ([5341066](https://github.com/aaronflorey/bin/commit/534106675b7860a0b6bf8bbc770840a8ade39a88))
* verify artifact integrity across installs ([c0b307a](https://github.com/aaronflorey/bin/commit/c0b307a10a3bf5b71d542aeeb7ed490396160309))
* warn when bundled completions are skipped ([770f256](https://github.com/aaronflorey/bin/commit/770f2567764cb225b481f7998832d7a138caf5da))
* warn when bundled completions are skipped ([1954251](https://github.com/aaronflorey/bin/commit/1954251fa1470789bdd6a231641160badd963303))

## [2.6.0](https://github.com/aaronflorey/bin/compare/v2.5.4...v2.6.0) (2026-07-09)


### Features

* installer hardening ([481f871](https://github.com/aaronflorey/bin/commit/481f87104f615cc97f2e917b037db3685d3f0f64))


### Bug Fixes

* **assets:** reject wrong-platform release assets ([d0b3c04](https://github.com/aaronflorey/bin/commit/d0b3c046103f39a21120fae51053b2c01631321c))
* improve provider export ([f1ebc0b](https://github.com/aaronflorey/bin/commit/f1ebc0bdd5413740b1e7bc279dd2f3d9c4219685))
* lock config file permissions ([56ac56e](https://github.com/aaronflorey/bin/commit/56ac56ea1eedcdd8e6aa6bc3c1ae48c30c1df855))
* preserve update failure accounting ([b1a4eeb](https://github.com/aaronflorey/bin/commit/b1a4eeba6d24ba5b542c3508a57ae4cb728e2400))
* validate imported binaries ([1e76486](https://github.com/aaronflorey/bin/commit/1e764866f301a5129c6df45b758169b714a2b15b))

## [2.5.4](https://github.com/aaronflorey/bin/compare/v2.5.3...v2.5.4) (2026-06-18)


### Bug Fixes

* **assets:** satisfy staticcheck switch lint ([52c0c04](https://github.com/aaronflorey/bin/commit/52c0c04388575643826edcd6442637e775c6aa95))

## [2.5.3](https://github.com/aaronflorey/bin/compare/v2.5.2...v2.5.3) (2026-06-11)


### Bug Fixes

* **assets:** add .sha to metadata suffixes to prevent selecting checksum files ([87fc4a1](https://github.com/aaronflorey/bin/commit/87fc4a19307d0f827c16a1a29a339628260ec1c5))
* **goinstall:** resolve latest from base module ([32a7732](https://github.com/aaronflorey/bin/commit/32a77325871f427575e6401b21e381ca1c91ece4))

## [2.5.2](https://github.com/aaronflorey/bin/compare/v2.5.1...v2.5.2) (2026-05-31)


### Bug Fixes

* **cmd:** ensure installed binaries are executable ([8d186f5](https://github.com/aaronflorey/bin/commit/8d186f597559f32363d879e9cc91bb8c7df16cd6))

## [2.5.1](https://github.com/aaronflorey/bin/compare/v2.5.0...v2.5.1) (2026-05-28)


### Bug Fixes

* **providers,config:** tighten checksum asset selection ([b8591ba](https://github.com/aaronflorey/bin/commit/b8591ba3005b07724ce1551c2b6ae6685a87ef4d))

## [2.5.0](https://github.com/aaronflorey/bin/compare/v2.4.0...v2.5.0) (2026-05-27)


### Features

* allow exporting a list of installed ([8afb4d8](https://github.com/aaronflorey/bin/commit/8afb4d867d49bf3b3ce367618d55a34c6b0120dc))
* **cmd,providers:** support multi-lane release installs ([fdebbe7](https://github.com/aaronflorey/bin/commit/fdebbe7f069697bb776fc3aed757b53ccb1e6bf3))
* **FN-002:** document multi-tool selection persistence ([5acd680](https://github.com/aaronflorey/bin/commit/5acd68045975e75eb4cde897203fcfde7be1f125))


### Bug Fixes

* **assets:** detect macOS .app bundles in zip/tar archives ([9c85443](https://github.com/aaronflorey/bin/commit/9c85443996dbdde021731f0bb5cc090055d9714c))
* **assets:** filter out .blockmap metadata files from release assets ([ee999dd](https://github.com/aaronflorey/bin/commit/ee999dd50d6543f00a4433744483d3a8fad4a48a))
* **cmd,config:** harden install and config flows ([6bba9a0](https://github.com/aaronflorey/bin/commit/6bba9a0e0ba6c3817aaf857619d0dc8adf3440c6))
* **cmd:** remove tui changelog browser ([2fbdbee](https://github.com/aaronflorey/bin/commit/2fbdbee59090be6dc3e112b70b1ddf9a82bd254a))
* **providers,assets:** handle final binary checksums ([59911b0](https://github.com/aaronflorey/bin/commit/59911b00a0e24e4ce2a16aa4820f66fc1cd4aa87))

## [2.4.0](https://github.com/aaronflorey/bin/compare/v2.3.0...v2.4.0) (2026-05-01)


### Features

* **cmd:** suggest managed names for partial targets ([ba4fa82](https://github.com/aaronflorey/bin/commit/ba4fa82e72fde7e176e9ae34ea112bc92b6030e2))
* **cmd:** suggest managed names for partial targets ([716e845](https://github.com/aaronflorey/bin/commit/716e84534f0a8d132de30e5346525ae7b2818209))
* **install:** support tracked dmg app installs ([d0653d2](https://github.com/aaronflorey/bin/commit/d0653d2bad6b5a878c0f6878db345ef394e6ad14))
* **list:** add json output format ([5a4a0a0](https://github.com/aaronflorey/bin/commit/5a4a0a0bd84e466eb48cd03e835a25f27132de8b))
* **remove:** add interactive multi-select removal flow ([deb3fb4](https://github.com/aaronflorey/bin/commit/deb3fb4ba855ac2af2a66c6f461b0296b87a242c))
* **remove:** add interactive multi-select removal flow ([5f3d47d](https://github.com/aaronflorey/bin/commit/5f3d47db8c86d7a5381f35173dc921fba6d27488))
* **tui:** add interactive changelog browser ([7729ae4](https://github.com/aaronflorey/bin/commit/7729ae476524aca57331d300f8d026d21a5d9362))
* **update:** Add interactive multi-select for no-arg updates ([2effacb](https://github.com/aaronflorey/bin/commit/2effacb9fff8c8b22025d1cfb050ce3025abe965))
* **update:** interactive multi-select for no-arg updates ([e4236f4](https://github.com/aaronflorey/bin/commit/e4236f48dac22bb3f5ec28a57b8bbc51366e9d73))


### Bug Fixes

* **assets,config:** restore tar archive detection ([0839c44](https://github.com/aaronflorey/bin/commit/0839c44fac1b053aecb325cb04811a99ca1a545c))
* **assets:** prefer native Linux binaries over AppImages ([97f00f9](https://github.com/aaronflorey/bin/commit/97f00f9c34d900d88eec657d0d745d22dab56a09))
* chown config dir and file to sudo user when installing globally ([636b0b9](https://github.com/aaronflorey/bin/commit/636b0b9ad0c9230c28bf2343b0730860053faeae))
* chown config dir/file to real user when installing via sudo ([d8a15ff](https://github.com/aaronflorey/bin/commit/d8a15ff6e6481a7be50bd166c912854e737d9a7d))
* **ci:** resolve lint findings ([3c3a52d](https://github.com/aaronflorey/bin/commit/3c3a52d5b7810162a63f97a865fcf98ff158861e))
* **config,providers,assets:** harden installs and retire todo ([4e13744](https://github.com/aaronflorey/bin/commit/4e13744910866d8e5e01447f2811cb7dc521b513))
* **config,update:** harden config persistence and prompts ([6304958](https://github.com/aaronflorey/bin/commit/6304958255ba2b04742e7aad6f2410d9dbbd08af))
* **install:** capture verbose logs and improve archive selection ([c7f7c2a](https://github.com/aaronflorey/bin/commit/c7f7c2a81ac2325a2b7322359f62ff2334b96498))
* **update:** skip interactive selector with --yes and --dry-run flags ([8d41741](https://github.com/aaronflorey/bin/commit/8d417419e29dff7b3c7e552b60ead6b2b3e61da5))

## [2.3.0](https://github.com/aaronflorey/bin/compare/v2.2.0...v2.3.0) (2026-04-12)


### Features

* **config:** Add gh token auth toggle and key hints ([e07d6bd](https://github.com/aaronflorey/bin/commit/e07d6bd090bdc16816bbc0feb43ad87e36292270))
* **run:** Auto-pass args and prune stale cached versions ([8e63212](https://github.com/aaronflorey/bin/commit/8e63212054ece00973136cce5bd909dad895d8dc))


### Bug Fixes

* **providers:** Satisfy staticcheck in GitHub auth guard ([75f3c55](https://github.com/aaronflorey/bin/commit/75f3c55d3227112809f256e7f49f8492f1cb6209))

## [2.2.0](https://github.com/aaronflorey/bin/compare/v2.1.2...v2.2.0) (2026-04-12)


### Features

* fix releases with multiple tools ([2a9ced6](https://github.com/aaronflorey/bin/commit/2a9ced652b9a2c6c58dff0c27d080868917b1422))
* **import:** Run ensure after import by default ([20ce645](https://github.com/aaronflorey/bin/commit/20ce645ee8630ae6a65fa4790f9c5daf0d4be39d))
* **run:** Add cached run command ([321fd3c](https://github.com/aaronflorey/bin/commit/321fd3cf317430092deeafcc1d44b296c0e7278f))
* **system-package:** Add opt-in system package install mode ([aace7b0](https://github.com/aaronflorey/bin/commit/aace7b04307de00c2633abb57229d16d6a3b9f52))


### Bug Fixes

* **assets:** Ignore metadata package names ([25d2b4c](https://github.com/aaronflorey/bin/commit/25d2b4c280985d7d278a08844d90f54a0ea618d8))
* **assets:** Skip package manager release artifacts ([b444d30](https://github.com/aaronflorey/bin/commit/b444d30bc23a23478d79bc671ee4b7842c33c003))
* **ensure:** Retry without package path on archive mismatch ([d6c3f83](https://github.com/aaronflorey/bin/commit/d6c3f83b4fce870b42576bc1e7a9b2850ba1b22d))

## [2.1.2](https://github.com/aaronflorey/bin/compare/v2.1.1...v2.1.2) (2026-04-08)


### Bug Fixes

* don't download .sbom.json files ([a1bf130](https://github.com/aaronflorey/bin/commit/a1bf130f7675a2dd4d0d05827ca1a3623c9b68fb))

## [2.1.1](https://github.com/aaronflorey/bin/compare/v2.1.0...v2.1.1) (2026-04-07)


### Bug Fixes

* panic in tie breaker code ([81c5ced](https://github.com/aaronflorey/bin/commit/81c5ced023599b81014ef20357b85f1b9f4a5a95))

## [2.1.0](https://github.com/aaronflorey/bin/compare/v2.0.0...v2.1.0) (2026-04-07)


### Features

* add generic url install ([49afd03](https://github.com/aaronflorey/bin/commit/49afd03c3efed20df456bcb33040d413edbee742))
* add support for multiple inputs when installing ([2ac472b](https://github.com/aaronflorey/bin/commit/2ac472beebef74db544e1488529b47a95fd6c8c3))


### Bug Fixes

* checksum issues ([94f2baf](https://github.com/aaronflorey/bin/commit/94f2baffd6b9640f0d46f11c4f5d0cbc51bb6cca))
* improve spinner code ([b679337](https://github.com/aaronflorey/bin/commit/b679337c28e44feb54475b323b38f425b05192de))
* **install:** honor interactive overwrite confirmation ([f099d42](https://github.com/aaronflorey/bin/commit/f099d422934241e4fc7b94bd3ee185acdda969b0))
* outdated output was broken ([1dfe42c](https://github.com/aaronflorey/bin/commit/1dfe42ce58853d39c6a810ddbf026dd6d885ab71))
* tie breaker breaking on negative scores ([c8c7638](https://github.com/aaronflorey/bin/commit/c8c7638b1f9a51e5b003bf465984da479fd894c5))

## [2.0.0](https://github.com/aaronflorey/bin/compare/v1.1.0...v2.0.0) (2026-04-01)


### Features

* add config-set command ([22d76e4](https://github.com/aaronflorey/bin/commit/22d76e49700a1ee3633bffb8f43f6e2f8e43d105))
* add GitHub Action for installing bin and managing binaries ([#4](https://github.com/aaronflorey/bin/issues/4)) ([ff211e3](https://github.com/aaronflorey/bin/commit/ff211e3d4bda2e35c6b1c018b0544adea5f311a7))
* add install script ([e8db3c6](https://github.com/aaronflorey/bin/commit/e8db3c6f2cfe33d5705aded0bfc1dda2afeff654))
* add min age for updates ([b9302d4](https://github.com/aaronflorey/bin/commit/b9302d45f62509c695e26f1e6fd9b9d6f11de608))
* add outdated command ([0881a36](https://github.com/aaronflorey/bin/commit/0881a36d985a7515f26049eecedee14796674f58))
* add version command ([b8543a2](https://github.com/aaronflorey/bin/commit/b8543a2febb92d621ee12b2bb1147f0170acdf3c))
* **cli:** add processing spinner hooks ([8dab9ee](https://github.com/aaronflorey/bin/commit/8dab9ee5bed6ae0af49a598ab1841c5a7de1eb60))
* **config:** add default_chmod option to control file permissions after install ([feef4c8](https://github.com/aaronflorey/bin/commit/feef4c812dff8a3293b4dc277d122d69098cf32e))
* **docker:** query Docker Hub for latest tags ([0843f5d](https://github.com/aaronflorey/bin/commit/0843f5d2f242c0fc4e7f01c13968745c804b392d))
* **docker:** support configurable wrapper run template ([80048e4](https://github.com/aaronflorey/bin/commit/80048e4af61f397c060a671660c8fddcb9ddcdce))
* **goinstall:** support sub-path in goinstall:// URLs ([640f47e](https://github.com/aaronflorey/bin/commit/640f47eba20c2017065fa67321a95ceb2e0f51fd))
* **hooks:** add pre/post lifecycle hooks for install, update, and remove ([16e7acf](https://github.com/aaronflorey/bin/commit/16e7acfb33744068017e93f2a776dc23b1737518))
* improve tie breaking of multiple options, add non-interactive flag ([9285419](https://github.com/aaronflorey/bin/commit/92854193640b28cd0fa6c110a77709a1805fa3b9))
* **install:** add --select flag for non-interactive asset selection and BIN_EXE_DIR env var ([1680836](https://github.com/aaronflorey/bin/commit/168083649755d5d48157638502e087705c084cdd))
* **installer:** enforce overwrite checks in path resolution ([1fbd659](https://github.com/aaronflorey/bin/commit/1fbd659b7b01a98772f29b9890f5839e0e367e81))
* **installer:** warn on duplicate managed binary hashes ([d713691](https://github.com/aaronflorey/bin/commit/d713691cfec877440a90ae9892810ae53a18ba1c))
* **install:** prefer release metadata for asset resolution ([2b79f29](https://github.com/aaronflorey/bin/commit/2b79f29bb6305586c79bab1c245dd9739d0fdba6))
* **install:** update existing binaries instead of duplicating ([9c249fd](https://github.com/aaronflorey/bin/commit/9c249fdf6a87bbc764ec79149901c994265fba47))
* **providers:** verify downloads against sha256 checksums ([79edcf5](https://github.com/aaronflorey/bin/commit/79edcf535ff964cc3d8a86ed64e087b53c0a8074))
* **remove:** add provider-specific cleanup hooks ([aca6c4a](https://github.com/aaronflorey/bin/commit/aca6c4a3e445033193df37ed87ff81a12fc318d3))
* resolve musl vs gnu for linux ([533e6d2](https://github.com/aaronflorey/bin/commit/533e6d2abd784431141de661bb8acff131edca3b))
* **update:** add configurable parallel update discovery ([fd2d3dc](https://github.com/aaronflorey/bin/commit/fd2d3dc47c3888345bba5811061f9110f9fbbfe6))
* **update:** support updating binaries by URL target ([67c66e2](https://github.com/aaronflorey/bin/commit/67c66e2b72a4b4dfb3bbd405fcf750790674185e))


### Bug Fixes

* $HOME expansion ([e357377](https://github.com/aaronflorey/bin/commit/e357377493c63ef38315afb95174bec3f1e8e4e0))
* **ci:** quote installer smoke job name ([3ea87a6](https://github.com/aaronflorey/bin/commit/3ea87a6d003fffc125863f50c136289afc2191d2))
* **config:** use cross-platform directory write probe ([18da200](https://github.com/aaronflorey/bin/commit/18da2004830789c27bd4f46a66c0680b05ed1c7e))
* **deps:** upgrade go-github to v73 and goldmark to v1.8.1 ([be1143d](https://github.com/aaronflorey/bin/commit/be1143d634885edf68c4d6c19f4864b334e48855))
* ensure config path is present ([91875ae](https://github.com/aaronflorey/bin/commit/91875aeb9f7c5730a6265d81080309d83dbe21cd))
* **gitlab:** return clear missing release errors ([32fa31d](https://github.com/aaronflorey/bin/commit/32fa31ddde287757fe2d94f948e85162aba0610f))
* **install,ci:** harden asset resolution and test installer script ([7290d60](https://github.com/aaronflorey/bin/commit/7290d603160001880b6d24e88a99ac882da87a5f))
* **installer:** improve home path matching ([44c42fc](https://github.com/aaronflorey/bin/commit/44c42fce143c19b79b96c4e8394d06f7dbf37263))
* **install:** preseed config for non-interactive bootstrap ([e23f0f5](https://github.com/aaronflorey/bin/commit/e23f0f5207729d5275d244ccf87c83579880d80b))
* lint failure in update ([dd0d1c6](https://github.com/aaronflorey/bin/commit/dd0d1c6d516aeb3886dec9a60ee88227eef7cb8f))
* **list:** correct column alignment when displaying pinned versions ([9a25872](https://github.com/aaronflorey/bin/commit/9a25872f5f22826413cdb664c86b59d8a61c5385))
* some tech debt ([9506f5a](https://github.com/aaronflorey/bin/commit/9506f5a1797d483e1d920e1194a1979eb7c30784))
* **update:** return non-zero exit when partial updates fail ([5879a82](https://github.com/aaronflorey/bin/commit/5879a82b8063f17910b5c90a8a847083ca1efa41))
* various fixes for edge case releases ([71b77cc](https://github.com/aaronflorey/bin/commit/71b77cc63f1995a821e1eb8d91787b81b150ea99))


### Performance Improvements

* **assets:** stream archive candidates to temp files ([c11eaca](https://github.com/aaronflorey/bin/commit/c11eaca232ce66deee00db1b045832007976d996))


### Miscellaneous Chores

* bump ([7b7e741](https://github.com/aaronflorey/bin/commit/7b7e741237c401eb2980dc6cf85420de1baa9f1a))

## [1.1.0](https://github.com/aaronflorey/bin/compare/v1.0.0...v1.1.0) (2026-03-24)


### Features

* Add `go install` ([#232](https://github.com/aaronflorey/bin/issues/232)) ([6a0f17e](https://github.com/aaronflorey/bin/commit/6a0f17e2c8b8ec71f9ed99570d6c94eb8910ed28))
* add github url normalisation ([d1be891](https://github.com/aaronflorey/bin/commit/d1be891d925af953d17d41db8845f93aebbc38d7))
* add import/export commands for portability ([07e3e09](https://github.com/aaronflorey/bin/commit/07e3e0960ba9ba9426dcc471e2f4116c92b55386))
* Bump Go version to 1.19 ([#150](https://github.com/aaronflorey/bin/issues/150)) ([963a6f4](https://github.com/aaronflorey/bin/commit/963a6f4010306b4efb3c32b5456fe7e66b4dba44))
* Bump Go version to 1.20 ([#169](https://github.com/aaronflorey/bin/issues/169)) ([eb65e2d](https://github.com/aaronflorey/bin/commit/eb65e2d4dbc28e71954d70cc063c514fb85eb127))
* Detect Go version in the pipeline ([#175](https://github.com/aaronflorey/bin/issues/175)) ([f715904](https://github.com/aaronflorey/bin/commit/f715904e0c3f503f9daaeca437ce7d17f6c926d4))
* filter releases by arch and remove common unwanted assets ([369652d](https://github.com/aaronflorey/bin/commit/369652d5208043885b23e9578d74fb1d704a273f))
* filter releases by arch and remove common unwanted assets ([44f5156](https://github.com/aaronflorey/bin/commit/44f5156bf050a0a54d85dc660f5fa23cfaa3c5e3))
* improves `bin ls` output ([#196](https://github.com/aaronflorey/bin/issues/196)) ([24eae61](https://github.com/aaronflorey/bin/commit/24eae6131ef72d9f34fecb28d1c2147ce6bbb780))


### Bug Fixes

* **docker:** init client from env variables available to configure docker ([#235](https://github.com/aaronflorey/bin/issues/235)) ([21392fe](https://github.com/aaronflorey/bin/commit/21392fef66be73e7381ab4488c1834174ad499c6))
* **ensure,update:** persist provider/path ([#254](https://github.com/aaronflorey/bin/issues/254)) ([7e93aa5](https://github.com/aaronflorey/bin/commit/7e93aa50b7238155f3c9bcac786fdee1be292a49))

# bin - Effortless Binary Manager

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![CI](https://github.com/aaronflorey/bin/actions/workflows/build.yml/badge.svg?branch=master)](https://github.com/aaronflorey/bin/actions/workflows/build.yml)
[![Release](https://github.com/aaronflorey/bin/actions/workflows/release.yaml/badge.svg)](https://github.com/aaronflorey/bin/actions/workflows/release.yaml)
[![Latest Release](https://img.shields.io/github/v/release/aaronflorey/bin)](https://github.com/aaronflorey/bin/releases/latest)

> **Note:** This is a fork of [marcosnils/bin](https://github.com/marcosnils/bin) with additional features including lifecycle hooks, configurable file permissions, non-interactive asset selection, `goinstall://` sub-path support, and more.

A lightweight, cross-platform binary manager that simplifies downloading, installing, and managing binaries without requiring root privileges.

![bin](https://user-images.githubusercontent.com/1578458/87901619-ee629a80-ca2d-11ea-8609-8a8eb39801d2.gif)

## 🚀 Why bin?

Modern development tools are increasingly distributed as single binary releases thanks to languages like Go, Rust, and Deno.
While this makes distribution easier, it creates challenges for updates and tracking.

`bin` solves these problems by:

- **Zero Configuration**: Works out of the box without complex setup, scoring & filtering found the right package
- **No Root Required**: Install binaries to user directories without `sudo`
- **Version Management**: Track, update, and rollback binary versions
- **Lightweight**: Minimal overhead compared to manually download and install releases
- **Multiple Sources**:
  - [GitHub Releases](#github-releases)
  - [Gitlab Releases](#gitlab-releases)
  - [Codeberg Releases](#codeberg-releases)
  - [Forgejo Releases](#forgejo-releases)
  - [Docker Images](#docker-images)
  - [Hashicorp Releases](#hashicorp-releases)
  - [Go Install](#go-install)
  - [Generic URLs](#generic-urls)

For a comprehensive list, see the [Tools Wiki](https://github.com/aaronflorey/bin/wiki/Tools-list).

## 📦 Installation

### Quick Install

Linux and macOS can install the latest release with the repo installer:

```bash
curl -fsSL https://raw.githubusercontent.com/aaronflorey/bin/master/install.sh | sh
```

To install system-wide into `/usr/local/bin`, run it with `sudo`:

```bash
curl -fsSL https://raw.githubusercontent.com/aaronflorey/bin/master/install.sh | sudo sh
```

The script detects your OS, architecture, user, and home directory, downloads the matching release binary to `/tmp/bin`, and then runs `bin install --force github.com/aaronflorey/bin` into:

- `~/.local/bin` for regular users
- `/usr/local/bin` for `sudo` or root

When `~/.config/bin/config.json` does not already exist, it also sets `default_path` to that install directory.

If you prefer not to pipe to a shell, download the script first and inspect it:

```bash
curl -fsSLO https://raw.githubusercontent.com/aaronflorey/bin/master/install.sh
sh install.sh
```

### Homebrew (macOS)

```bash
brew install aaronflorey/tap/bin
```

### Quick install from Scoop (Windows)

Run these commands to install `bin` from `scoop`.

```bash
scoop bucket add extras
scoop install extras/bin
```

### GitHub Action

Use this repo as a GitHub Action to install `bin` and manage binaries in your workflows.

```yaml
- uses: aaronflorey/bin@main
  with:
    version: latest          # optional, defaults to latest
    github-token: ${{ secrets.GITHUB_TOKEN }}
    install: |
      jqlang/jq
      sharkdp/bat
      BurntSushi/ripgrep@v14.1.1
```

After the action runs, `bin` and all installed binaries are available on `PATH` for all subsequent steps.

#### Inputs

| Input | Required | Default | Description |
| --- | --- | --- | --- |
| `version` | no | `latest` | Version of `bin` to install (e.g., `v1.1.0` or `1.1.0`) |
| `install` | no | _(none)_ | Newline-separated list of binaries to install (`org/repo` or `org/repo@version`) |
| `github-token` | no | `${{ github.token }}` | Token for GitHub API requests and downloading release assets |

#### Outputs

| Output | Description |
| --- | --- |
| `version` | The resolved version of `bin` that was installed (e.g., `v1.1.0`) |

#### Full example

```yaml
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - uses: aaronflorey/bin@main
        with:
          install: |
            jqlang/jq
            mikefarah/yq
            cli/cli@v2.67.0

      - run: jq --version
```

## 📚 Commands Reference

| Command                     | Description                                | Example                          |
| --------------------------- | ------------------------------------------ | -------------------------------- |
| `bin install <repo> [path]` or `bin install <repo>...` | Install one or many binaries                | `bin install github.com/cli/cli github.com/sharkdp/fd` |
| `bin search <query>...` | Search GitHub repositories | `bin search ripgrep` |
| `bin browse <source>` | Browse recent releases without installing | `bin browse github.com/sharkdp/hyperfine` |
| `bin list`                  | List installed binaries and versions       | `bin list`                       |
| `bin export [file]`         | Export installed binaries as JSON          | `bin export bins.json`           |
| `bin import [file]`         | Import binaries from JSON and ensure them  | `bin import bins.json`           |
| `bin outdated`              | Show binaries with newer versions available | `bin outdated --format=json`     |
| `bin update [binary...]`    | Update binaries (all or specified)         | `bin update`                     |
| `bin remove [binary...]`    | Remove binaries (aliases: `rm`, `r`, `uninstall`) | `bin remove gh kubectl`          |
| `bin move <binary> <dir\|path>` | Move a binary to another location (alias: `mv`) | `bin move bat /usr/local/bin`    |
| `bin ensure`                | Ensure all configured binaries are present | `bin ensure`                     |
| `bin pin <binary...>`       | Pin current version (prevent updates)      | `bin pin terraform`              |
| `bin unpin <binary...>`     | Unpin binaries (allow updates)             | `bin unpin terraform`            |
| `bin prune`                 | Remove missing binaries from database      | `bin prune`                      |
| `bin help`                  | Show help for any command                  | `bin help install`               |

`bin search` shows up to 20 GitHub repositories with their names, stars, descriptions, and a `bin browse` hint. GitHub search qualifiers work in a quoted query, for example `bin search 'ripgrep language:rust stars:>100'`. Search results describe repositories; they do not guarantee an installable binary.

`bin browse` shows or selects from a provider's recent releases using asset metadata only; it does not download or validate release payloads. See the [CLI reference](docs/cli.md#search-and-browse) for exact-tag selection, non-interactive listing, and provider details.

**Tips**: if `bin` cannot tell which tool you want, or picks another one, try `bin install -a` to show all compatible options for the current platform without scoring.
For commands that target managed binaries (for example `update`/`outdated`/`ensure`), you can use a unique prefix (like `uni`) and `bin` will suggest a matching managed name.
`bin list` shows whether an entry is managed as a direct `binary` or a `system-package:<type>` install.

When a release publishes multiple installable tools, `bin install` now selects by logical tool name (not raw archive filename):
- Interactive mode prompts you to choose when your requested name maps to multiple tool candidates.
- `--non-interactive` fails fast with an ambiguity error so CI does not silently pick the wrong tool.
- `--select <token>` still bypasses the prompt by choosing an exact selection token.
- The selected logical tool is persisted and reused by `bin update` and `bin ensure`, so later runs keep fetching the same sibling tool.
- Alias behavior is supported for repos that publish `*-cli` assets: requesting `weave` can resolve to `weave-cli` when no exact `weave` tool exists, while distinct tools like `weave-driver` remain separate.
- Downloaded release assets must resolve to a native executable, a shebang script, or an executable archive entry. Libraries, wheels, metadata, and ordinary source files are not installed as binaries.
- An install without a version tracks the release lane (the tag prefix, such as `v` or `rc`) of the source's latest release, falling back to the newest listed release with an asset for your platform; use an explicit release URL to select another lane.

When installing multiple repos in one command, custom paths are not supported. Use either `bin install <repo> [path]` for a single repo or `bin install <repo>...` for many repos.

`bin export` writes JSON to stdout by default and can write to a file when `[file]` is provided.
`bin import` reads JSON from stdin by default and can read from a file when `[file]` is provided.
`bin remove` with no arguments opens an interactive multi-select picker of configured binaries.
By default it runs `ensure` for imported/updated entries after writing config; use `--skip-ensure` to skip that step.
`bin outdated` supports `--format=text` (default) and `--format=json`.
`bin update` with no arguments opens an interactive multi-select list of outdated binaries; confirm to update the selected entries. By default, it keeps going when one binary update fails, then exits with code `4` if any selected update failed; use `--continue-on-error=false` to stop on the first per-binary failure instead. Pre/post update hooks still run as global blockers.
Imported binaries are mapped to your local default path using the exported binary `name`.

```shell
bin export > bins.json
bin import < bins.json
```

### System package installs

`bin install` ranks direct binaries, system packages and app bundles from a release in a single pass. A compatible direct binary wins by default; the flags below prefer or require the assets that are meant for the local package manager or platform installer.

```shell
# Require a system package artifact
bin install --system-package github.com/getpaseo/paseo Paseo

# Rank system packages and app bundles above direct binaries
bin install --prefer-system-package github.com/getpaseo/paseo Paseo

# See every compatible candidate, labelled with its kind
bin install --all github.com/yjid/kensaku

# Restrict system package selection to a specific artifact type
bin install --prefer-system-package --package-type dmg github.com/getpaseo/paseo Paseo
```

Supported system package types today are:

- Linux: `deb`, `rpm`, `apk`, `flatpak`
- macOS: `dmg`, and `app` (a tar or ZIP archive holding one top-level `.app` bundle; the release filename may be generic)

On macOS, `.dmg` and app archive installs are app-focused rather than binary-focused. `--package-type app` requires an app even when a release also publishes a CLI. A generic archive is treated as an app candidate on macOS and accepted only when its contents hold one top-level `.app` bundle. `bin` mounts a disk image (accepting an embedded license agreement) or unpacks the archive, copies the single `.app` bundle into `/Applications`, stores the installed app bundle name in config, and then uses that metadata so `update`, `ensure`, and `remove` continue to work. These updates only consider assets of the installed kind.

When a macOS release publishes both a CLI binary and a `.dmg` or app archive, the binary is chosen unless you pass `--prefer-system-package` or `--system-package`; then a `.dmg` is chosen over an app archive. For example:

```shell
bin install --system-package --package-type dmg github.com/getpaseo/paseo Paseo
```

Windows-only installers such as `.exe` are never candidates on non-Windows platforms, so they are not a macOS fallback. If the best candidate fails to install, `bin` reports the error instead of retrying another kind; use `--select` or the flags above to choose another one.

To install another package from a source you already manage, add `--new`.
For example, keep the imgopter CLI and also install its macOS app:

```shell
bin install --new --system-package --package-type dmg github.com/auron-labs/imgopter
```

For two direct binaries from one source, use `--new` with a different name or
path and `--select` when needed to choose the other asset. Each installation
keeps its own config entry and selection metadata for later updates. `--new`
bypasses the existing-entry lookup; it does not imply `--force`. Without
`--new`, installing an already managed source keeps the existing update behavior.

## 🎯 Supported providers

### GitHub Releases

Github provider will use Github API to found releases matching your workstation specs.

At the moment, `bin` does only consider the [latest release from Github](https://docs.github.com/en/rest/reference/repos#get-the-latest-release) according to the following definition:

> The latest release is the most recent non-prerelease, non-draft release, sorted by the `created_at` attribute. The `created_at` attribute is the date of the commit used for the release, and not the date when the release was drafted or published.

You _can_ however install a specific pre-release by specifying the URL for the pre-release, e.g. `bin install https://github.com/bufbuild/buf/releases/tag/v0.40.0`.

#### Configuration

| Environment Variable | Mandatory | Description                                                                                                                                                                                                                                |
| -------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `GITHUB_AUTH_TOKEN`  | no        | set a [token](https://docs.github.com/en/github/authenticating-to-github/creating-a-personal-access-token). The access token used with `bin` does not need any scopes to avoid rate limit or if you need to download from private repo\*\* |
| `GHES_BASE_URL`      | no        | [github enterprise](https://github.com/github/gh-es) base URL (often is your GitHub Enterprise hostname).                                                                                                                                  |
| `GHES_UPLOAD_URL`    | no        | [github enterprise](https://github.com/github/gh-es) upload URL (often is your GitHub Enterprise hostname).                                                                                                                                |
| `GHES_AUTH_TOKEN`    | no        | [github enterprise](https://github.com/github/gh-es) auth token similar to `GITHUB_AUTH_TOKEN`.                                                                                                                                            |

You can also enable GitHub CLI token lookup with:

```shell
bin set-config use_gh_for_github_token true
```

When enabled, `bin` will run `gh auth token` for GitHub.com requests when no `GITHUB_AUTH_TOKEN`/`GITHUB_TOKEN` is set. This is enabled by default; set it to `false` to disable:

```shell
bin set-config use_gh_for_github_token false
```

#### Usage

```shell
# installs latest Kind release
bin install github.com/kubernetes-sigs/kind

# installs multiple repositories sequentially into default path
bin install github.com/kubernetes-sigs/kind github.com/sharkdp/fd github.com/cli/cli

# installs a specific release
bin install github.com/kubernetes-sigs/kind/releases/tag/v0.8.0

# installs latest on a specific path
bin install github.com/kubernetes-sigs/kind ~/bin/kind

# installs latest on a specific path and show all possible download options (skip scoring & filtering)
bin install -a github.com/yt-dlp/yt-dlp
```

or explicit

```shell
bin install --provider github github.companyname.com/custom/repo
```

### Gitlab Releases

Gitlab provider will use Gitlab API to found releases matching your workstation specs

#### Configuration

| Environment Variable | Mandatory | Description                                                                                                                                                                                                                                                                                                                   |
| -------------------- | --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GITLAB_TOKEN`       | yes       | now gitlab enforce token usage and don't have public api, you could setup a [personal access token](https://docs.gitlab.com/user/profile/personal_access_tokens/), a [GAT](https://docs.gitlab.com/user/group/settings/group_access_tokens/) or a [PAT](https://docs.gitlab.com/user/project/settings/project_access_tokens/) |

#### Usage

```shell
bin install gitlab.com/gitlab-org/cli
```

or explicit

```shell
bin install --provider gitlab gitlab.companyname.com/custom/repo
```

### Codeberg Releases

Codeberg provider uses the Gitea/Forgejo API (GitHub-compatible) to find releases matching your workstation specs. Codeberg is a free and open-source alternative to GitHub, hosted at [codeberg.org](https://codeberg.org).

#### Configuration

| Environment Variable | Mandatory | Description                                                                                                               |
| -------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------- |
| `CODEBERG_TOKEN`     | no        | set a [token](https://docs.codeberg.org/advanced/access-token/) for authentication. Useful for rate limiting or private repos |

#### Usage

```shell
# installs latest mergiraf release
bin install codeberg.org/mergiraf/mergiraf

# installs a specific release
bin install codeberg.org/mergiraf/mergiraf/releases/tag/v1.0.0

# installs latest on a specific path
bin install codeberg.org/mergiraf/mergiraf ~/bin/mergiraf
```

or explicit

```shell
bin install --provider codeberg codeberg.org/custom/repo
```

For self-hosted instances, use the [Forgejo provider](#forgejo-releases).

### Forgejo Releases

Forgejo provider finds releases on any [Forgejo](https://forgejo.org) instance served over HTTPS at the root of its host. [code.forgejo.org](https://code.forgejo.org) is detected automatically; other hosts need `--provider forgejo`.

#### Configuration

| Environment Variable       | Mandatory | Description                                                                                                                      |
| -------------------------- | --------- | -------------------------------------------------------------------------------------------------------------------------------- |
| `FORGEJO_TOKEN_<hostname>` | no        | token for one host, with the dots in its name written as underscores (`FORGEJO_TOKEN_git_example_com`). Takes precedence over `FORGEJO_TOKEN` |
| `FORGEJO_TOKEN`            | no        | token for any other Forgejo host. `CODEBERG_TOKEN` is never used by this provider                                                 |

#### Usage

```shell
# a self-hosted instance
bin install --provider forgejo git.example.com/owner/repo

# a specific release
bin install --provider forgejo git.example.com/owner/repo/releases/tag/v1.0.0
```

### Docker Images

Docker is also supported or any Docker client compatible runtime.

#### Configuration

Any variable supported by Docker, see [https://docs.docker.com/reference/cli/docker/](https://docs.docker.com/reference/cli/docker/)

#### Usage

```shell
# install the `light` tag for terraform
bin install docker://hashicorp/terraform:light

# install the latest version of calico/node
bin install docker://quay.io/calico/node
```

For other runtime (like Podman) or for remote docker engine, simply export `DOCKER_HOST` envvar:

```shell
export DOCKER_HOST="unix:///path/to/unix/socket"
bin install docker://quay.io/calico/node
```

### Hashicorp Releases

#### Configuration

None.

#### Usage

Hashicorp have a [dedicated releases](https://releases.hashicorp.com) page and don't use github/lab releases, `bin` support it.

```shell
bin install --provider hashicorp https://releases.hashicorp.com/terraform/1.12.1
```

If you need multiple versions, specify a destination

```shell
bin install --provider hashicorp https://releases.hashicorp.com/terraform/1.5.7 ~/bin/terraform-1.5.7
bin install --provider hashicorp https://releases.hashicorp.com/terraform/1.12.1 ~/bin/terraform-1.12.1
```

### Go Install

#### Configuration

Ensure `go` is present in your `PATH`.

#### Usage

`bin` will run go install, and copy the file from `GOPATH` to your dest.

```shell
bin install goinstall://github.com/jrhouston/tfk8s@v0.1.8
```

### Generic URLs

Use the generic provider for direct HTTP(S) download URLs that are not tied to GitHub/GitLab/Codeberg/Forgejo/HashiCorp.

`bin` resolves metadata using `HEAD` (with a lightweight `GET` fallback when needed), then:

1. Reads `Content-Disposition` filename when present.
2. Falls back to the final redirect URL filename.
3. Falls back to the original URL filename.
4. Fails if no version is found

Automatic update detection requires a semver-like token in that resolved filename (for example `tool_0.16.0_darwin_arm64`).
If no version can be inferred from metadata/filename, generic provider operations fail with an error.

#### Usage

```shell
# auto-detected fallback provider for unknown HTTP(S) hosts
bin install https://downloads.example.com/tools/server-linux-x64_0.16.0

# force generic provider explicitly
bin install --provider generic https://downloads.example.com/tools/server-linux-x64_0.16.0
```

## 🔧 Configuration

### Configuration file

`bin` maintains a configuration file to track installed binaries.

#### Linux/MacOS

Path to the configuration directory respects the `XDG Base Directory specification` using the following strategy:

- Honor `BIN_CONFIG` is set
- To prevent breaking of existing configurations, check if `$HOME/.bin/config.json` exists and return `$HOME/.bin`
- If `XDG_CONFIG_HOME` is set, return `$XDG_CONFIG_HOME/bin`
- If `$HOME/.config` exists, return `$home/.config/bin`
- Default to `$HOME/.bin/`

#### Windows

Same than linux but uses `%USERPROFILE%` without `XDG_CONFIG_HOME`.

### Binary Storage

By default, `bin` stores binaries in:

- **Linux/macOS**: `~/.local/bin/`
- **Windows**: `%LOCALAPPDATA%\bin\`

Ensure this directory is in your `$PATH`.

## 🤝 Contributing

There are some bugs, and the code has not been tested due to a lack of time, but contributions are welcome, and I'll be happy to discuss and review them.

- Report bugs or request features via [GitHub Issues](https://github.com/aaronflorey/bin/issues)
- Submit pull requests for improvements
- Update documentation

## 🛠️ Development

Local setup, build, test, lint, and release commands are documented in [docs/development.md](docs/development.md).

## 📄 License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## 📋 Rationale

`bin` started as an idea given the popularity of single binary releases due to the surge of languages like Go, Rust, Deno, etc which can easily produce dynamically and statically compiled binaries.

I found myself downloading binaries (or tarballs) directly from VCS (Github mostly) and then it was hard to keep control and update such dependencies whenever a new version was released. So, with the objective to solve that problem and also looking for something that will allow me to get the latest releases, I created `bin`.

In addition to that, I was also looking for something that doesn't require `sudo` or `root` privileges to install these binaries as downloading, making them executable and storing it somewhere in your PATH would be sufficient.

After I finished the first MVP, a friend pointed out that [brew](https://brew.sh) was now supported in linux which almost made me abandon the project. After checking out brew (never been an osx user), I found it a bit bloated and seems to be doing way more than what I'm actually needing. So, I've decided to continue `bin` and hopefully add more features that could result useful to someone else.

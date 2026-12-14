# Distribution

**How the release artifacts are built, checked and published**: the Claude
Desktop bundles in detail, and where each other channel is assembled,
validated and pushed.

> **Diátaxis type**: Reference & Explanation · **Audience**: 🛠️ Contributors & maintainers

What a user installs, and how they verify it, is on the documentation site:
[Installation](https://docs.jmrp.io/gitlab-mcp-server/install/overview/), one
page per channel, and the
[Claude Desktop Extension](https://docs.jmrp.io/gitlab-mcp-server/claude-desktop/)
page. This page is the other half: what produces those artifacts and what
refuses a bad one. The release workflow's own sequence (draft, attest,
publish, read back) is described in
[Release Process](release-process.md), and the settings it depends on that live on
GitHub rather than in the tree are in
[Repository Settings](repository-settings.md).

---

## The Claude Desktop bundles

### Build locally

```bash
make mcpb          # the three per-OS bundles and the universal one, in dist/
make check-mcpb    # validates mcpb/manifest.json and the three manifests derived from it with the official MCPB CLI
```

`make mcpb` needs macOS, because it merges the two darwin binaries with
`lipo` and stops at once without it; packing needs nothing beyond Go. The
target cross-compiles the darwin arm64 and amd64 binaries and merges them,
cross-compiles the Windows amd64 binary and the Linux amd64 and arm64
binaries, each into a `dist/local_<goos>_<goarch>/` directory, writes their
`dist/THIRD_PARTY_NOTICES` with `cmd/gen_third_party_notices` (from the
module cache), and packs the four bundles with the `mcpb` subcommand of
[`cmd/release_packages`](cmd-utilities.md#release_packages).

`make check-mcpb` runs `npx @anthropic-ai/mcpb@$(MCPB_CLI_VERSION) validate`
over `mcpb/manifest.json`, then over the manifest `release_packages
mcpb-manifest` derives for each of `darwin`, `win32` and `linux`, each in a
temporary directory with a copy of the icon, since the CLI looks for the icon
beside the manifest it validates. CI runs it in the Markdown job, which sets
Go up for it.

### What a bundle carries

Every bundle uses the same layout and carries the entries its system needs,
in this order:

```text
manifest.json                                 every bundle
icon.png                                      every bundle
LICENSE                                       every bundle
THIRD_PARTY_NOTICES                           every bundle
server/gitlab-mcp-server                      macOS universal binary: darwin, universal
server/gitlab-mcp-server.exe                  Windows amd64: windows, universal
server/linux/launch.sh                        Linux launcher: linux, universal
server/linux/gitlab-mcp-server-linux-amd64    linux, universal
server/linux/gitlab-mcp-server-linux-arm64    linux, universal
```

`manifest.json` comes first, so a reader that streams the archive finds it
before the binaries. The entries are written in this order, each recorded as
a Unix file with its mode set (0755 for the servers, 0644 for the rest), at
1980-01-01 00:00:00, deflated, with no extra field and no directory entry,
which is what `zip -X -D` wrote when a script packed them: the same inputs
make the same bytes on every run, so the SHA-256 `server.json` declares for a
bundle depends on what it packs and on nothing else.

The command finds each binary under the distribution directory by the part
of its path that names its build (`darwin_all`, `windows_amd64`,
`linux_amd64`, `linux_arm64`), which matches both the
`dist/<id>_<goos>_<goarch>[_<variant>]/` directories GoReleaser writes and
the `dist/local_<goos>_<goarch>/` ones `make mcpb` writes. Exactly one match
is accepted for each: with two, the bundle would carry whichever a walk of
the directory found first, so the command names them and stops.

### The per-OS manifests

The universal bundle packs `mcpb/manifest.json` as it is: its base command is
the macOS universal binary, with overrides for `win32` and `linux`. A per-OS
bundle packs the manifest `release_packages mcpb-manifest` derives from it,
which lists only that platform in `compatibility.platforms`, makes that
platform's command the base command, carries no override, and names as the
server's `entry_point` the first path that command line names inside the
bundle (the binary, or the launcher `/bin/sh` runs). Nothing else differs,
the extension name above all, so any of the four installs over any other. The
command stamps the packed manifest's `version` with the version it was given.

### What the build refuses

The previous run's bundles are removed before anything else, and until every
check has passed any exit removes this run's too, so a refused set never
leaves a bundle behind for a later step or a developer to take for this
version. They go as a set: a release declares three of them, and a later step
handed two would publish a registry entry short of a system.

After packing, the command reads each archive back and refuses the whole set
unless:

- each archive carries exactly its list of entries, in order;
- the launcher and the Unix binaries are recorded as Unix files with mode
  `0755` (`-rwxr-xr-x unx`). Every mode is set rather than inherited, since
  the zip records it and a mode that followed the builder's umask would make
  the same inputs pack differently;
- each packed manifest agrees with its archive: its `version` is the one
  given, the server's `entry_point` and the `icon` are in the archive, and every
  `${__dirname}` path that its command, its arguments and each platform
  override name is present;
- every override is keyed `darwin`, `win32` or `linux` and listed in
  `compatibility.platforms`, and every listed platform but the one the base
  command serves has an override;
- `compatibility.platforms` names exactly the platforms the archive carries a
  server for;
- no override declares `env`, and none declares `args` when the base `args`
  are not empty.

The platform rules run both ways because a platform listed without an
override would be handed the base command, the macOS binary in the universal
bundle, and a platform left out of the list is one Claude Desktop marks the
bundle incompatible on. The `env` rule exists because Claude Desktop applies
an override's `env` in place of the base one rather than merging the two, so
an override carrying one would start the server without `GITLAB_TOKEN`; an
override's `args` replace the base `args` the same way.

### Size limits

The command prints each bundle's download size, unpacked size, entry count,
largest entry and compression ratio, and in GitHub Actions writes the sizes to
the job summary. It fails on Claude Desktop's own limits, read from its
extension runtime (2.7032.0), since Claude Desktop refuses to install a bundle
past any of them:

| Limit                       | Value    |
| --------------------------- | -------- |
| Entries in the archive      | 100,000  |
| One entry, unpacked         | 512 MiB  |
| The whole archive, unpacked | 2048 MiB |
| Unpacked size over archive  | 50 times |

It warns, and does not fail, when a per-OS bundle passes 50 MiB to download or
256 MiB unpacked: directories that score MCP servers stop reading a bundle
past those sizes and then report its provenance, licence and maintenance as
unverified, which is what happened to the single bundle 3.1.0 shipped. The
universal bundle is over both by design and declared nowhere a directory
reads, so it is measured and not warned about.

### How the Linux entry is held to its rules

What the launcher does, and why it runs through `/bin/sh` and ends in `exec`,
is on the site under
[How the Linux entry starts](https://docs.jmrp.io/gitlab-mcp-server/claude-desktop/#how-the-linux-entry-starts).
Two details belong here. The launcher (`mcpb/linux/launch.sh`) exits `127`
when the binary for the machine is missing from the extension and `126` when
it is not executable and `chmod` cannot make it so. And Claude Desktop's Linux
build (read from 2.7032.0) extracts every file with mode `0600` and restores
`0700` only on entries whose recorded mode has the owner execute bit, which is
why the build records `0755` on the binaries; the launcher's own `chmod`
covers an archive that lost those bits.

### Tests

| Test                             | What it holds                                                                                                                                                                                                                                                                                                                                                   |
| -------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `scripts/mcpb_launch_sh_test.go` | Drives the launcher with stub binaries under `/bin/sh`, `dash`, `busybox sh` and `bash --posix`, whichever the machine has, and runs `shellcheck` on it                                                                                                                                                                                                         |
| `cmd/release_packages`           | Pins the manifest values the bundle layout depends on; holds the build to a record of what `scripts/build-mcpb.sh` packed and said from stand-in binaries, entry for entry, every refusal its rules and size limits exist for, both `dist/` layouts, and two runs to the same bytes; and the per-OS manifests to what `mcpb/platform.jq` derived, byte for byte |

A busybox built with standalone applets, like the `busybox-static` on GitHub's
runner, runs its own `uname` and `chmod` whatever `PATH` says, so under it the
cases that need a stub check the binary for the real machine instead, and the
two that cannot (an unsupported machine type, a failing `chmod`) are skipped
with the reason.

The launcher's tests are a file of the Go package `scripts` built on Linux
alone, the one system the launcher runs on, while the package's other files
are built on the systems their own programs run on. They run in CI's
supply-chain job (`go test ./scripts/`). On a
machine without `shellcheck` or one of the shells, the cases that need it
skip; in CI, where GitHub sets `CI`, they fail instead, so the job cannot pass
with them unrun. The command's tests run with every Go package.

### Why a Go command, with fixed timestamps

A `.mcpb` is a plain zip with `manifest.json` at its root, so the command
writes it with `archive/zip` and records every entry at the zip epoch. The
same inputs produce the same bytes, which matters because `server.json`
records each declared bundle's SHA-256, and a hash that changes because the
clock moved tells a verifier nothing. The entries are deflated at the best
level `compress/flate` has: the bytes are not Info-ZIP's, so the bundles'
hashes changed once when the build moved from `zip` to Go, and the release
stamp computes them again on every release anyway.

It used to shell out to `npx --yes @anthropic-ai/mcpb@<pin>`, which pinned the
CLI but resolved its dependency tree fresh from the registry on every release,
inside the job that holds this project's signing and publishing identities,
and then to `zip`, `unzip` and `jq`. The command imports the standard library
and this module and nothing else, which rule 2 of
[`audit_supply_chain`](cmd-utilities.md#audit_supply_chain) holds it to there.
The pinned CLI (`MCPB_CLI_VERSION` in the Makefile) is now run only by
`make check-mcpb`, which validates and packs nothing.

### In a release

The release job builds the four bundles from the GoReleaser artifacts (the
`universal_binaries` darwin build included) with
`go run ./cmd/release_packages/ mcpb`, uploads them as release assets and attests each one with
`actions/attest-build-provenance`, the universal one included. A rehearsal
builds them and uploads nothing. They are built before the stamp because
GoReleaser does not produce them, so they are absent from the signed
`checksums.txt`, and appending them there would invalidate the Cosign
signature over it.

The release stamp, `go run ./cmd/release_packages/ stamp`, takes the bundles
to declare as its third argument, comma-separated: in a release, the three
per-OS ones. It writes one
`mcpb` entry per bundle in `server.json`, each with its own identifier and a
`fileSha256` hashed from the file, and refuses, before writing anything, a set
that does not serve `darwin`, `win32` and `linux` exactly once: a registry
entry has no platform field, so the universal bundle beside them would make
each system installable two ways with nothing to choose by. The same stamp
stamps the version of `mcpb/manifest.json`, the flow that versions
`server.json`, and the stamped manifests are committed back to `main`. It
writes each file byte for byte as the shell script it replaced wrote it with
jq, which `testdata/release_stamp.json` records and its tests replay.

### Files

| Path                             | Purpose                                                                                                                                                                                           |
| -------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mcpb/manifest.json`             | MCPB manifest (source of truth; version stamped per release)                                                                                                                                      |
| `mcpb/icon.png`                  | 512×512 icon rendered from `site/public/favicon.svg` by `make brand-rasters`                                                                                                                      |
| `mcpb/linux/launch.sh`           | Linux entry point: picks the amd64 or arm64 binary by `uname -m`                                                                                                                                  |
| `cmd/release_packages`           | Bundle assembly, the per-OS manifest derivation, deterministic packing, the size report, the checks on each archive, and their tests, the manifest values the bundle layout depends on among them |
| `scripts/mcpb_launch_sh_test.go` | Tests of the Linux launcher, run in CI                                                                                                                                                            |
| `PRIVACY.md`                     | Privacy policy referenced by the manifest                                                                                                                                                         |

### Privacy policy and directory submission

The manifest's `privacy_policies` names [PRIVACY.md](../../PRIVACY.md), by its
URL on GitHub, and the [GitLab Privacy Statement](https://about.gitlab.com/privacy/).
Directory submissions for desktop extensions go through Anthropic's
[submission form](https://claude.com/docs/connectors/building/submission),
which requires the documentation URL, the privacy policy, the icon, and test
credentials.

---

## The other channels

Each channel publishes from a job of its own in
`.github/workflows/release.yml`. The npm, PyPI and NuGet jobs take the
binaries the release already published, check them against the signed
`checksums.txt`, assemble their packages from them and validate what they
built before anything is pushed; the Homebrew formula and the winget
manifests point at the release assets themselves. The `make` targets run the
same scripts by hand, and each package target takes the directory of release
binaries as a variable (`NPM_BINARIES`, `PYPI_BINARIES`, `NUGET_BINARIES`).

| Channel  | Assemble                                    | Validate                                                                                                                                                                    | Publish                                                                                                                       | Release job    |
| -------- | ------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- | -------------- |
| npm      | `make gen-npm` (`release_packages npm`)     | `make validate-npm` in a `node:26` container, `release_packages validate-npm` in the release job, `make validate-npm-local` on a disposable machine                         | `scripts/publish-npm.sh`; `make publish-npm-dry` and `make publish-npm` by hand                                               | `npm`          |
| PyPI     | `make gen-pypi` (`release_packages pypi`)   | `make validate-pypi` in a `python:3.14-slim` container, `release_packages validate-pypi` in the release job, `make validate-pypi-local` on a disposable machine             | `scripts/publish-pypi.sh --trusted-publishing`; `make publish-pypi-dry` and `make publish-pypi` by hand                       | `pypi`         |
| NuGet    | `make gen-nuget` (`release_packages nuget`) | `make validate-nuget` in the .NET SDK container pinned by digest, `release_packages validate-nuget` in the release job, `make validate-nuget-local` on a disposable machine | `scripts/publish-nuget.sh`; `make publish-nuget-dry` and `make publish-nuget` by hand                                         | `nuget`        |
| Homebrew | `release_packages homebrew`                 | Its `--dry-run`, in a rehearsal                                                                                                                                             | The same subcommand pushes the formula to `jmrplens/homebrew-tap`                                                             | `homebrew`     |
| winget   | `komac update`, pinned and hash-checked     | `komac update --dry-run`, in a rehearsal; Microsoft's validation of the pull request                                                                                        | A version pull request to `microsoft/winget-pkgs` through the `jmrplens/winget-pkgs` fork, unless one is open or merged there | `winget`       |
| Registry | `release_packages stamp`                    | `make check-server-json`; `make check-server-json-packages` downloads every declared artifact                                                                               | `mcp-publisher publish`                                                                                                       | `mcp-registry` |
| LobeHub  | `make gen-lhm-manifest`                     | `make check-lhm-manifest`                                                                                                                                                   | `make publish-lobehub`, by hand from a machine with `lhm login` and `lhm github connect` done                                 | none           |

Every `release_packages` subcommand is [`cmd/release_packages`](cmd-utilities.md#release_packages).
The jobs that hold a publishing credential (`npm`, `pypi`, `nuget`,
`homebrew`, `mcp-registry`) take it as the artifact the `release-tools` job
builds once per run, each checking it against the SHA-256 that job printed
before running it, and `commit-manifests` builds it from its own checkout of
`main` with the Go cache off.

`release_packages verify-published` (the `verify-published` job) reads the
npm, PyPI and NuGet packages back out of their registries and compares the
binaries inside them with the signed `checksums.txt`, and the Homebrew tap,
the winget pull request, the MCP Registry entry and the manifest commit to
`main` all wait on it. It runs minutes after the pushes, so a version a
registry does not serve yet is waited for rather than reported, from two
allowances. npm and PyPI share a budget of seconds slept between attempts
(`--retry-budget`, 480 in the release job). NuGet has a deadline of its own
(`--nuget-deadline`, 40 minutes), counted from the start of the run, because
nuget.org validates every push before it serves it, and does so while the
other two are waited for: on 3.1.0 the last package was served 23 minutes
after the step started, which one shared budget of eight minutes could not
cover. The pointer's index lists the versions already published until the
new one is served, so an index that does not list it yet is waited for too.
The job's timeout (50 minutes) is sized to outlast the deadline and the
downloads after it. A digest that does not match is reported at once,
whatever is left to wait, and `--retry-budget 0`, the out-of-band run days
later, waits for nothing.

The PyPI upload is steps of the repository's own rather than
`pypa/gh-action-pypi-publish`, whose generated container action runs an image
pypa names by a registry tag, in the job that holds the identity PyPI trusts
(issue 1243). `scripts/publish-pypi.sh --trusted-publishing` installs twine and
`pypi-attestations` into a throwaway venv from
`.github/requirements/pypi-publish.txt`, a lock compiled with `pip-compile
--generate-hashes --strip-extras` from `pypi-publish.in` beside it, under the
Python 3.12 the runner's own `python3` is, in `--require-hashes` mode and from
wheels only; runs `twine check --strict`; signs a PEP 740 publish
attestation for each wheel with the job's identity; exchanges the job's OIDC
token for an upload token the way PyPI documents trusted publishing by hand
(the audience `https://pypi.org/_/oidc/audience` publishes, then a POST to
`https://pypi.org/_/oidc/mint-token`); and hands that token to twine alone,
which uploads each wheel with its attestation and `--skip-existing`. A
rehearsal runs it with `--dry-run`, which installs and checks and stops before
anything is signed or minted. Dependabot's `pip` entry recompiles the lock
under the repository's cooldowns, with the Python its header names, and CI's
supply-chain job installs it as the script does, with the runner's `python3`,
on every push, so a lock that does not install there fails before a release
does. `release_packages verify-published` then holds
each wheel to the provenance PyPI serves for it: a bundle from this
repository's trusted publisher (`release.yml`, environment `release`) whose
attestation states PyPI's publish predicate for the wheel's file name at the
SHA-256 of the bytes downloaded, so a release uploaded without attestations,
through another publisher or of other bytes fails there.

The winget pull request is opened by komac, pinned and hash-checked, with
`WINGET_TOKEN`: komac pushes a branch to the `jmrplens/winget-pkgs` fork,
which the job first syncs with upstream, and opens the pull request from it.
`WINGET_TOKEN` is a classic personal access token of the maintainer's with
the `public_repo` and `workflow` scopes, set on 2026-11-04, after 3.4.0, so
the release after 3.4.0 is the first to submit with it; until it does, that
the old token was the cause is probable, not proven. The token it replaced,
set on 2026-08-27, was fine-grained, and GitHub documents that a
fine-grained token cannot contribute to a public repository its owner is not
a member of: on 3.2.0, 3.3.0 and 3.4.0 komac created its branch on the fork
and the pull request was refused with `Resource not accessible by personal
access token` (issue 1665). `public_repo` is the scope komac asks for, and
`workflow` is the fork sync's, since merging upstream writes winget-pkgs'
`.github/workflows` files into the fork, which GitHub refuses to a token
without that scope (HTTP 422 on 2.7.4). The job's first step checks both,
in a rehearsal too: it reads the scopes GitHub lists for the token in the
`X-OAuth-Scopes` header of `GET /user` and fails with an `::error` naming
the one missing, or saying the token is fine-grained, or classic with no
scope, when that header is absent or empty, before anything is installed
or written. The submission runs under `continue-on-error`, so that the
job's last step still runs and turns a failed submission red with an
`::error` naming the version and komac's causes; the flag alone is what hid
those three failures behind a green job. No other job of the release waits
on the `winget` job, so a red one stops no other channel.

Anyone can submit a version to `microsoft/winget-pkgs`, and a community bot
has submitted every 3.x version of this package, from an hour and a half to
under two days after its release (3.4.0 as `microsoft/winget-pkgs#468042`).
Before it writes anything, the job searches that repository's pull requests
with its own token and submits nothing when one for the version is open or
merged, matching the identifier and the version as whole words of the title,
so that 3.4.0 is found neither in 3.4.01 nor in 13.4.0; a notice names the
pull request it stepped aside for. One closed without a merge, or one whose
title starts with `Remove`, does not count. When the search answers, komac
runs with `--skip-pr-check`, because its own check ends a run in CI without
a word on a pull request of any state, a closed one included. When the
search fails, it warns and the job submits anyway, keeping komac's check as
the guard against a duplicate, and a run that ends without the line komac
prints for the pull request it created is a warning. A rehearsal runs the
search for the version it reads and says what a release would do.

The container image is pushed by the `docker` job, which builds each platform
on its own, runs it (`scripts/smoke-test-image.sh`) and, before the
multi-platform push, scans both smoke images' packages with Trivy and holds
their Alpine packages to its database with
[`cmd/audit_image_vulns`](cmd-utilities.md#audit_image_vulns) (issue 1129): a
fixable `HIGH` or `CRITICAL` advisory that `declarations.go` does not accept
stops the job, so nothing is pushed, signed or attested. Trivy is fetched by
hand, its tarball pinned by SHA-256 and its checksum file verified with cosign,
never through `aquasecurity/trivy-action` or `aquasecurity/setup-trivy`, which
`make check-supply-chain` refuses there. A rehearsal runs every one of those
steps, since they read the daemon's images and push nothing, and
`image-vulns.yml` asks the same question of the image `latest` names every
Monday. `make check-image-vulns` builds, scans and judges locally.

The seven release binaries, which every channel above except the container
image carries, are rebuilt after each release by the `reproduce` job, on
`ubuntu-24.04-arm` beside the publishers,
and compared with the published ones byte for byte by
[`cmd/reproduce_release`](cmd-utilities.md#reproduce_release)
(`make check-reproducible`), which is why `.goreleaser.yml` stamps the full
commit rather than an abbreviation whose length depends on the clone. The
packages are not rebuilt: they carry those binaries, which the steps above
hold to `checksums.txt`. The image is not covered, since its build is not
byte-reproducible (BuildKit's provenance attestation carries timestamps, and
`apk add` installs the packages of the day) and its binary is a separate musl
build. [Release Process](release-process.md) has the job's place in the
workflow.

### Which release moves "latest"

Only a plain `vX.Y.Z` tag is released, and only the newest of them moves a
pointer to the newest release (issue 1323). The release workflow's preflight
asks the order check of
[`cmd/release_checks`](cmd-utilities.md#release_checks), which reads the tags
the repository holds (`git ls-remote --tags`), compares them number by number
and answers three outputs before anything publishes:

- **`stable`**: a prerelease or a build suffix (`v3.3.0-rc.1`,
  `v3.3.0+build.5`) is refused there, so preflight fails and no job runs. A
  prerelease tag used to push the image as `:latest` and publish the GitHub
  release, and only then did the npm job refuse it, which left the release
  half published.
- **`newest`**: false for a backport, a stable tag lower than one already
  released. A backport publishes under its own version on every channel and
  leaves every pointer where it is: the image's `:latest` on `ghcr.io` and
  Docker Hub is pushed only for the newest release, and only the newest
  release updates the Docker Hub repository description, which would
  otherwise show the backport's text and tool counts; the GitHub release is
  published with `--latest=false` (the installers download
  `/releases/latest`), and the Homebrew tap, the MCP Registry publish and the
  manifest commit to `main` (which the site's `%%VERSION%%` reads through
  `server.json`) are skipped. `release_packages homebrew` also refuses on its
  own to write a version older than the one the tap holds.
- **`npm_dist_tag`**: `latest` for the newest release and `release-X.Y` for a
  backport, which `scripts/publish-npm.sh --tag` publishes every package
  under, so `npm install` keeps resolving the newest release.

PyPI and NuGet need nothing of this: both resolve the highest version, not the
one published last. A rehearsal computes the three outputs from the version
`VERSION` carries, the same way, so a rehearsal of an older line skips the
same jobs a release of it would. The tests of `cmd/release_checks`,
`scripts/publish_npm_sh_test.go` and `cmd/release_packages` hold the check,
the npm publish and the tap update to it, and
`TestLoadWorkflows_ReleaseWorkflow_OnlyTheNewestReleaseMovesAPointer` in
`cmd/audit_supply_chain` holds `release.yml` to reading the answer at every
step and job listed above.

Two details that the per-channel pages on the site do not carry:

- **The PyPI distribution name is a constant.** The unprefixed
  `gitlab-mcp-server` name on PyPI is held by an unrelated account under a
  PEP 541 reclamation request. If it is reclaimed, the rename is `pypiDist`
  in `cmd/release_packages/pypi.go`, the PyPI identifier in `server.json`,
  and the documentation.
- **The Agent Plugins manifests are checked by `make check-openplugin`**
  ([`cmd/audit_plugin_manifests`](cmd-utilities.md#audit_plugin_manifests)),
  which validates the root `plugin.json` and `mcp.json` against the Agent
  Plugins 1.0.0 schemas it carries and the legacy Open Plugins manifest
  `.plugin/plugin.json` against `.plugin/plugin.schema.json`, and holds them
  to what no schema says. CI runs it in the generated-artifacts job, beside
  `make check-server-json`; `make check-server-json-packages`
  ([`cmd/release_packages`](cmd-utilities.md#release_packages)) runs only on a
  push to `main`, since it downloads every declared artifact.

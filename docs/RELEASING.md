# Releasing Memuvi

{CURRENT 2026-12-06 — presentation name and published preview}

Memuvi is the owner-approved public product name for the project previously called Engram. This is a documentation and visual-brand transition only. Keep the published `@engram-memory/cli` package and six `@engram-memory/native-*` payloads, `engram`/`engramd` executable names, module/proto identifiers, environment variables, configuration keys, data paths, repository URL, and existing release tag intact. Do not advertise an unregistered `memuvi` package or command. A technical/package rename requires a separately approved migration plan.

The owner published [v0.1.0](https://github.com/badalraj9/Engram/releases/tag/v0.1.0) with six platform ZIPs and `checksums.txt`, and the seven npm packages at 0.1.0 under the preview tag `next`. Release identity is commit `7323e594b249`. Current installation:

```sh
npm install -g @engram-memory/cli@next
engram version --json
engram setup
```

The owner observed a working npm registry install and stamped version on Windows, then automatic setup opening from normal PowerShell. The earlier no-window observation occurred in the agent's built-in terminal, whose desktop context was absent; it is not evidence of a normal PowerShell incompatibility. Colab installed the published Linux x64 payload, reported the correct version, and produced a read-only setup preview without building source. Linux/macOS remain experimental. The Colab check does not prove MCP remember/recall, and the complete Windows archive-to-host check on a separate machine without Go remains unverified. The owner reported merged CI green; no CI rerun is performed by this documentation change.

During npm publication, the registry displayed temporary `0.0.0-stage` placeholders and initially returned 404 for CLI installation. The user account's Staged Packages page was empty; later all seven package pages showed 0.1.0 and installation succeeded. Do not infer an uncompleted approval step from that placeholder alone. Inspect the actual registry version/dist-tags and any pending staged entry before retrying or approving an upload. Preserve npm authentication prompts for the owner and keep tokens/2FA codes out of repository files and chat.

For subsequent releases, choose a new version and validate its exact tag/commit. Do not recreate/move `v0.1.0`, republish its immutable package versions, or promote `next` to `latest` as part of rebranding. Existing published archives and npm tarballs are unchanged by edits to the current README.

The new README references `docs/assets/memuvi-logo.png`. If a later release should show the logo inside extracted archives or npm package READMEs, separately plan how those distributions include or resolve the asset; this change does not alter package/archive file lists.

[SUPERSEDED 2026-12-06: pre-publication availability, unknown scope ownership, and future-tense v0.1.0 instructions in the historical guide below are replaced by the evidence above. The still-unverified clean-machine gate is explicitly retained as a limitation; publication does not prove it passed. Historical text and commands are preserved, not instructions to repeat this release.]

<details>
<summary>Historical Engram release guide and preparation evidence</summary>

# Releasing Engram

One tag produces ONE archive per platform containing BOTH binaries.

## Preconditions

- `gofmt -l .` empty, `go build ./...`, `go vet ./...`, `go test ./...` green.
- Working tree clean; the tag points at the commit that was tested.
- GoReleaser v2 installed locally (`go install github.com/goreleaser/goreleaser/v2@latest`).
- `GITHUB_TOKEN` exported only when publishing; snapshot runs need no token.

## Snapshot (no publish)

```sh
goreleaser check
goreleaser release --snapshot --clean
```

Expected in `dist/`:

- `engram_<version>_<os>_<arch>.zip` for windows/linux/darwin on amd64+arm64.
- Each archive contains `engram`, `engramd`, `LICENSE`, `README.md`.
- `checksums.txt`.

Verify one archive by extracting it and running:

```sh
engram --version      # stamped tag, never "dev"
engramd --version
go version -m engram  # CGO_ENABLED=0
```

## Cut the pre-release (v0.1.0 and later)

Only after the clean-machine gate passes (see below):

```sh
git tag v0.1.0
goreleaser release --clean
```

The release is drafted (`release.draft: true` in `.goreleaser.yaml`); publish it
only after the notes are checked.

## Clean-machine gate

A machine with no Go installed:

1. Download the Windows archive, extract both binaries.
2. `engram setup` (one prompt: data dir; scope question; prints the MCP snippet).
3. Paste the snippet into the host (Claude Code / OpenCode).
4. `remember` in one session.
5. Start a second session and `recall` the fact.

All five must pass before v0.1.0 is published.

## Release notes must state

- The GC-aging change (junk ages out via ticks by design).
- Windows is supported; linux/darwin archives are EXPERIMENTAL
  (cross-built and CI-compiled, not clean-machine tested).
- Upgrade step: restart a holder left running from an older build before
  using the new CLI.

{AMENDMENT 2026-12-02 - shared setup and npm route}
[SUPERSEDED 2026-12-02: clean-machine steps 2-3 above are expanded by the implemented flow here; their remember/new-session/recall proof remains mandatory.]

Setup asks for scope and one data-directory choice, writes configuration safely, then prints host entries. For a supported host config it shows the proposed registration, asks once and saves a backup before editing. Unsupported JSONC or an unknown OpenCode schema is not rewritten. Reopen the host and verify its connection; 'configured' output alone does not prove a successful host connection.

Also verify a correction in a subsequent conversation, an idempotent setup rerun, and one host disconnecting while another remains connected. When the last memory connection ends, check shutdown and retained memory across restart. Measure startup, connected-idle RAM/CPU and representative disk growth; no resource budget is claimed from unit tests alone.

npm and binary archives are the initial owner-selected distribution routes. Pip packaging is deferred. npm must call the same Go setup implementation; its automatic terminal launch and unattended/install-scripts-disabled behavior require a separate adapter plan and package-install tests. No npm package has been published or verified by this source implementation.

For storage-conscious development, reuse one local Go cache and short temp directory, run packages with `-p=1`, and clean only verified session-created scratch. The Linux race leg and the clean-machine gate remain required; a local Windows pass does not stand in for either.

{AMENDMENT 2026-12-02 - npm packaging and local release verification}
[SUPERSEDED 2026-12-02: the npm implementation/untested-package statements above are replaced by this block. Registry publishing, scope ownership, real-host verification and the clean-machine gate remain open.]

The draft package is `@engram-memory/cli` with six optional native payload packages under the same scope. The command remains `engram`. Registry checks found unrelated packages already occupying `engram`, `engram-memory`, `engram-cli` and `engram-mcp`; a 404 for the draft scoped package does not establish scope ownership. Do not publish until the owner controls the scope and explicitly authorizes publication.

Node 20 or later runs the small launcher; Go is only needed on the release builder. Installed packages include prebuilt Go executables, LICENSE and NOTICE, with no third-party JavaScript libraries or custom binary downloads. npm performs platform selection, extraction and integrity checks. Keep optional dependencies enabled. Generated wrapper/payload versions come from GoReleaser metadata and must match the inspected binaries. Source manifests are private placeholders, not release artifacts.

Prepare a local Windows test package after a native snapshot (use a new staging directory; preparation never cleans existing output):

```powershell
node packaging/npm/prepare.cjs dist .test-tmp/npm-stage --native-only
npm.cmd pack ./.test-tmp/npm-stage/native-win32-x64 --ignore-scripts --pack-destination .test-tmp
npm.cmd pack ./.test-tmp/npm-stage/cli --ignore-scripts --pack-destination .test-tmp
# Replace <version> with metadata.json's version. Both local tarballs are required.
npm.cmd install --prefix .test-tmp/npm-install --offline --ignore-scripts --no-audit --no-fund ./.test-tmp/engram-memory-native-win32-x64-<version>.tgz ./.test-tmp/engram-memory-cli-<version>.tgz
```

For installed-package integration tests, set `ENGRAM_NPM_DIST` to the absolute GoReleaser dist path and `ENGRAM_NPM_INSTALLED` to the absolute install prefix, then run `node --test --test-concurrency=1 packaging/npm/npm.test.cjs`. Without these variables, installed-payload tests are skipped; that result is not a package-install pass. Use a short contained TEMP/TMP path for Windows sockets and one local npm cache.

An interactive Windows install attempts a separate ordinary PowerShell setup terminal, preserving the caller directory. CI/`ENGRAM_SKIP_SETUP=1` skips this. Disabled scripts, missing desktop context or launch failure require explicit `engram setup`; a launch failure does not invalidate installation. Linux/macOS are experimental and print explicit-setup instructions. Host registrations pin the native executable so subsequent configured MCP sessions run Go directly. Verify the visible launch manually; mock launch tests alone do not establish it.

For a future publishable staging, first build the full configured six-platform release matrix and use `node packaging/npm/prepare.cjs dist <new-staging-dir> --publishable`. This validates all six native targets before creating output; native-only staging cannot be publishable. Inspect/pack every generated package, publish the six native payloads before the root wrapper at the exact same version, then verify an actual registry install. These instructions do not authorize publishing.

The Windows native snapshot was generated with verified official GoReleaser v2.20.3 tooling in contained scratch, with serial builds and a temporary native-only config; the checked-in release matrix remains intact. Snapshot version `0.0.1-dev` is a local verification identity, not the final v0.1.0 release. A clean tagged release is still required. The source archive file list now includes NOTICE alongside LICENSE and README.md.

{REMAINING RELEASE GATES 2026-12-02 - current-tree Linux race CI and six-platform builds; visible Windows install/setup launch; real Claude Code/OpenCode remember/new-conversation recall/correction and multi-host disconnect; startup/idle RAM/CPU/disk measurements under those hosts; a Windows machine without Go/Node running the archive flow; npm scope ownership and registry installation. Commit, push, tagging and publication require explicit owner instruction.}
## Owner handoff 2026-12-03

[SUPERSEDED 2026-12-03: the older pending-window/resource/OpenCode-first-use statements above are replaced by the evidence here. The original clean-machine requirement and authorization boundary remain in force. The original GoReleaser installation/output-cleaning examples are replaced by the storage-conscious builder instructions below; old text is retained.]

### What is ready, and what is still pending

Local evidence: full Go fmt/build/vet and 20 test packages passed on 2026-12-02; 10 npm integration tests passed the same day. On 2026-12-03, retained npm tarballs installed offline with scripts enabled. Without SESSIONNAME, the hook correctly gave the explicit-setup fallback. With an explicit desktop test context, it opened a real setup window; the owner observed it and cancelled using q. The owner also reported fresh-conversation recall in OpenCode. None of these observations is a public-registry install claim.

A separate one-fact native holder probe measured 55.29-55.58 MiB working set, 72.79-73.06 MiB private bytes, and 187.5ms CPU over 30.09s idle (0.6232% of one logical CPU). One process launch reached MCP initialization in 148.2ms. Clean EOF produced exit 0 in 30.04s and removed both sockets. These are small-store samples, not a footprint guarantee, large-scale benchmark or cold-start percentile. An OpenCode background service can retain its MCP connection after the UI closes; graceful shutdown starts after the last memory connection actually ends.

Pending: current-tree Linux race/six-target CI; a Windows archive first-use check on a machine without Go; final npm scope ownership; clean tagged release artifacts; and an actual npm-registry install. The prior archive clean-machine gate has not been waived. Do not publish the retained dirty `0.0.1-dev` test packages as v0.1.0. The release preview is Windows-focused; Linux/macOS remain experimental. Pip and the panel remain deferred.

### 1. Review and commit locally

Preparation changes documentation and ignore rules only; it does not rebuild Go or create a Go cache. The last recorded full Go pass remains dated above. If Go source changes again, rerun the four required checks before committing, using one short D: cache/temp tree and serial packages. Do not interpret documentation checks or skipped Node integration tests as a new full-suite pass.

From `D:\Engram`, inspect:

```powershell
git branch --show-current
git status --short
git diff --check
git diff --cached --name-status
```

Expected branch: `v1-op-channel`. At handoff, the approved removal of `opencode.jsonc` from tracking is staged; the working file and timestamped backup are preserved. Other source/docs changes are not yet staged. The repaired ignore file preserves all 27 existing rules and adds `.test-tmp/` and `*.engram-backup-*`. It also restores the previously malformed `opencode.jsonc` rule. `.engram/`, binaries and `dist/` remain ignored. Keep the backup locally so you can restore your previous host entry.

Follow the repository's three-commit split. These commands are for the owner to execute; no commit is created by preparing this guide. Review each staged diff before its commit. Stop on any failed command or unexpected file.

Infra, including the already-staged local-config removal:

```powershell
git add -- .gitignore .goreleaser.yaml
git diff --cached --stat
git commit -m "P3 release: ignore local state and include NOTICE"
```

Implementation and tests:

```powershell
git add -- cmd/engram/main.go internal/cli internal/config internal/daemon/operator.go internal/daemon/operator_test.go internal/operator/wire.go internal/truth/keys.go internal/truth/harden_test.go internal/version packaging/npm
git diff --cached --stat
git commit -m "P3 CLI: setup, recall explanations, npm adapter"
```

Docs and session rules:

```powershell
git add -- AGENTS.md README.md docs/BUILD-PLAN.md docs/OP-CHANNEL-SPEC.md docs/RELEASING.md
git diff --cached --stat
git commit -m "docs: sync Windows preview verification and release guide"
git status --short
git log -3 --oneline
```

Do not use `git add .` for this handoff. The intended commit set contains no real memory, host backup, generated binary, test install, npm cache, credentials, or local host configuration. A clean status is required before tagging; inspect any remaining paths rather than deleting them blindly.

### 2. Push the branch and inspect CI

After reviewing/creating the commits:

```powershell
git push -u origin v1-op-channel
```

This pushes the source branch to `badalraj9/Engram`; it does not publish an npm package or a GitHub release. Open the repository's Actions page and wait for `test (race, linux)` and all six `build <os>/<arch>` jobs from this exact commit. Resolve a failed check before tagging. Windows local tests cannot supply the Linux race result. The existing CI workflow tests/builds; it has no release or npm publication job. Merging to main is a separate owner action.

### 3. Confirm npm scope and finish the archive gate

The proposed scope is `@engram-memory`; publication requires control of that scope. A package 404 did not establish ownership. Sign in to npm in your own terminal and check the account/org permissions. If the scope is unavailable, stop and settle the replacement product scope before preparing packages; update the single source manifest so the native package names stay consistent. Do not publish under somebody else's namespace or share credentials in chat.

Complete the documented archive -> setup -> host -> remember -> new-conversation recall flow on a Windows machine without Go installed, plus record a correction and reconnect outcome. The owner's existing checkout/OpenCode check is useful dogfood evidence; it does not by itself establish that separate clean-machine condition.

### 4. Build the tagged release later

Run this stage only after the clean-machine gate, green current-commit CI and the owner's release decision. Choose a release builder with sufficient disk for the six-target build. Use an official prebuilt GoReleaser v2 binary with its published checksum verified; v2.20.3 was used for the local check. This avoids compiling GoReleaser's dependency tree. Do not run `go install ...@latest` on the storage-constrained laptop just to obtain release tooling.

The existing source configuration emits Windows/Linux/macOS amd64+arm64 archives, each with both binaries, LICENSE, NOTICE and README.md. Supply a publishing credential only in the release builder's own environment. Never put it in files staged for commit.

After ensuring the tree is clean, create/push the chosen tag (v0.1.0 shown as the planned example). Wait for that tag's CI too:

```powershell
git tag v0.1.0
git push origin v0.1.0
```

Preserve `dist/local-windows-0.0.1-dev`. Use a new output subdirectory rather than the older default `--clean` example, which could remove retained local review artifacts:

```powershell
if (Test-Path -LiteralPath dist/release-v0.1.0) { throw 'Choose a fresh output directory; inspect existing artifacts first.' }
New-Item -ItemType Directory -Force -Path dist | Out-Null
$releaseConfigText = [IO.File]::ReadAllText((Join-Path (Get-Location) '.goreleaser.yaml')) + "`ndist: dist/release-v0.1.0`n"
[IO.File]::WriteAllText((Join-Path (Get-Location) 'dist/release-v0.1.0.yaml'), $releaseConfigText, [Text.UTF8Encoding]::new($false))
goreleaser check --config dist/release-v0.1.0.yaml
goreleaser release --config dist/release-v0.1.0.yaml --parallelism 1
```

The release command contacts GitHub and creates the configured draft; it is an owner publication-stage action, not part of pushing the branch. Verify checksums, archive contents and both executable versions. The stamp must be v0.1.0's release version with the clean tag commit, never `dev` or `+dirty`. Mark the reviewed GitHub release as a pre-release/Windows preview when publishing its draft, and retain the experimental Linux/macOS label.

### 5. Stage and publish npm packages later

The commands below propose `next` as the preview channel. Confirm the actual release channel before publication; this guide does not lock or publish that choice.

Use the complete release output from that exact tag; preparation rejects missing native targets and mismatched stamps. Source `packaging/npm/package.json` remains a private dev placeholder. Do not publish it directly.

```powershell
node packaging/npm/prepare.cjs dist/release-v0.1.0 dist/npm-v0.1.0 --publishable
```

Preparation needs a new output directory. It generates six native package directories and a root `cli` directory at the metadata version, containing legal files and the native Go payloads. Inspect each package using `npm.cmd publish <generated-directory> --access public --tag next --dry-run` before any upload. Authenticate through npm's normal terminal flow on the release builder.

After the owner authorizes npm publication, publish native payloads first, then the wrapper:

```powershell
npm.cmd publish ./dist/npm-v0.1.0/native-win32-x64 --access public --tag next
npm.cmd publish ./dist/npm-v0.1.0/native-win32-arm64 --access public --tag next
npm.cmd publish ./dist/npm-v0.1.0/native-linux-x64 --access public --tag next
npm.cmd publish ./dist/npm-v0.1.0/native-linux-arm64 --access public --tag next
npm.cmd publish ./dist/npm-v0.1.0/native-darwin-x64 --access public --tag next
npm.cmd publish ./dist/npm-v0.1.0/native-darwin-arm64 --access public --tag next
npm.cmd publish ./dist/npm-v0.1.0/cli --access public --tag next
```

Use the preview tag explicitly for the first registry test:

```powershell
npm.cmd install -g @engram-memory/cli@next
engram version --json
```

Confirm the installed version, automatic window (or truthful fallback), setup cancellation/rerun and real host recall. The default `npm install -g @engram-memory/cli` will only work once a `latest` release exists; publishing with `--tag next` does not create that promise. Update public instructions with the actual scope/version/tag when it exists. This guide does not authorize publishing or promoting `next` to `latest`.

</details>

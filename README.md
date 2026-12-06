<p align="center">
  <img src="docs/assets/memuvi-logo.png" alt="Memuvi" width="900">
</p>

<h1 align="center">Memuvi</h1>

<p align="center"><strong>Memory that stays. Answers you can trace.</strong></p>

<p align="center">
  Local memory for AI assistants, with provenance, correction history, and the ability to abstain.
</p>

<p align="center">
  <a href="https://github.com/badalraj9/Engram/releases/tag/v0.1.0">Download v0.1.0</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#how-it-works">Architecture</a> ·
  <a href="docs/CONTRIBUTING.md">Contribute</a>
</p>

---

Your assistant should remember a project decision after the conversation ends. It should also be able to tell you where that memory came from, handle a correction, and return `ABSTAIN` when nothing clears the recall threshold.

**Memuvi stores structured facts locally and makes them available through MCP.** Its memory engine uses no LLM calls and requires no vector database. The connected assistant supplies the structured facts; Memuvi stores, ranks, and retrieves them.

> **Naming transition:** Memuvi is the new product name for this repository, previously called Engram. The released v0.1.0 package is still **`@engram-memory/cli`**, the command is still **`engram`**, and existing configuration and data paths still use Engram names. Use the commands below; no data migration is required for this documentation change. This project is independent of other products named Engram.

## Quick start

### Install with npm

Requires **Node.js 20 or newer**, with optional dependencies enabled. The preview is published under the `next` tag:

```sh
npm install -g @engram-memory/cli@next
```

On an interactive Windows desktop, installation attempts to open a setup terminal. If no window opens, or you skipped setup, run this from the project you want to connect:

```sh
engram setup
```

Setup lets you choose project or shared memory, select a data directory, and review assistant configuration changes before applying them. Existing host configuration is backed up before an edit. Skip assistants you do not use.

Check the installed build:

```sh
engram version --json
```

### Prefer a standalone binary?

Download your platform's ZIP from the [v0.1.0 release](https://github.com/badalraj9/Engram/releases/tag/v0.1.0), check it against `checksums.txt`, and extract it into a stable directory. Archives contain both `engram` and `engramd`, plus LICENSE, NOTICE, and README. **No Go or Node installation is required for the archive route.**

From your project directory, invoke the extracted CLI by its actual path. For example, in PowerShell:

```powershell
& 'D:\Tools\engram\engram.exe' setup
```

The example path is yours to replace. Keep the executable in place: assistant registrations pin its absolute path.

## Try memory across conversations

After setup, reconnect your assistant and enable its MCP connection. These are example prompts to the assistant, not shell commands:

| First conversation | A fresh conversation in the same project |
|---|---|
| “Remember that the launch-test project's colour is amber.” | “What colour did we choose for the launch-test project?” |

Then try a correction and ask again in another conversation. The assistant must actually call the memory tools; a conversational acknowledgment alone does not prove a fact was saved. Setup registers the connection, but does not insert a sample fact or verify the host on your behalf.

## What makes it useful

| Capability | What it gives you |
|---|---|
| **Persistent local memory** | Structured facts survive conversation and process restarts. |
| **Traceable answers** | Records carry source, session, and time information; inspect history and recall explanations. |
| **Explicit uncertainty** | Recall returns `ABSTAIN` when no candidate clears its calibrated threshold. |
| **Corrections with history** | Revisions append events rather than overwriting records; historical queries retain the earlier account. |
| **Conflict handling** | Unresolved contradictions have an explicit BOTH state and a resolution operation. |
| **Permissions before ranking** | ACL filtering happens before candidates are ranked or combined. |
| **Maintenance you control** | Consolidation, pruning, and recalibration run when the host calls `consolidate(tick)`. |

Recall currently uses **lexical matching and ranking**. This release does not promise semantic understanding of arbitrary paraphrases.

## How it works

```mermaid
flowchart LR
    A[AI assistant] -->|MCP over stdio| B[Local holder]
    B --> C[Write gate]
    C --> D[(Append-only truth log)]
    B --> E[ACL filter and recall ranking]
    D --> F[Rebuildable index]
    F --> E
    E -->|Records or ABSTAIN| B
```

The Go service uses **BadgerDB** for durable storage and **gRPC over local sockets** internally. MCP is the assistant-facing interface. The npm package launches a prebuilt native executable; you do not compile Go to use it.

The core exposes seven operations:

| Operation | Purpose |
|---|---|
| `emit` | Submit a structured fact; exposed as `remember` through MCP. |
| `recall` | Retrieve ranked facts or abstain. |
| `correct` | Supply replacement content for a prior claim. |
| `attest` | Confirm or disconfirm an identified record. |
| `resolve` | Resolve a contradiction. |
| `as_of` | Query valid-time or transaction-time history. |
| `consolidate` | Run an explicit maintenance tick. |

### Starts with your assistant. Stops after disconnect.

`engram mcp` starts or joins the holder. After the last memory connection ends, the holder waits **30 seconds** and stops. Saved memory stays on disk.

Some assistants retain a background service after their UI closes, so closing a window may leave a connection active. Maintenance is separate from lifecycle: the host must call `consolidate` with a tick greater than the last accepted tick. There is no hidden maintenance scheduler.

### Inspect what is happening

With a holder running for the selected memory:

```sh
engram status
engram doctor
engram recall launch-test --caller-tier user --why
```

`--why` explains the recall funnel and shows up to 20 rejection details in text, followed by an omitted count. Add `--json` for all rejection details. `engram setup --json` previews setup and proposed host entries without writing configuration.

## Release status and evidence

**v0.1.0 is a Windows-focused preview. Linux and macOS remain experimental.** The following evidence was reported or observed during release verification; it is not a claim that every platform and host combination has been tested.

| Check | Evidence |
|---|---|
| Published distribution, 2026-12-06 | GitHub release with six platform ZIPs and checksums; CLI and six native npm packages at 0.1.0. |
| Windows registry install, 2026-12-06 | Owner installed `@engram-memory/cli@next`, ran the stamped CLI, and observed automatic setup in normal PowerShell. |
| Linux registry install, 2026-12-06 | Colab installed the native Linux x64 package and ran `version --json` and `setup --json` without a source build. This was not an MCP memory test. |
| Real assistant memory | Owner verified a stored fact in a fresh OpenCode conversation during pre-release testing. |
| CI | Owner reported race, timing, and six-target build checks green after merge. Historical gate changes are recorded in the build plan. |
| Still unverified | macOS runtime behavior and the complete Windows archive-to-MCP flow on a separate machine without Go installed. |

### A measured footprint, with its limits

An isolated Windows holder containing **one fact** was measured on 2026-12-03:

| Measurement | Observed value |
|---|---|
| Connected-idle working set | 55.29–55.58 MiB |
| Idle CPU over 30.09 seconds | 0.62% of one logical CPU |
| One launch to MCP initialization | 148.2 ms |
| Clean final disconnect to exit | 30.04 seconds |

These are small-store observations, not a memory budget at scale or a cold-start percentile. Logical store file lengths were about 161 MiB while open and about 1 MiB after clean close; file length is not allocated disk usage. Detailed evidence and earlier measurements remain in [BUILD-PLAN.md](docs/BUILD-PLAN.md).

## Build and contribute

Building from source requires the Go version declared in [go.mod](go.mod). Source builds download dependencies and use Go caches.

```sh
go build ./...
go vet ./...
go test ./...
```

Read the [contributor guide](docs/CONTRIBUTING.md) before changing code. Useful starting points:

| Document | What it covers |
|---|---|
| [Requirements](docs/SRS-engram-v2.md) | Product scope, invariants, and measurement requirements. |
| [Design](docs/DESIGN.md) | Records, truth history, write decisions, ranking, and maintenance. |
| [Technology](docs/TECH-STACK.md) | Components and dependency choices. |
| [Build plan](docs/BUILD-PLAN.md) | Phase decisions, amendments, and verification evidence. |
| [Build ranks](docs/BUILD-RANKS.md) | File importance by correctness impact. |
| [Release guide](docs/RELEASING.md) | Packaging, publication, and the naming transition. |
| [Future ideas](docs/IDEAS.md) | Exploration and deferred proposals; not shipped capabilities. |

Historical technical documents retain their Engram titles and filenames during this presentation-only transition.

Found a problem? [Open an issue](https://github.com/badalraj9/Engram/issues) with your operating system, architecture, assistant version, and `engram version --json` output. Remove private memory and credentials from logs.

## License

[Apache-2.0](LICENSE). Third-party attributions are in [NOTICE](NOTICE).

---

<details>
<summary>Historical README — retained for decisions and earlier verification evidence</summary>

[SUPERSEDED 2026-12-06: the Memuvi presentation and current release instructions above replace the front-page branding, availability, and pending-release statements below. Original README text is retained verbatim for cross-reference; historical commands and status are not current installation guidance. No runtime, package, path, or storage rename is part of this change.]

# Engram

**Memory that knows what it knows.**

Engram is a memory system for AI agents that behaves like a good
witness: it remembers what happened, says when something changed its
mind, admits when it doesn't know, and forgets what's no longer worth
keeping. No model calls, no vector database — one small Go service
over a local socket, and every answer traceable to its source.

## What it does, in plain words

- **Remembers truthfully.** Facts go in as structured records. When
  the world changes, the old version is closed and a new one appended
  — history is never overwritten, so "what was true in June?" always
  has an answer.
- **Says "I don't know."** A query returns ranked, currently-true
  facts — or an explicit `ABSTAIN` when nothing clears the bar.
  Guessing is not a feature.
- **Forgets on principle.** Unused, low-value facts decay and are
  pruned by economics, not by cleanup scripts. Untrusted claims wait
  in quarantine until a second, independent source backs them.
- **Settles arguments.** Contradictions with no clear winner sit in
  an explicit both-state until ruled on — never silently overwritten.

Seven operations: `emit`, `recall`, `correct`, `attest`, `resolve`,
`as_of`, `consolidate`. The details live in the docs, not here.

## Status

{CURRENT 2026-12-03 - Windows preview preparation}

Setup, MCP remember/recall, persistent memory, operator status, `recall --why`, and local npm packaging are implemented. The owner verified recall in a fresh OpenCode conversation. The local npm hook opened a setup terminal and `q` cancelled successfully. Public npm packages and a final tagged release have not been published; `@engram-memory/cli` remains a draft scope pending ownership confirmation.

| Verification | Evidence |
|---|---|
| Go checks, 2026-12-02 | Formatting/build/vet clean; 20 test packages passed. |
| Local npm integration, 2026-12-02 | 10 tests passed, including real MCP traffic and disconnect shutdown. |
| Windows setup window, 2026-12-03 | Owner observed the install hook's window and cancelled at the scope prompt. Desktop context was explicitly supplied to the test. |
| Small-store idle probe, 2026-12-03 | 55.29-55.58 MiB working set; 0.62% of one logical CPU over 30 seconds; clean disconnect-to-exit 30.04 seconds. |
| Pending | Current-tree CI/race/platform builds, the no-Go clean-machine gate, npm scope ownership and registry installation. |

The footprint numbers describe one isolated holder containing one fact; they do not establish a scale limit or a cold-start percentile. See [release preparation and owner push steps](docs/RELEASING.md#owner-handoff-2026-12-03).

[SUPERSEDED 2026-12-03: verification status below is historical; the table above distinguishes completed checks from pending release gates. Prior snapshots are retained for cross-reference.]

[SUPERSEDED 2026-12-02: the branch/package-count snapshot below predates the operator CLI. Current work is on `v1-op-channel`; the operator includes `status`, `recall`, `history`, `doctor`, `version`, `mcp`, and `setup`. Release archives, npm packaging, CI/race execution and the clean-machine gate are separate verification steps; the older snapshot does not establish those results.]

> v1 complete on branch `v1(full)`: truth log, write gate,
> rebuildable index, read path (ranker + abstain + resolve +
> quarantine), UDS/gRPC daemon with serialized tick, full gates
> (M1–M5, M6, M7, M8a, M8b), feedback lookup, `cmd/engramd` + Go
> client + MCP shim. Post-v1 polish landed: valid-now enforcement
> on the read path (every recalled fact satisfies
> `valid_from <= now < valid_to`, SCHEDULED excluded from recall),
> tick-GC (expired-window expiry plus disuse-based retirement
> inside the host tick), and the seventh MCP verb `consolidate`.
> Full tree `build + vet + fmt + test` green (13 packages under
> test; 2 transport/schema packages ship without test files).
> Next: dogfood (UC5) — the running system decides what v1.1 earns;
> queued candidates and their entry gates live in `docs/BUILD-PLAN.md`.

Honest numbers (i5-12450H): recall 0.16ms at 1K facts, 0.43ms at
10K, 31.6ms at 100K — the P6 feedback secondary replaced the per-
recall log scan that made the old numbers linear (10ms and 111.5ms
before; 3.5-23x faster, one machine, one run). 1M extrapolates to
~0.3s and is pending its replay measurement (Q3 in the build plan).
Writes hold p99 0.56-1.1ms flat from 1K to 1M facts, measured (M7).
Nothing here claims scale it hasn't measured.

## Docs (read in this order)

All design docs live in `docs/`:

- `docs/SRS-engram-v2.md` — what and why (requirements, wedge, gates)
- `docs/DESIGN.md` — how (records, write gate, ranker, seams)
- `docs/TECH-STACK.md` — with what (BadgerDB, gRPC/UDS, pure Go)
- `docs/BUILD-PLAN.md` — build phases P0–P6, with per-phase records
- `docs/BUILD-RANKS.md` — file importance tiers (SSS → E)
- `docs/CONTRIBUTING.md` — how to contribute (docs first, tests prove clauses)
- `docs/IDEAS.md` — parking lot: explicitly not decisions

## Install

{CURRENT 2026-12-03 - choose the available route}

For an available Windows archive, extract it into a stable directory and run `./engram.exe setup` from your project directory using the executable's actual path. No Go or Node installation is needed for the archive route. Setup asks for project/shared scope, one data directory, and consent before changing a supported host configuration. You may skip clients you do not use. Reopen the chosen host after registration. Keep the executable in place: the MCP entry pins its absolute path.

Until public artifacts exist, build from source with the commands below or use a locally supplied test archive. Cloning alone does not install a binary. The retained `0.0.1-dev` ZIP/tarballs are local verification artifacts; do not present them as the final v0.1.0 release.

Once a preview is published under an owner-controlled scope, install its announced version/tag (Node 20+, optional dependencies enabled). The proposed preview-channel example is `npm install -g @engram-memory/cli@next`; an unqualified install requires a published `latest` version. Windows attempts to open setup after installation when desktop context and install scripts are available. Run `engram setup` explicitly if scripts are disabled or no window opens. This is not a currently available registry-install claim.

[SUPERSEDED 2026-12-03: the older delivery/verification wording below is historical. Current availability and evidence are stated above; the clean-machine gate still applies before publication.]

Pre-release v0.1.0 is cut after the clean-machine gate passes. Until then,
build from source: `go build -o engram.exe ./cmd/engram` and
`go build -o engramd.exe ./cmd/engramd`. A release is ONE archive per
platform containing both binaries:

- `engram` — operator surface: `status`, `recall`, `history`, `doctor`,
  `version` (facts, exit codes, `--json` everywhere)
- `engramd` — the memory service and MCP entry point

Windows is the supported target. Linux and macOS archives are
**experimental**: cross-built and CI-compiled, not yet run through the
clean-machine gate.


{AMENDMENT 2026-12-02 - setup and distribution}
The initial distribution routes are npm and release archives containing both Go binaries. Pip packaging is deferred. The npm adapter is not implemented/published yet; no npm package name is advertised here. The shared `setup` command is implemented in the Go CLI.

{AMENDMENT 2026-12-02 - locally verified npm adapter}
[SUPERSEDED 2026-12-02: the npm implementation status in the paragraph above is replaced by this note; its unpublished status remains true.]

The npm adapter is implemented under the draft product scope `@engram-memory/cli`; the command is `engram`. It selects one matching native payload, forwards CLI/MCP traffic to Go, and attempts to open the same setup terminal after installation on an interactive Windows desktop. CI, `ENGRAM_SKIP_SETUP=1`, disabled install scripts, or an unavailable desktop require running `engram setup` explicitly. Linux/macOS remain experimental and use explicit setup. The visible Windows terminal launch still needs manual verification.

[SUPERSEDED 2026-12-03: the final sentence's pending-window check passed locally when the owner observed the real setup window and cancelled with `q`. This test explicitly supplied desktop context; registry installation and the clean-machine gate remain pending.]

Nothing is published yet, and ownership of the proposed npm scope is not established. After that scope is secured and a release is published, the intended install command is `npm install -g @engram-memory/cli`. Optional dependencies must remain enabled. npm users need Node 20 or later; release-archive users need neither Node nor Go. Package preparation and local offline install steps are in `docs/RELEASING.md`.

`engram recall pump --why` explains the returned rows using the operator channel. Text shows at most 20 rejection details and reports omissions; `--why --json` retains every reason. Plain recall output remains unchanged.

After building or extracting a binary into a stable folder, run on Windows:

```powershell
.\engram.exe setup
```

Choose project or shared memory, then accept or change the displayed data directory. Setup saves the config and prints Claude Code/OpenCode entries. It previews host changes and asks before writing; an existing host file is backed up first. Commented/ambiguous host configurations are left for manual merging. A current OpenCode V2 example is labelled when the installed version cannot be established.

Project memory defaults to `.engram/`, with `.engram/engram.toml` as its config and `.engram/` added to `.gitignore`. Shared Windows data defaults to `%LOCALAPPDATA%\engram`; its config is under `os.UserConfigDir()/engram/engram.toml`. macOS/Linux data locations follow BUILD-PLAN's platform table. Generated host entries pin absolute executable/config paths. CLI discovery checks an explicit `--config`, the nearest project config, then the per-user config. Existing `ENGRAM_*` overrides still win; conflicting storage overrides are reported before setup writes configuration.

`engram setup --json` inspects the stored/discovered setup and proposed host entries without prompting or writing. Rerunning setup preserves unchanged settings. A configured-but-missing memory directory is reported rather than silently recreated. Setup does not open a store or write a sample fact.

Reconnect the host, ask it to remember a project fact, then recall it in a fresh conversation. Use `engram mcp` as the new host entry point: it starts or joins the holder and exits after all attached memory connections end plus a 30-second grace. Closing a chat is not guaranteed to disconnect its host application. Maintenance remains explicitly invoked; call `consolidate` at session start with a tick greater than the last accepted tick.

Some hosts retain a background service after their window closes. In the owner's OpenCode test, that service kept Engram connected; terminating it made Engram disappear. The graceful EOF probe separately verified the 30-second exit. Memory remains on disk after exit. Project configuration/data, local host entries and setup backups belong on your machine; keep them out of release commits.

## Try it

```sh
go build ./...
go vet ./...
go test ./...
```

That's the whole suite — no services to start, no keys, no network.

One binary, four modes:
[SUPERSEDED 2026-12-02: the phrase above describes compatibility modes of `engramd` only. The distribution contains two binaries; the normal new MCP host entry point is `engram mcp`. `engramd --mcp` retains its legacy lifecycle.]

- `engramd` — serve the Unix-socket daemon only
- `engramd --mcp` — stdio MCP translator dialing a live daemon
  (tools: remember, recall, correct, attest, resolve, as_of,
  consolidate)
- `engramd --both` — daemon and MCP translator in one process
- `engramd --tick N` — one-shot maintenance tick through a live
  daemon (host-triggered cadence; the daemon never schedules itself)

Store and socket live in the working directory by default
(`./engram-data`, `./engram.sock`); pin them with `ENGRAM_DATA_DIR`
and `ENGRAM_UDS_PATH`. `client/go` is the thin Go stub; the MCP shim
serves any standard MCP host.
[SUPERSEDED 2026-12-02: without a saved CLI config, legacy defaults place memory at `./engram-data` and derive sockets as `<data dir>/engram.sock` and `<data dir>/engram-op.sock`. The `./engram.sock` location in the paragraph above is stale. CLI setup/discovery provides the stable locations described under Install; `engramd` keeps its explicit file/environment loader.]

## The rules it won't break

No model in the loop. No vector database. Records are never edited
in place. Nothing runs on a hidden schedule — maintenance happens
only when the host asks for it. Nothing is confirmed before it's
durable. These aren't aspirations; they're build-failing constraints,
and every phase's tests prove them.

## Roadmap

- [x] P0 contracts — compile gate
- [x] P1 truth — append-only log + replay (M8a) + quarantine set
- [x] P2 write — five-way gate, confidence, ACL
- [x] P3 find — rebuildable index
- [x] P4 read — ranker, abstention, resolve (M6)
- [x] P5 serve — UDS/gRPC daemon, serialized tick, calibration refresh, repair op
- [x] P6 harden — measurement gates (M1–M5/M7/M8b), feedback lookup, `cmd/` + client
- [x] Post-v1 polish — valid-now read enforcement, SCHEDULED labeling,
  tick-GC (expire + calibrated retirement), 7th MCP verb `consolidate`
- [ ] v1.1 — dogfood (UC5) decides: emit curve at 1M (Q3), wire
  widening via protoc (Q4), latency cascade (Q5), semantic lane
  (Q7) — each has an entry gate in `docs/BUILD-PLAN.md`; nothing
  starts until its gate opens

## License

Apache-2.0 — see `LICENSE`; attributions live in `NOTICE`.

</details>

# issues.md — live defect / rough-edge ledger

Running list. Add entries as they are uncovered; each gets a line on what
it breaks and the candidate fix. Nothing here is scheduled until the
owner moves it to BUILD-PLAN.

## 1. Engram not auto-started with the host session

**Symptom:** starting Claude Code / OpenCode auto-spawns the MCP entry
(`engramd --mcp` dialer), but it reports "server error" — the dialer
dials a socket and opens no store (`cmd/engramd/main.go:98`), so with no
daemon holding the socket the tools fail.

**Why:** the daemon (serve holder) must be started manually with pinned
env (`ENGRAM_DATA_DIR`, `ENGRAM_UDS_PATH`); nothing starts it, nothing
restarts it. This is parked P4 (holder permanence) + P6 (first-run UX).

**Candidate fixes:**
- point the host MCP config at `engramd --both` (daemon + MCP in one
  process, spawned by the host) — works for one session; a second
  concurrent session cannot bind the socket (one-writer rule), so
  multi-session needs the holder model;
- or a supervisor/holder that survives sessions and is idempotent to
  start (bare `engramd` "just works" — P6).

**Status:** open, owner-confirmed 2026-11-13.

## 2. Future-dated facts stayed hidden forever (F1 — FIXED 2026-11-13)

**Symptom:** tester finding. A SCHEDULED fact (valid-time in the future)
never surfaced after its window opened — write-side labels SCHEDULED
(`internal/intake/emit.go:200`), recall hard-skips the status
(`internal/query/recall.go:121`), and nothing ever flipped the status
back.

**Fix:** the validity sweep now also activates — EPISODIC SCHEDULED
with `valid_from <= wallNow < valid_to` flips ACTIVE in the tick
(`internal/maintenance/expire.go`), expiry outranking activation;
`Result.Activated` counts it; DESIGN §6 amended. Tests pin both
boundary sides. Deployed to the live holder pending rebuild.

**Status:** fixed in code, awaiting rebuild/deploy.

## 3. Corrected pair flagged as contradiction (F2 — NOT REPRODUCIBLE)

**Symptom:** tester claimed a correction later reached BOTH-state via
the tick's conflict detector.

**Verified by reading:** both correct paths tombstone the superseded
row (`internal/intake/correct_attest.go:93,104`) and the detector skips
TOMBSTONED (`internal/maintenance/consolidate.go`). Pinned by
`TestTick_CorrectedPairNotFlagged` (passes on old code, kept as
regression pin). If the tester hit BOTH, the likely real path is the
locate-floor miss (correction INSERTs as new content, old row stays
live by design) — needs the tester's exact transcript to confirm.

**Status:** closed as not-reproducible; transcript wanted.

## 4. Concurrent agents fight over the global tick counter (owner-confirmed scenario, 2026-11-13)

**Symptom:** two agents (owner's re-test runner + tester agent) share one
holder; `consolidate(tick)` is monotonic-global, so the second agent's
ticks get rejected (`tick must exceed last accepted tick`) while the
first keeps advancing. Same store, interleaved writes.

**Why:** one clock, one atomicity unit is correct for writes — but the
tick namespace has no per-caller scoping, so multi-agent dogfood on a
shared holder needs an operator convention (one ticker) or holder
isolation per agent.

**Status:** open — needs a decision when multi-agent use becomes real.

## 5. Promoted low-tier fact abstains on subject-only recall

**Symptom:** an `acl=low` claim was staged, then an independent
confirmation returned `confidence=0.8000 promoted=true`. Recall by the
exact subject alone still returned `ABSTAIN: nothing cleared the
threshold`; recall with subject + predicate retrieved the fact. The
same split held with changed casing.

**Reproduction via MCP (2026-11-15):** subject
`sim_promoted_mwgtui8u`, predicate `state`, record ID
`ba395298a64679c95ccf58dc97ef13f4`. Subject-only recall abstained both
before and after `consolidate(tick=1)`; subject + `state` retrieved
`promoted_fact_retrieved`. The tick returned
`consolidated=1 pruned=0`. A normal `acl=user` control fact retrieved
with subject-only, including uppercase subject. A subject with three
facts returned one fact subject-only and the requested fact when paired
with its predicate. A missing subject returned the bare abstain message
with no score or reason detail.

**Read:** the observed failure follows the promoted low-tier
subject-only query, not casing or a delayed tick refresh. Querying with
the predicate succeeds. Recheck recall candidate generation and
ranking for promoted records while preserving ACL pre-filtering.

**Status:** open — reproduce in code-level tests before choosing a fix.

**Diagnosis (2026-11-16, Phase A — code-level reproduction):** three tests in `internal/intake/issue5_recall_test.go`, all green.

- Promotion is not the problem. A staged low-tier record is not indexed at emit (`internal/index/invert.go:105` — `Add` rejects staged via `IsLiveCandidate`), but `Attest` → `Promote` re-adds it to the serving index (`internal/intake/correct_attest.go:296-307`, "promotion enters active visibility"). The confirmed fact is a real recall candidate; the test logs index visibility `false → true` across the promote.
- The abstain is FR6 arithmetic. The MCP query joins terms into the subject lane only (`internal/rpc/server.go:371`), so a subject-only recall is one query token. Score = `hits × R^β × w_trust × (1+log(1+corr))` (`internal/processing/ranker.go:62-76`), with `w_trust(low) = 0.25` (`internal/config/config.go:50`), threshold 0.5 (`internal/config/config.go:49`), and a record kept only when `score >= threshold` (`internal/processing/abstain.go:24`).
- One independent confirm ⇒ `corr = 1` ⇒ `1 × 0.25 × 1.693 = 0.4233 < 0.5` → ABSTAIN. Subject + predicate ⇒ two hits ⇒ `0.8465 >= 0.5` → served. A user-tier fact ⇒ `1.0 × 1.693 = 1.69` → served. Casing never mattered; a tick changes neither trust nor clusters, so post-tick behaviour is identical.
- Boundary: a low-tier fact needs **two** independent witness clusters (`corr = 2 ⇒ 0.5247`) before a subject-only query clears the threshold. One confirmation is not enough by design.

**Closed 2026-11-16 — working as designed.** Regression/characterization tests committed as `internal/intake/issue5_recall_test.go`. The "no score or reason detail" complaint is addressed by Step 2/4: `engram recall --why` will print `below-threshold 0.4233 < 0.5` instead of the bare abstain text.

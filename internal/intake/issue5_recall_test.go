package intake

// Issue #5 (issues.md §5) — diagnosis only, no fix in this phase.
//
// Symptom (owner, MCP, 2026-11-15): an acl=low fact was staged, an
// independent confirmation promoted it (confidence 0.8000,
// promoted=true), and recall by the exact subject alone kept
// returning ABSTAIN — before and after a tick — while subject +
// predicate retrieved the fact. A normal acl=user control fact
// retrieved by subject alone.
//
// Phase A verdict (2026-11-16): ONE mechanism, and it is arithmetic.
//
//   - T1 refutes the index-blind-spot hypothesis: an acl=low emit is
//     staged and not indexed (internal/index/index.go Add ->
//     processing.IsLiveCandidate), but the promotion path re-adds the
//     record to the serving index (internal/intake/correct_attest.go:307,
//     "promotion enters active visibility"). A confirmed fact IS
//     recallable — this test is the regression gate for that.
//   - T2 names the real cause in the post-rebuild state
//     (daemon.rebuild's own call, internal/daemon/daemon.go:145):
//     the fact IS a candidate, and one hit scores
//     0.25*(1+log(1+corr)) in [0.250, 0.423] < 0.5 while two hits
//     score [0.500, 0.847] >= 0.5 — FR6 arithmetic
//     (internal/processing/ranker.go:62), not a generator miss.
//     It also pins how many independent clusters a one-hit query
//     needs to clear 0.5 (corr=2: 0.5247).
//   - T3 is the control: the same flow at acl=user returns by subject
//     alone, proving the split is trust weight, not the query lane.

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"engram/internal/index"
	"engram/internal/processing"
	"engram/internal/query"
	"engram/internal/rpc"
)

// issue5Threshold is config.Default().AbstainThreshold — the value the
// daemon serves with unless calibration has moved it.
const issue5Threshold = 0.5

// issue5Subject returns a pseudorandom subject. Systematic names
// fuzzy-merge into one record and would muddy the diagnosis.
func issue5Subject(t *testing.T) string {
	t.Helper()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return "issue5_" + hex.EncodeToString(b[:])
}

// issue5In builds a currently-valid fact. The shared ein helper pins
// ValidTime {1,2} — a window the daemon's now-stamp would drop as
// expired, hiding the mechanism under a different gate.
func issue5In(sub, pred, obj string, acl rpc.AclTier) rpc.InputRecord {
	return rpc.InputRecord{
		Subject: sub, Predicate: pred, Object: obj,
		ValidTime:  rpc.Interval{From: 0, To: rpc.OpenEnd},
		Provenance: rpc.Provenance{Source: "issue5-src", Session: "issue5-s1"},
		ACL:        acl, BaseConfidence: 0.5, Payload: map[string]string{},
	}
}

// issue5Spec is the recall query the daemon would build: terms joined
// into the subject lane (internal/rpc/server.go Recall), caller tier
// as given, weights and threshold from config defaults.
func issue5Spec(sub, pred string, caller rpc.AclTier) query.Spec {
	return query.Spec{
		Subject: sub, Predicate: pred, Caller: caller, Budget: 10,
		Threshold: issue5Threshold, Beta: 0.5,
		TrustLow: 0.25, TrustUser: 1.0, TrustSys: 1.5,
		Now: time.Now().UnixNano(),
	}
}

// issue5Hits mirrors queryTokens+hitCount (internal/query/recall.go:186-205):
// the count of query tokens present in the record's indexed token set.
// Same Normalize, same lane — the count is the one recall computes.
func issue5Hits(idx *index.Index, spec query.Spec, id string) int {
	n := 0
	for _, f := range []string{spec.Subject, spec.Predicate, spec.Object} {
		for _, tok := range strings.Fields(processing.Normalize(f)) {
			if idx.Terms(tok).Contains(id) {
				n++
			}
		}
	}
	return n
}

// TestIssue5_PromotedFactIsRecallable pins the promotion promise: a
// fact the operator confirmed (cross-session) is served by a query
// that matches it. It passes because correct_attest.go:307 re-adds
// the promoted record to the serving index.
func TestIssue5_PromotedFactIsRecallable(t *testing.T) {
	e, s, idx := newEmitter(t, 100)
	sub := issue5Subject(t)
	res, err := e.Emit(issue5In(sub, "state", "promoted", rpc.ACLLow))
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if staged, _ := s.IsStaged(res.ID); !staged {
		t.Fatalf("low-tier emit must stage, got verdict=%s staged=false", res.Verdict)
	}
	_, indexedAtEmit := idx.ByID(res.ID)
	_, promoted, err := e.Attest(res.ID, true, "issue5-ops", "issue5-s2")
	if err != nil {
		t.Fatalf("attest: %v", err)
	}
	if !promoted {
		t.Fatal("independent confirm must promote")
	}
	if staged, _ := s.IsStaged(res.ID); staged {
		t.Fatal("promoted marker must peel")
	}
	_, indexedAfterPromote := idx.ByID(res.ID)
	t.Logf("index visibility: at emit (staged)=%v, after promote=%v",
		indexedAtEmit, indexedAfterPromote)

	got, err := query.Recall(idx, s, issue5Spec(sub, "state", rpc.ACLUser))
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if got.Abstained || len(got.Records) != 1 {
		t.Fatalf("confirmed fact not recallable: abstained=%v records=%d indexed_after_promote=%v",
			got.Abstained, len(got.Records), indexedAfterPromote)
	}
}

// TestIssue5_SubjectOnlyAbstainsByArithmetic reproduces the owner's
// observation once a rebuild has indexed the promoted fact: the
// candidate IS found, and one hit cannot clear the threshold while
// two hits do.
func TestIssue5_SubjectOnlyAbstainsByArithmetic(t *testing.T) {
	e, s, _ := newEmitter(t, 100)
	sub := issue5Subject(t)
	res, err := e.Emit(issue5In(sub, "state", "promoted", rpc.ACLLow))
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if _, promoted, err := e.Attest(res.ID, true, "issue5-ops", "issue5-s2"); err != nil || !promoted {
		t.Fatalf("attest: promoted=%v err=%v", promoted, err)
	}
	// Exactly the rebuild daemon.rebuild performs after a restart
	// (internal/daemon/daemon.go:145-149).
	staged, err := s.ListStaged()
	if err != nil {
		t.Fatalf("ListStaged: %v", err)
	}
	fresh, err := index.Rebuild(s, staged)
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if _, ok := fresh.ByID(res.ID); !ok {
		t.Fatalf("rebuild must index the promoted record")
	}

	one := issue5Spec(sub, "", rpc.ACLUser)
	two := issue5Spec(sub, "state", rpc.ACLUser)
	if h := issue5Hits(fresh, one, res.ID); h != 1 {
		t.Fatalf("subject-only must hit once, got %d", h)
	}
	if h := issue5Hits(fresh, two, res.ID); h != 2 {
		t.Fatalf("subject+predicate must hit twice, got %d", h)
	}

	gotOne, err := query.Recall(fresh, s, one)
	if err != nil {
		t.Fatalf("recall subject-only: %v", err)
	}
	if !gotOne.Abstained || len(gotOne.Records) != 0 {
		t.Fatalf("subject-only must abstain for a low-tier fact, got abstained=%v records=%d",
			gotOne.Abstained, len(gotOne.Records))
	}
	gotTwo, err := query.Recall(fresh, s, two)
	if err != nil {
		t.Fatalf("recall subject+predicate: %v", err)
	}
	if gotTwo.Abstained || len(gotTwo.Records) != 1 {
		t.Fatalf("subject+predicate must serve the fact, got abstained=%v records=%d",
			gotTwo.Abstained, len(gotTwo.Records))
	}

	// The mechanism, in numbers: low trust 0.25, R ~= 1, and the
	// log boost spans corr=0 (no witness cluster) to corr=1 (the one
	// independent confirm). Both subject-only bounds sit below the
	// threshold; both subject+predicate bounds sit at or above it.
	lo1 := processing.RankScore(1, 1, 0.25, 0, 0.5)
	hi1 := processing.RankScore(1, 1, 0.25, 1, 0.5)
	lo2 := processing.RankScore(2, 1, 0.25, 0, 0.5)
	hi2 := processing.RankScore(2, 1, 0.25, 1, 0.5)
	t.Logf("hits=1: score in [%.4f, %.4f] (abstain); hits=2: score in [%.4f, %.4f] (served); observed served=%.4f",
		lo1, hi1, lo2, hi2, gotTwo.Scores[0])
	if !(hi1 < issue5Threshold) {
		t.Fatalf("expected every one-hit score below %.1f, top bound %.4f", issue5Threshold, hi1)
	}
	if !(lo2 >= issue5Threshold) {
		t.Fatalf("expected every two-hit score at or above %.1f, low bound %.4f", issue5Threshold, lo2)
	}
	if gotTwo.Scores[0] < issue5Threshold {
		t.Fatalf("served score %.4f must clear the threshold", gotTwo.Scores[0])
	}

	// The actionable boundary for the design question: how many
	// independent witness clusters a low-tier fact needs before a
	// single (subject-only) hit clears 0.5.
	corr2 := processing.RankScore(1, 1, 0.25, 2, 0.5)
	corr3 := processing.RankScore(1, 1, 0.25, 3, 0.5)
	t.Logf("subject-only low-tier by clusters: corr=0 %.4f, corr=1 %.4f, corr=2 %.4f, corr=3 %.4f",
		lo1, hi1, corr2, corr3)
	if !(corr2 >= issue5Threshold) {
		t.Fatalf("expected corr=2 to clear %.1f, got %.4f", issue5Threshold, corr2)
	}
}

// TestIssue5_UserTierSubjectOnlyReturns is the control: the same
// subject-only lane with user trust (1.0) serves the fact, so the
// abstain in T2 is trust weight, not a generator miss.
func TestIssue5_UserTierSubjectOnlyReturns(t *testing.T) {
	e, s, idx := newEmitter(t, 100)
	sub := issue5Subject(t)
	if _, err := e.Emit(issue5In(sub, "state", "control", rpc.ACLUser)); err != nil {
		t.Fatalf("emit: %v", err)
	}
	got, err := query.Recall(idx, s, issue5Spec(sub, "", rpc.ACLUser))
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if got.Abstained || len(got.Records) != 1 {
		t.Fatalf("user-tier fact must serve by subject alone: abstained=%v records=%d",
			got.Abstained, len(got.Records))
	}
}

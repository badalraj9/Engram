package query

// Operator funnel tests (SPEC docs/OP-CHANNEL-SPEC.md §4): every
// rejection lands in exactly one row, the sum identity holds, and the
// numbers a reason carries are the numbers the ranker produced.
// Explain is not a second pipeline — these tests run the same gates
// Recall runs.
//
// Fixture note (AGENTS §7): subjects are short pseudorandom tokens.
// Systematic names ("pump alpha" vs "pump beta") trigram-fuzzy-match
// and silently MERGE at emit, which would leave the funnel testing a
// corpus it never built.

import (
	"reflect"
	"testing"
	"time"

	"engram/internal/intake"
	"engram/internal/rpc"
)

// fsum enforces the funnel's identities (SPEC §4.5): every candidate
// is either an eligibility rejection or eligible, and every eligible
// record is either a selection drop or returned.
func fsum(t *testing.T, f Funnel) {
	t.Helper()
	if !f.SumOK {
		t.Fatalf("funnel SumOK false: %+v", f)
	}
	if f.EligibilityTotal+f.Eligible != f.Candidates {
		t.Fatalf("pool identity broken: eligibility=%d eligible=%d candidates=%d",
			f.EligibilityTotal, f.Eligible, f.Candidates)
	}
	if f.SelectionTotal+f.Returned != f.Eligible {
		t.Fatalf("eligible identity broken: selection=%d returned=%d eligible=%d",
			f.SelectionTotal, f.Returned, f.Eligible)
	}
}

// ffind returns the reason for one record id, failing when the id was
// never rejected (or was rejected twice).
func ffind(t *testing.T, f Funnel, id string) Reason {
	t.Helper()
	var out *Reason
	for i := range f.Reasons {
		if f.Reasons[i].ID != id {
			continue
		}
		if out != nil {
			t.Fatalf("record %q has two reasons: %+v / %+v", id, *out, f.Reasons[i])
		}
		out = &f.Reasons[i]
	}
	if out == nil {
		t.Fatalf("no reason for %q in %+v", id, f.Reasons)
	}
	return *out
}

// explainEmit emits a fixture and returns its record id.
func explainEmit(t *testing.T, e *intake.Emitter, in rpc.InputRecord) string {
	t.Helper()
	res, err := e.Emit(in)
	if err != nil {
		t.Fatalf("emit %s|%s|%s: %v", in.Subject, in.Predicate, in.Object, err)
	}
	return res.ID
}

// TestExplain_SumInvariant pins the two-claim funnel on a mixed pool:
// every kind of rejection has its own row, and the rows add up to the
// pre-ACL candidate count (SPEC §4.5).
func TestExplain_SumInvariant(t *testing.T) {
	e, s, idx := qsetup(t)
	future := time.Now().UnixNano() + int64(time.Hour)

	// Live: one subject with two coexisting versions (disjoint keys,
	// different objects — the gate's §4.4c path), plus two more
	// subjects. Same-subject dedup collapses the pair.
	k1 := explainEmit(t, e, qin("kx7q", "runs", "yes", "s", "s1", rpc.ACLUser))
	k2 := explainEmit(t, e, qin("kx7q", "runs dry", "no", "s", "s1", rpc.ACLUser))
	explainEmit(t, e, qin("mz2v", "runs", "yes", "s", "s1", rpc.ACLUser))
	explainEmit(t, e, qin("pt4r", "runs", "yes", "s", "s1", rpc.ACLUser))
	// Expired window.
	expired := explainEmit(t, e, qinW("wh9d", "runs", "yes", "s", "s1", qnow-7200e9, qnow-60e9))
	// Not visible to a user caller.
	hidden := qin("nv3s", "runs", "yes", "ops", "s0", rpc.ACLUser)
	hidden.ACL = rpc.ACLSystem
	tiered := explainEmit(t, e, hidden)
	// Hiding, not gone.
	scheduled := explainEmit(t, e, qinW("jc8m", "runs", "yes", "s", "s1", future, future+int64(time.Hour)))

	spec := qspec("", "runs", rpc.ACLUser)
	spec.Budget = 2
	spec.Now = qnow
	res, f, err := RecallExplain(idx, s, spec)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	if res.Abstained || len(res.Records) != 2 {
		t.Fatalf("expected two returned records, got %+v", res)
	}
	if f.Candidates != 7 {
		t.Fatalf("candidates = %d, want 7 (pre-ACL pool): %+v", f.Candidates, f)
	}
	if f.Eligibility[ReasonExpired] != 1 || f.Eligibility[ReasonTier] != 1 || f.Eligibility[ReasonScheduled] != 1 {
		t.Fatalf("eligibility rows: %+v", f.Eligibility)
	}
	if f.Selection[ReasonOutranked] != 1 || f.Selection[ReasonBudget] != 1 {
		t.Fatalf("selection rows: %+v", f.Selection)
	}
	if f.Returned != 2 || f.Eligible != 4 {
		t.Fatalf("returned/eligible: %+v", f)
	}
	if f.CandidatesByTier[string(rpc.ACLSystem)] != 1 {
		t.Fatalf("acl split must name the system candidate: %+v", f.CandidatesByTier)
	}
	fsum(t, f)

	// Each row is backed by the reason for the specific record.
	if r := ffind(t, f, expired); r.Code != ReasonExpired {
		t.Fatalf("expired reason: %+v", r)
	}
	if r := ffind(t, f, tiered); r.Code != ReasonTier {
		t.Fatalf("tier reason: %+v", r)
	}
	if r := ffind(t, f, scheduled); r.Code != ReasonScheduled || r.Raw != "" {
		t.Fatalf("scheduled reason: %+v", r)
	}
	// The dedup loser's reason names the record that beat it on its
	// own subject (which may itself be budget-dropped later).
	for _, r := range f.Reasons {
		if r.Code != ReasonOutranked {
			continue
		}
		if r.LostTo != k1 && r.LostTo != k2 {
			t.Fatalf("outranked lost_to %q is not the subject's dedup winner (%s/%s)", r.LostTo, k1, k2)
		}
		if r.LostTo == r.ID {
			t.Fatalf("outranked record named itself as winner: %+v", r)
		}
	}
}

// TestExplain_BelowThreshold pins the issue-5 arithmetic in the
// funnel: a record that scored but fell short carries its own score
// and hit count (SPEC §3.1 amendment), and the run abstains.
func TestExplain_BelowThreshold(t *testing.T) {
	e, s, idx := qsetup(t)
	id := explainEmit(t, e, qin("kx7q", "runs", "yes", "s", "s1", rpc.ACLUser))

	// Probe the score the ranker actually produced (same store, same
	// spec): the threshold test must not hardcode the curve.
	spec := qspec("kx7q", "runs", rpc.ACLUser)
	spec.Threshold = 0
	probe, _, err := RecallExplain(idx, s, spec)
	if err != nil || probe.Abstained || len(probe.Scores) != 1 {
		t.Fatalf("probe: %+v err=%v", probe, err)
	}
	score := probe.Scores[0]
	if score <= 0 {
		t.Fatalf("probe score must be positive, got %v", score)
	}

	spec.Threshold = score + 0.001
	res, f, err := RecallExplain(idx, s, spec)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	if !res.Abstained || len(res.Records) != 0 {
		t.Fatalf("must ABSTAIN, got %+v", res)
	}
	if !f.Abstained || f.Returned != 0 || f.SelectionTotal != 0 {
		t.Fatalf("abstained funnel: %+v", f)
	}
	if f.Eligibility[ReasonBelowThreshold] != 1 {
		t.Fatalf("below-threshold row: %+v", f.Eligibility)
	}
	r := ffind(t, f, id)
	if r.Code != ReasonBelowThreshold || r.Score != score || r.Hits == 0 {
		t.Fatalf("below-threshold reason must carry score %v and hits: %+v", score, r)
	}
	fsum(t, f)
}

// TestExplain_Shadowed pins the §4.3 rule for a live pair: a new
// lower-tier claim conflicting with a higher-tier record becomes the
// BOTH pair, and the dedup loser is shadowed — never outranked.
func TestExplain_Shadowed(t *testing.T) {
	e, s, idx := qsetup(t)
	sys := qin("zx9k", "runs", "yes", "ops", "s0", rpc.ACLUser)
	sys.ACL = rpc.ACLSystem
	explainEmit(t, e, sys)
	// Lower tier + conflicting object → bothOutcome (no supersede:
	// a low-tier claim never overwrites a higher-tier one).
	user := explainEmit(t, e, qin("zx9k", "runs", "no", "s", "s2", rpc.ACLUser))

	spec := qspec("zx9k", "runs", rpc.ACLSystem)
	res, f, err := RecallExplain(idx, s, spec)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	if len(res.Records) != 1 || res.Records[0].ACL != rpc.ACLSystem {
		t.Fatalf("expected the system winner, got %+v", res.Records)
	}
	winner := res.Records[0].ID
	if winner == user {
		t.Fatalf("the higher-tier record must win dedup, got %+v", res.Records)
	}
	r := ffind(t, f, user)
	if r.Code != ReasonShadowed || r.LostTo != winner {
		t.Fatalf("BOTH loser must be shadowed with lost_to=%q: %+v", winner, r)
	}
	if f.Selection[ReasonShadowed] != 1 || f.Selection[ReasonOutranked] != 0 {
		t.Fatalf("selection rows: %+v", f.Selection)
	}
	fsum(t, f)
}

// TestExplain_Outranked pins the §4.3 rule for plain versions: two
// ACTIVE records on one subject (disjoint keys) dedup to one, and the
// loser is outranked, naming the winner.
func TestExplain_Outranked(t *testing.T) {
	e, s, idx := qsetup(t)
	explainEmit(t, e, qin("kx7q", "runs", "yes", "s", "s1", rpc.ACLUser))
	explainEmit(t, e, qin("kx7q", "runs dry", "no", "s", "s1", rpc.ACLUser))

	res, f, err := RecallExplain(idx, s, qspec("kx7q", "runs", rpc.ACLUser))
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	if len(res.Records) != 1 {
		t.Fatalf("dedup must return one record, got %+v", res)
	}
	winner := res.Records[0].ID
	var loser string
	for _, r := range f.Reasons {
		if r.Code == ReasonOutranked {
			loser = r.ID
			if r.LostTo != winner {
				t.Fatalf("outranked lost_to = %q, want %q", r.LostTo, winner)
			}
		}
	}
	if loser == "" || loser == winner {
		t.Fatalf("expected one outranked loser, got %+v", f.Reasons)
	}
	if f.Selection[ReasonOutranked] != 1 || f.Selection[ReasonShadowed] != 0 {
		t.Fatalf("ACTIVE loser must be outranked: %+v", f.Selection)
	}
	fsum(t, f)
}

// TestExplain_NotYetValidWindow pins the second scheduled direction:
// a record whose valid_from is still ahead of the injected now is
// hiding (raw not-yet-valid), not expired.
func TestExplain_NotYetValidWindow(t *testing.T) {
	e, s, idx := qsetup(t)
	// valid_from = 1000 ns is far in the past for the emitting wall
	// clock (so the record is ACTIVE), but ahead of the injected now.
	id := explainEmit(t, e, qinW("kx7q", "runs", "yes", "s", "s1", 1000, 1<<62))
	_, f, err := RecallExplain(idx, s, qspecAt("kx7q", "runs", rpc.ACLUser, 0))
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	r := ffind(t, f, id)
	if r.Code != ReasonScheduled || r.Raw != "not-yet-valid" {
		t.Fatalf("not-yet-valid reason: %+v", r)
	}
	fsum(t, f)
}

// TestExplain_Quarantined pins the defense-in-depth gate: a record
// that reached the serving index before it was staged is withheld at
// recall time. The index is made stale deliberately (Add after emit)
// — that is the only path a staged record can be a candidate.
func TestExplain_Quarantined(t *testing.T) {
	e, s, idx := qsetup(t)
	low := qin("kx7q", "runs", "yes", "low-src", "s9", rpc.ACLUser)
	low.ACL = rpc.ACLLow
	id := explainEmit(t, e, low)

	rec, err := s.Get(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !idx.Add(rec, map[string]bool{}) {
		t.Fatalf("stale-index setup: Add refused %q", id)
	}

	spec := qspec("kx7q", "runs", rpc.ACLSystem)
	spec.Threshold = 0
	_, f, err := RecallExplain(idx, s, spec)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	r := ffind(t, f, id)
	if r.Code != ReasonQuarantined {
		t.Fatalf("stale indexed staged record must be quarantined: %+v", r)
	}
	fsum(t, f)
}

// TestExplain_ParityWithRecall pins the no-second-pipeline rule: the
// default path and the explain path return the same records, scores
// and confidences (SPEC §4.4).
func TestExplain_ParityWithRecall(t *testing.T) {
	e, s, idx := qsetup(t)
	explainEmit(t, e, qin("kx7q", "runs", "yes", "s", "s1", rpc.ACLUser))
	explainEmit(t, e, qin("kx7q", "runs dry", "no", "s", "s1", rpc.ACLUser))
	explainEmit(t, e, qin("mz2v", "runs", "yes", "s", "s1", rpc.ACLUser))
	hidden := qin("nv3s", "runs", "yes", "ops", "s0", rpc.ACLUser)
	hidden.ACL = rpc.ACLSystem
	explainEmit(t, e, hidden)
	explainEmit(t, e, qinW("wh9d", "runs", "yes", "s", "s1", qnow-7200e9, qnow-60e9))

	spec := qspec("", "runs", rpc.ACLUser)
	spec.Now = qnow
	plain, err := Recall(idx, s, spec)
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	explained, _, err := RecallExplain(idx, s, spec)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	if !reflect.DeepEqual(plain, explained) {
		t.Fatalf("explain drifted from recall:\nrecall=%+v\nexplain=%+v", plain, explained)
	}

	// Same parity on the abstain path.
	spec.Threshold = 1e9
	plain, err = Recall(idx, s, spec)
	if err != nil {
		t.Fatalf("recall abstain: %v", err)
	}
	explained, f, err := RecallExplain(idx, s, spec)
	if err != nil {
		t.Fatalf("explain abstain: %v", err)
	}
	if !plain.Abstained || !explained.Abstained || len(explained.Records) != 0 {
		t.Fatalf("abstain parity: plain=%+v explain=%+v", plain, explained)
	}
	fsum(t, f)
}

// TestExplain_DeadReasonClassifies pins the raw codes the vocabulary
// has no exact name for (SPEC §4.1): derived and other dead states
// stay "other" with a raw reason, never a silent drop.
func TestExplain_DeadReasonClassifies(t *testing.T) {
	staged := map[string]bool{"q": true}
	cases := []struct {
		name string
		rec  rpc.Record
		code string
		raw  string
	}{
		{"staged", rpc.Record{ID: "q", Type: rpc.RecordEpisodic}, ReasonQuarantined, ""},
		{"derived", rpc.Record{ID: "d", Type: rpc.RecordSummary}, ReasonOther, "derived"},
		{"tombstoned", rpc.Record{ID: "t", Type: rpc.RecordEpisodic, Status: rpc.StatusTombstoned}, ReasonSuperseded, ""},
		{"other", rpc.Record{ID: "x", Type: rpc.RecordEpisodic, Status: rpc.StatusBoth}, ReasonOther, "not-live"},
	}
	for _, c := range cases {
		code, raw := deadReason(c.rec, staged)
		if code != c.code || raw != c.raw {
			t.Fatalf("%s: got (%q,%q), want (%q,%q)", c.name, code, raw, c.code, c.raw)
		}
	}
}

// TestExplain_InvariantFailsLoud pins fail-loud: a funnel that does
// not sum is an error, never a published approximation (SPEC §4.5).
func TestExplain_InvariantFailsLoud(t *testing.T) {
	r := newRecorder()
	r.begin([]rpc.Record{{ID: "a"}, {ID: "b"}})
	r.reject("a", ReasonTier, "")
	if _, err := r.finish(0, 0, false); err == nil {
		t.Fatal("a candidate that vanished from the rows must error")
	}
	// Sum is fine but eligible disagrees with selection+returned.
	r2 := newRecorder()
	r2.begin([]rpc.Record{{ID: "a"}})
	if _, err := r2.finish(1, 0, false); err == nil {
		t.Fatal("eligible != selection+returned must error")
	}
}

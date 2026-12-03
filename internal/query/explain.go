package query

// Operator funnel capture (SPEC docs/OP-CHANNEL-SPEC.md §4).
//
// The recorder is the EXPLAIN-ONLY side of recall: Recall passes nil
// and pays one nil-checked method call per drop site; RecallExplain
// passes a recorder and gets one reason per rejected candidate. There
// is no second pipeline — every gate in recall.go records what it
// already decided.
//
// Precedence (SPEC §4.1): the first gate that fires wins, and each
// candidate lands in exactly one row. The invariant that makes the
// funnel trustworthy is checked here and fails loud:
//
//	eligibility_total + selection_total + returned == candidates

import (
	"fmt"

	"engram/internal/index"
	"engram/internal/processing"
	"engram/internal/rpc"
	"engram/internal/truth"
)

// Reason codes (SPEC §4.1). Eligibility rejections, selection drops,
// and the compatibility escape hatch. The values are the wire
// vocabulary — do not rename them without a spec amendment.
const (
	ReasonTier           = "tier"
	ReasonExpired        = "expired"
	ReasonScheduled      = "scheduled"
	ReasonSuperseded     = "superseded"
	ReasonQuarantined    = "quarantined"
	ReasonBelowThreshold = "below-threshold"

	ReasonShadowed  = "shadowed"
	ReasonOutranked = "outranked"
	ReasonBudget    = "budget"

	ReasonOther = "other"
)

// Reason is one rejected candidate. Score/Hits are set for
// below-threshold and the selection drops (SPEC §3.1 amendment);
// LostTo names the winner for shadowed/outranked.
type Reason struct {
	ID     string
	Code   string
	Raw    string
	Score  float64
	Hits   int
	LostTo string
}

// Funnel is one recall run's accounting. Eligible counts records
// that cleared eligibility (threshold) and is therefore
// selection_total + returned.
type Funnel struct {
	Candidates       int
	CandidatesByTier map[string]int
	Eligibility      map[string]int
	Selection        map[string]int
	Reasons          []Reason
	Eligible         int
	Returned         int
	Abstained        bool
	EligibilityTotal int
	SelectionTotal   int
	SumOK            bool
}

// RecallExplain is Recall plus its funnel. Same function, same gates:
// the public Recall calls recallLoop with a nil recorder and this
// calls it with one.
func RecallExplain(idx *index.Index, store *truth.Store, spec Spec) (Result, Funnel, error) {
	res, f, err := recallLoop(idx, store, spec, newRecorder())
	if err != nil {
		return Result{}, Funnel{}, err
	}
	if f == nil {
		return Result{}, Funnel{}, fmt.Errorf("query: explain produced no funnel")
	}
	return res, *f, nil
}

// recorder accumulates a funnel. Every method is nil-safe so recall's
// default path calls them unconditionally and allocates nothing.
type recorder struct {
	f Funnel
}

func newRecorder() *recorder {
	return &recorder{f: Funnel{
		CandidatesByTier: make(map[string]int),
		Eligibility:      make(map[string]int),
		Selection:        make(map[string]int),
	}}
}

// begin records the pre-ACL candidate pool (SPEC §4.2: CANDIDATES is
// the pool before any filter, so tier can fire and every matched row
// is accounted for).
func (r *recorder) begin(pool []rpc.Record) {
	if r == nil {
		return
	}
	r.f.Candidates = len(pool)
	for _, p := range pool {
		r.f.CandidatesByTier[string(p.ACL)]++
	}
}

// reject records one eligibility rejection.
func (r *recorder) reject(id, code, raw string) {
	if r == nil {
		return
	}
	r.f.Eligibility[code]++
	r.f.Reasons = append(r.f.Reasons, Reason{ID: id, Code: code, Raw: raw})
}

// rejectScored records an eligibility rejection that has a number to
// show (below-threshold: "0.4233 < 0.5").
func (r *recorder) rejectScored(id, code string, score float64, hits int) {
	if r == nil {
		return
	}
	r.f.Eligibility[code]++
	r.f.Reasons = append(r.f.Reasons, Reason{ID: id, Code: code, Score: score, Hits: hits})
}

// dropSelected records one selection drop, naming the winner when
// there is one (shadowed/outranked); budget drops have none.
func (r *recorder) dropSelected(id, code string, score float64, hits int, lostTo string) {
	if r == nil {
		return
	}
	r.f.Selection[code]++
	r.f.Reasons = append(r.f.Reasons, Reason{ID: id, Code: code, Score: score, Hits: hits, LostTo: lostTo})
}

// belowThreshold marks the scored records that the threshold gate
// dropped, so the eligibility row never undercounts (Option B,
// SPEC §7.4).
func (r *recorder) belowThreshold(scored, kept []processing.Scored) {
	if r == nil {
		return
	}
	keep := make(map[string]bool, len(kept))
	for _, s := range kept {
		keep[s.Record.ID] = true
	}
	for _, s := range scored {
		if keep[s.Record.ID] {
			continue
		}
		r.rejectScored(s.Record.ID, ReasonBelowThreshold, s.Score, s.Hits)
	}
}

// dedupDrops marks the dedup losers and names the winner for their
// subject. A BOTH-state loser is the live pair member that lost
// (shadowed — SPEC §4.3); any other same-subject loser is outranked.
func (r *recorder) dedupDrops(deduped, dropped []processing.Scored) {
	if r == nil {
		return
	}
	winners := make(map[string]string, len(deduped))
	for _, s := range deduped {
		winners[processing.Normalize(s.Record.Subject)] = s.Record.ID
	}
	for _, s := range dropped {
		code := ReasonOutranked
		if s.Record.Status == rpc.StatusBoth {
			code = ReasonShadowed
		}
		r.dropSelected(s.Record.ID, code, s.Score, s.Hits, winners[processing.Normalize(s.Record.Subject)])
	}
}

// budgetDrops marks the eligible records the requested budget cut.
func (r *recorder) budgetDrops(losers []processing.Scored) {
	if r == nil {
		return
	}
	for _, s := range losers {
		r.dropSelected(s.Record.ID, ReasonBudget, s.Score, s.Hits, "")
	}
}

// finish computes the totals and enforces the invariant. A funnel
// that does not sum is an error, never a published approximation.
//
//	eligibility_total + eligible            == candidates
//	selection_total   + returned            == eligible
//
// which is the published form (eligibility_total + selection_total +
// returned == candidates). Eligible counts records that cleared the
// eligibility gates — threshold included — before dedup and budget.
func (r *recorder) finish(eligible, returned int, abstained bool) (*Funnel, error) {
	if r == nil {
		return nil, nil
	}
	f := r.f
	f.Eligible = eligible
	f.Returned = returned
	f.Abstained = abstained
	for _, n := range f.Eligibility {
		f.EligibilityTotal += n
	}
	for _, n := range f.Selection {
		f.SelectionTotal += n
	}
	okPool := f.EligibilityTotal+eligible == f.Candidates
	okEligible := f.SelectionTotal+returned == eligible
	f.SumOK = okPool && okEligible
	if !okPool {
		return &f, fmt.Errorf(
			"query: funnel pool mismatch: eligibility=%d eligible=%d candidates=%d",
			f.EligibilityTotal, eligible, f.Candidates)
	}
	if !okEligible {
		return &f, fmt.Errorf(
			"query: funnel eligible mismatch: eligible=%d selection=%d returned=%d",
			eligible, f.SelectionTotal, returned)
	}
	return &f, nil
}

// deadReason classifies a non-live candidate for the funnel: the
// eligibility row it belongs to, plus a raw code when the vocabulary
// has no exact name (SPEC §4.1 "other").
func deadReason(r rpc.Record, staged map[string]bool) (code, raw string) {
	if staged[r.ID] {
		return ReasonQuarantined, ""
	}
	if r.Type.Derived() {
		return ReasonOther, "derived"
	}
	if r.Status == rpc.StatusTombstoned {
		return ReasonSuperseded, ""
	}
	return ReasonOther, "not-live"
}

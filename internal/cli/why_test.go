package cli

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"engram/internal/operator"
)

func whyExample() operator.ExplainResp {
	return operator.ExplainResp{
		Funnel: operator.Funnel{
			Candidates: 3, Eligible: 2, Returned: 1, SumOK: true,
			ACL:         operator.ACLSplit{CandidatesByTier: map[string]int{"user": 3}},
			Eligibility: map[string]int{"below-threshold": 1}, EligibilityTotal: 1,
			Selection: map[string]int{"outranked": 1}, SelectionTotal: 1,
		},
		Reasons: []operator.Reason{
			{ID: "low", Code: "below-threshold", Score: 0.4233, Hits: 1},
			{ID: "loser", Code: "outranked", Score: 0.75, Hits: 2, LostTo: "winner"},
		},
		Records: []operator.RecordView{{ID: "winner", Subject: "pump", Predicate: "runs", Object: "yes", Status: "ACTIVE", BaseConfidence: 0.5}},
	}
}

// SPEC 4.4/4.5: separate eligibility and selection; returned rows retain the
// plain recall golden. Do not infer a numeric threshold absent from the wire.
func TestWhy_Render(t *testing.T) {
	var b bytes.Buffer
	if err := writeWhy(&b, whyExample()); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{
		"- pump | runs | yes  ACTIVE  conf 0.50  id=winner\n",
		"candidates 3  eligible 2  returned 1", "ACL candidates", "user 3",
		"eligibility 1 rejected", "selection 1 dropped", "below-threshold 1",
		"low  below-threshold  score 0.4233  hits 1", "lost to winner",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "< 0.5") {
		t.Fatal("renderer invented a threshold")
	}
}

func TestWhy_AbstainAndEmpty(t *testing.T) {
	r := operator.ExplainResp{Funnel: operator.Funnel{SumOK: true, Abstained: true}}
	var b bytes.Buffer
	if err := writeWhy(&b, r); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), "ABSTAIN: nothing cleared the threshold\n") || !strings.Contains(b.String(), "rejection details\n    (none)") {
		t.Fatalf("empty explanation:\n%s", b.String())
	}
	r.Funnel.Candidates = 1
	r.Funnel.ACL.CandidatesByTier = map[string]int{"user": 1}
	r.Funnel.Eligibility = map[string]int{"other": 1}
	r.Funnel.EligibilityTotal = 1
	r.Reasons = []operator.Reason{{ID: "missing", Code: "other", Raw: "vanished"}}
	b.Reset()
	if err := writeWhy(&b, r); err != nil || !strings.Contains(b.String(), "other (vanished)") {
		t.Fatalf("raw compatibility reason lost: %v %s", err, b.String())
	}
}

// SPEC 4.4: even a peer claiming sum_ok=true cannot publish contradictory
// totals/maps/row counts. Refusal precedes the record rows on stdout.
func TestWhy_RefuseMismatch(t *testing.T) {
	for _, corrupt := range []func(*operator.ExplainResp){
		func(r *operator.ExplainResp) { r.Funnel.SumOK = false },
		func(r *operator.ExplainResp) { r.Funnel.Abstained = true },
		func(r *operator.ExplainResp) { r.Funnel.Candidates++ },
		func(r *operator.ExplainResp) { r.Funnel.Eligible-- },
		func(r *operator.ExplainResp) { r.Funnel.SelectionTotal++ },
		func(r *operator.ExplainResp) { r.Funnel.Eligibility["other"] = 1 },
		func(r *operator.ExplainResp) { r.Funnel.ACL.CandidatesByTier["low"] = 1 },
		func(r *operator.ExplainResp) { r.Funnel.ACL.RejectedTier = 1 },
		func(r *operator.ExplainResp) { r.Funnel.Selection["budget"] = -1 },
		func(r *operator.ExplainResp) { r.Records = nil },
		func(r *operator.ExplainResp) { r.Reasons = nil },
	} {
		r := whyExample()
		corrupt(&r)
		var b bytes.Buffer
		if err := writeWhy(&b, r); err == nil || b.Len() != 0 {
			t.Fatalf("inconsistent result published: err=%v stdout=%q", err, b.String())
		}
	}
}

// Owner limit 2026-12-02: both sides of the 20-detail boundary. Only text
// truncates; renderer does not mutate the response used by JSON output.
func TestWhy_DetailLimit(t *testing.T) {
	for _, n := range []int{19, 20, 21} {
		r := operator.ExplainResp{Funnel: operator.Funnel{
			Candidates: n, EligibilityTotal: n, Abstained: true, SumOK: true,
			ACL:         operator.ACLSplit{CandidatesByTier: map[string]int{"user": n}},
			Eligibility: map[string]int{"expired": n},
		}}
		for i := 0; i < n; i++ {
			r.Reasons = append(r.Reasons, operator.Reason{ID: fmt.Sprintf("rec-%02d", i), Code: "expired"})
		}
		var b bytes.Buffer
		if err := writeWhy(&b, r); err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(b.String(), "  expired\n"); got != min(n, whyReasonLimit) {
			t.Fatalf("%d reasons: printed %d details", n, got)
		}
		if strings.Contains(b.String(), "more rejected") != (n > whyReasonLimit) {
			t.Fatalf("%d reasons: incorrect omission notice\n%s", n, b.String())
		}
		if n == 21 && !strings.Contains(b.String(), "... 1 more rejected (use --json for all)") {
			t.Fatal("omitted count is wrong")
		}
		if len(r.Reasons) != n {
			t.Fatal("text renderer truncated the response itself")
		}
	}
}

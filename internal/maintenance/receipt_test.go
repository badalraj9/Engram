package maintenance

// Tick receipts in the tick's own boundary (SPEC
// docs/OP-CHANNEL-SPEC.md §6): the operator channel can only publish
// numbers the tick actually wrote down, so this pins receipt ==
// Result and receipt rows == the records the tick closed/created.

import (
	"testing"

	"engram/internal/rpc"
)

// TestTick_ReceiptMatchesResult pins one tick's receipt against its
// Result and against the store: closed versions really are the
// expired ones, synthesized ids really are live SUMMARY records.
func TestTick_ReceiptMatchesResult(t *testing.T) {
	e, s, idx := mopen(t)
	old, err := e.Emit(minputW("was", "state", "old", "s", "s1", tickWall-7200e9, tickWall-60e9))
	if err != nil {
		t.Fatalf("emit expired: %v", err)
	}
	for _, p := range []string{"p1", "p2"} {
		if _, err := e.Emit(minput("saga", p, "o", "s", "sess", rpc.ACLUser)); err != nil {
			t.Fatalf("emit cluster: %v", err)
		}
	}

	res, err := Consolidate(s, idx, 0, tickWall)
	if err != nil {
		t.Fatalf("tick: %v", err)
	}
	rs, err := s.LastReceipts(1)
	if err != nil {
		t.Fatalf("receipts: %v", err)
	}
	if len(rs) != 1 {
		t.Fatalf("want one receipt, got %+v", rs)
	}
	r := rs[0]
	if r.Tick != 0 || r.AtUnixMS != tickWall/1_000_000 {
		t.Fatalf("receipt identity: %+v", r)
	}
	if len(r.Closed) != 1 || r.Closed[0] != old.ID {
		t.Fatalf("closed = %v, want [%s]", r.Closed, old.ID)
	}
	if len(r.Synthesized) != res.Consolidated || len(r.Synthesized) != 1 {
		t.Fatalf("synthesized = %v, Result.Consolidated = %d", r.Synthesized, res.Consolidated)
	}
	summary, err := s.Get(r.Synthesized[0])
	if err != nil || summary.Type != rpc.RecordSummary || summary.Status == rpc.StatusTombstoned {
		t.Fatalf("synthesized id must be a live summary: %+v err=%v", summary, err)
	}
	wantCounts := map[string]int{
		"swept":        res.Swept,
		"consolidated": res.Consolidated,
		"expired":      res.Expired,
		"activated":    res.Activated,
		"retired":      res.Retired,
		"pruned":       res.Pruned,
	}
	for k, v := range wantCounts {
		if r.Counts[k] != v {
			t.Fatalf("count %q = %d, want %d (receipt %+v, result %+v)", k, r.Counts[k], v, r.Counts, res)
		}
	}
}

// TestTick_ReceiptIsPerTick pins accumulation: every accepted tick
// appends its own receipt, newest-first on read, and an empty tick
// still records that it closed nothing.
func TestTick_ReceiptIsPerTick(t *testing.T) {
	e, s, idx := mopen(t)
	if _, err := e.Emit(minputW("was", "state", "old", "s", "s1", tickWall-7200e9, tickWall-60e9)); err != nil {
		t.Fatalf("emit: %v", err)
	}
	for tick := int64(0); tick < 3; tick++ {
		if _, err := Consolidate(s, idx, tick, tickWall); err != nil {
			t.Fatalf("tick %d: %v", tick, err)
		}
	}
	rs, err := s.LastReceipts(5)
	if err != nil {
		t.Fatalf("receipts: %v", err)
	}
	if len(rs) != 3 || rs[0].Tick != 2 || rs[1].Tick != 1 || rs[2].Tick != 0 {
		t.Fatalf("want ticks [2 1 0], got %+v", rs)
	}
	if len(rs[2].Closed) != 1 {
		t.Fatalf("tick 0 must record its closed version: %+v", rs[2])
	}
	for _, r := range rs[:2] {
		if len(r.Closed) != 0 || len(r.Synthesized) != 0 {
			t.Fatalf("idle tick %d must record empty rows: %+v", r.Tick, r)
		}
	}
}

// TestTick_RejectedTickWritesNoReceipt pins the boundary: a
// non-monotonic tick fails before any write, so no receipt appears for
// a tick that did not run.
func TestTick_RejectedTickWritesNoReceipt(t *testing.T) {
	_, s, idx := mopen(t)
	if _, err := Consolidate(s, idx, 0, tickWall); err != nil {
		t.Fatalf("tick 0: %v", err)
	}
	if _, err := Consolidate(s, idx, 0, tickWall); err == nil {
		t.Fatal("re-running tick 0 must fail")
	}
	rs, err := s.LastReceipts(0)
	if err != nil || len(rs) != 1 || rs[0].Tick != 0 {
		t.Fatalf("rejected tick must not write a receipt: %+v err=%v", rs, err)
	}
}

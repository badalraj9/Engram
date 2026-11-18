package processing

import (
	"math"
	"testing"

	"engram/internal/config"
	"engram/internal/rpc"
)

// TestTrustWeight_MirrorsConfig pins the mirror: TrustWeight's
// defaults must equal config.Default's weights exactly. Two sources
// for one tuning is driftable — this test breaks loudly on drift
// instead of silently mis-ranking. (Test-only import; prod code
// takes injected weights via query Spec.)
func TestTrustWeight_MirrorsConfig(t *testing.T) {
	d := config.Default()
	if TrustWeight(rpc.ACLLow) != d.TrustLow ||
		TrustWeight(rpc.ACLUser) != d.TrustUser ||
		TrustWeight(rpc.ACLSystem) != d.TrustSystem {
		t.Fatalf("TrustWeight %v/%v/%v vs config %v/%v/%v",
			TrustWeight(rpc.ACLLow), TrustWeight(rpc.ACLUser), TrustWeight(rpc.ACLSystem),
			d.TrustLow, d.TrustUser, d.TrustSystem)
	}
}

// TestRanker_FR6_Curve pins the specified shape: linear in hits,
// monotonic in R, ordered by trust tier, log-dampened in corr.
func TestRanker_FR6_Curve(t *testing.T) {
	base := RankScore(2, 1.0, 1.0, 0, RankBeta)
	if base != 2.0 {
		t.Fatalf("hits must scale linearly, got %v", base)
	}
	if got := RankScore(2, 0.25, 1.0, 0, RankBeta); got >= base {
		t.Fatalf("lower R must score lower, got %v vs %v", got, base)
	}
	if got := RankScore(2, 1.0, TrustWeight(rpc.ACLSystem), 0, RankBeta); got <= base {
		t.Fatalf("system trust must outscore user, got %v vs %v", got, base)
	}
	c1 := RankScore(2, 1.0, 1.0, 1, RankBeta)
	c2 := RankScore(2, 1.0, 1.0, 2, RankBeta)
	c7 := RankScore(2, 1.0, 1.0, 7, RankBeta)
	if !(c1 > base && c2 > c1 && c7 > c2 && c2-c1 < c1-base) {
		t.Fatalf("corr must boost with diminishing marginal returns: base=%v c1=%v c2=%v c7=%v", base, c1, c2, c7)
	}
	want := 2.0 * 1.0 * 1.0 * (1 + math.Log(8))
	if math.Abs(c7-want) > 1e-9 {
		t.Fatalf("exact formula mismatch: got %v want %v", c7, want)
	}
}

// TestRanker_FR6_Guards proves fail-closed inputs: zero hits,
// unknown tier, NaN trust, corrupt beta.
func TestRanker_FR6_Guards(t *testing.T) {
	if got := RankScore(0, 1.0, 1.0, 5, RankBeta); got != 0 {
		t.Fatalf("zero hits must score 0, got %v", got)
	}
	if TrustWeight(rpc.AclTier("bogus")) != 0 {
		t.Fatal("unknown tier must weigh 0")
	}
	if got := RankScore(2, 1.0, math.NaN(), 0, RankBeta); got != 0 {
		t.Fatalf("NaN trust must score 0, got %v", got)
	}
	if got := RankScore(2, 1.0, 1.0, 0, math.NaN()); got != 2.0 {
		t.Fatalf("NaN beta must fall back to RankBeta, got %v", got)
	}
	if got := RankScore(2, 1.0, 1.0, -3, RankBeta); got != 2.0 {
		t.Fatalf("negative corr must clamp to 0, got %v", got)
	}
}

// TestRetrievability_Monotonic pins decay direction and strength lift.
func TestRetrievability_Monotonic(t *testing.T) {
	if got := Retrievability(100, 100, 0); got != 1.0 {
		t.Fatalf("fresh record must retrieve at 1, got %v", got)
	}
	fresh, old := Retrievability(100, 90, 0), Retrievability(100, 0, 0)
	if !(fresh > old && old > 0) {
		t.Fatalf("decay must be monotonic and positive: %v vs %v", fresh, old)
	}
	if got := Retrievability(100, 0, 3); got <= old {
		t.Fatalf("strength must lift retrievability, got %v vs %v", got, old)
	}
	if got := Retrievability(50, 100, 0); got != 1.0 {
		t.Fatalf("future txn must clamp fresh, got %v", got)
	}
}

// TestDedup_FR6_PerSubject pins one-record-per-entity and order.
func TestDedup_FR6_PerSubject(t *testing.T) {
	in := []Scored{
		{Record: grec("lo", "Pump", "runs", "yes", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 1, nil), Hits: 1, Score: 0.5},
		{Record: grec("hi", "pump", "runs", "no", 1, 2, "s", "s2", rpc.ACLUser, rpc.StatusActive, 2, nil), Hits: 2, Score: 0.9},
		{Record: grec("other", "valve", "runs", "yes", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 3, nil), Hits: 1, Score: 0.7},
	}
	got := DedupBySubject(in)
	if len(got) != 2 || got[0].Record.ID != "hi" || got[1].Record.ID != "other" {
		t.Fatalf("want [hi other] ordered, got %v", got)
	}
	if len(in) != 3 {
		t.Fatal("input must not be mutated")
	}
}

// TestDedup_LossesPartition pins DedupBySubjectLosses: kept and
// dropped partition the input exactly (SPEC §4.3 — the funnel's
// selection row must account for every eligible record), and the
// kept half is byte-identical to DedupBySubject (one implementation).
func TestDedup_LossesPartition(t *testing.T) {
	in := []Scored{
		{Record: grec("a1", "acme", "employs", "bob", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 1, nil), Hits: 1, Score: 0.9},
		{Record: grec("a2", "Acme", "owns", "valve", 1, 2, "s", "s2", rpc.ACLUser, rpc.StatusBoth, 2, nil), Hits: 2, Score: 0.4},
		{Record: grec("b1", "globex", "employs", "ann", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 3, nil), Hits: 1, Score: 0.6},
	}
	kept, dropped := DedupBySubjectLosses(in)
	direct := DedupBySubject(in)
	if len(kept) != len(direct) {
		t.Fatalf("kept %v vs DedupBySubject %v", kept, direct)
	}
	for i := range kept {
		if kept[i].Record.ID != direct[i].Record.ID || kept[i].Score != direct[i].Score {
			t.Fatalf("kept %v drifted from DedupBySubject %v", kept, direct)
		}
	}
	if len(kept)+len(dropped) != len(in) {
		t.Fatalf("partition size: kept=%d dropped=%d in=%d", len(kept), len(dropped), len(in))
	}
	seen := map[string]int{}
	for _, s := range kept {
		seen[s.Record.ID]++
	}
	for _, s := range dropped {
		seen[s.Record.ID]++
	}
	for _, s := range in {
		if seen[s.Record.ID] != 1 {
			t.Fatalf("record %q appears %d times across kept+dropped", s.Record.ID, seen[s.Record.ID])
		}
	}
	if len(dropped) != 1 || dropped[0].Record.ID != "a2" {
		t.Fatalf("want [a2] dropped, got %v", dropped)
	}
}

// TestDedup_ThresholdOrderCommutes pins the §7.4 Option B proof on the
// data, not just in prose: threshold-then-dedup and dedup-then-
// threshold return the same records for every threshold. This is why
// the funnel may relabel the order without changing recall output.
func TestDedup_ThresholdOrderCommutes(t *testing.T) {
	in := []Scored{
		{Record: grec("a-hi", "aa", "p", "o", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 1, nil), Hits: 2, Score: 0.9},
		{Record: grec("a-lo", "aa", "q", "o", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 2, nil), Hits: 1, Score: 0.3},
		{Record: grec("b-lo", "bb", "p", "o", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 3, nil), Hits: 1, Score: 0.4},
		{Record: grec("b-lo2", "bb", "q", "o", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 4, nil), Hits: 1, Score: 0.2},
		{Record: grec("c", "cc", "p", "o", 1, 2, "s", "s1", rpc.ACLUser, rpc.StatusActive, 5, nil), Hits: 1, Score: 0.7},
	}
	for _, th := range []float64{0, 0.35, 0.5, 0.9, 0.95} {
		oldOrder, oldAbstain := ApplyThreshold(DedupBySubject(in), th)
		passing, newAbstain := ApplyThreshold(in, th)
		newOrder, _ := DedupBySubjectLosses(passing)
		if oldAbstain != newAbstain {
			t.Fatalf("threshold %v: abstain drift old=%v new=%v", th, oldAbstain, newAbstain)
		}
		if len(oldOrder) != len(newOrder) {
			t.Fatalf("threshold %v: old=%v new=%v", th, oldOrder, newOrder)
		}
		for i := range oldOrder {
			if oldOrder[i].Record.ID != newOrder[i].Record.ID || oldOrder[i].Score != newOrder[i].Score {
				t.Fatalf("threshold %v: order drift old=%v new=%v", th, oldOrder, newOrder)
			}
		}
	}
}

package daemon

// Operator channel end-to-end: a real daemon, a real op socket, the
// real client. These tests pin what the CLI and panel will actually
// see — funnel sums, all-tier history, receipts of a real tick, and
// the exact wire field set of every published shape
// (docs/OP-CHANNEL-SPEC.md §3-§4).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"engram/internal/config"
	"engram/internal/intake"
	"engram/internal/operator"
	"engram/internal/query"
	"engram/internal/rpc"
	"engram/internal/version"
)

func opInput(sub, pred, obj, src, ses string, acl rpc.AclTier) rpc.InputRecord {
	return rpc.InputRecord{
		Subject: sub, Predicate: pred, Object: obj,
		ValidTime:  rpc.Interval{From: 0, To: 1 << 62},
		Provenance: rpc.Provenance{Source: src, Session: ses},
		ACL:        acl, BaseConfidence: 0.5, Payload: map[string]string{},
	}
}

type opHarness struct {
	d   *Daemon
	c   *operator.Client
	cfg config.Config
}

func openOperator(t *testing.T) *opHarness {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir() + "/data"
	cfg.RateLimitPerSec = 100000
	cfg.OpUDSPath = t.TempDir() + "/op.sock"
	d, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := d.ServeOperator(cfg.OpUDSPath)
	if err != nil {
		d.Close()
		t.Fatal(err)
	}
	c, err := operator.Dial(cfg.OpUDSPath)
	if err != nil {
		srv.Stop()
		d.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); srv.Stop(); d.Close() })
	return &opHarness{d: d, c: c, cfg: cfg}
}

func (h *opHarness) emit(t *testing.T, in rpc.InputRecord) string {
	t.Helper()
	res, err := h.d.emitter.Emit(in)
	if err != nil {
		t.Fatalf("emit %s|%s: %v", in.Subject, in.Predicate, err)
	}
	return res.ID
}

// TestOperator_Explain pins the full funnel over the socket: the sum
// identity survives the wire, rows name their records, and the ACL
// split exposes the pre-filter denominator (SPEC §4.5).
func TestOperator_Explain(t *testing.T) {
	h := openOperator(t)
	h.emit(t, opInput("kx7q", "runs", "yes", "s", "s1", rpc.ACLUser))
	h.emit(t, opInput("kx7q", "runs dry", "no", "s", "s1", rpc.ACLUser))
	hidden := opInput("nv3s", "runs", "yes", "ops", "s0", rpc.ACLUser)
	hidden.ACL = rpc.ACLSystem
	h.emit(t, hidden)
	stale := opInput("wh9d", "runs", "yes", "s", "s1", rpc.ACLUser)
	stale.ValidTime = rpc.Interval{
		From: time.Now().Add(-2 * time.Hour).UnixNano(),
		To:   time.Now().Add(-time.Hour).UnixNano(),
	}
	h.emit(t, stale)

	resp, err := h.c.Explain(context.Background(), operator.ExplainReq{
		Terms: []string{"runs"}, CallerTier: "user", Budget: 5,
	})
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	f := resp.Funnel
	if !f.SumOK {
		t.Fatalf("sum_ok must be true: %+v", f)
	}
	if f.EligibilityTotal+f.SelectionTotal+f.Returned != f.Candidates {
		t.Fatalf("sum identity over the wire: %+v", f)
	}
	if f.Candidates != 4 || f.EligibilityTotal != 2 || f.Eligibility["tier"] != 1 || f.Eligibility["expired"] != 1 {
		t.Fatalf("pool rows: %+v", f)
	}
	if f.Eligible != 2 || f.SelectionTotal != 1 || f.Selection["outranked"] != 1 || f.Returned != 1 {
		t.Fatalf("selection rows: %+v", f)
	}
	if f.ACL.CandidatesByTier[string(rpc.ACLSystem)] != 1 || f.ACL.RejectedTier != 1 {
		t.Fatalf("acl split: %+v", f.ACL)
	}
	if len(resp.Records) != 1 || len(resp.Scores) != 1 || len(resp.Confidences) != 1 {
		t.Fatalf("returned shape: %+v", resp)
	}
	// Every rejected record appears once, with its code.
	seen := map[string]string{}
	for _, r := range resp.Reasons {
		if _, dup := seen[r.ID]; dup {
			t.Fatalf("duplicate reason for %q", r.ID)
		}
		seen[r.ID] = r.Code
	}
	if len(seen) != 3 {
		t.Fatalf("want three reasons (tier, expired, outranked), got %+v", resp.Reasons)
	}
	for _, code := range seen {
		switch code {
		case "tier", "expired", "outranked":
		default:
			t.Fatalf("unexpected reason code %q in %+v", code, resp.Reasons)
		}
	}
}

// TestOperator_Status pins per-status counts, the used/reserved split
// and holder identity (SPEC §3.2). Quarantined is counted separately
// from status, because a staged record still has one.
func TestOperator_Status(t *testing.T) {
	h := openOperator(t)
	h.emit(t, opInput("kx7q", "runs", "yes", "s", "s1", rpc.ACLUser))
	sys := opInput("nv3s", "runs", "yes", "ops", "s0", rpc.ACLUser)
	sys.ACL = rpc.ACLSystem
	h.emit(t, sys)
	low := opInput("pt4r", "runs", "yes", "low-src", "s9", rpc.ACLUser)
	low.ACL = rpc.ACLLow
	h.emit(t, low)
	// A correction closes the old version and appends a new one: the
	// closed version is history and must not count as a second row.
	if _, _, err := h.d.emitter.Correct(
		intake.CorrectHint{Subject: "kx7q", Predicate: "runs", Object: "yes"},
		opInput("kx7q", "runs", "maybe", "s", "s2", rpc.ACLUser),
	); err != nil {
		t.Fatalf("correct: %v", err)
	}

	st, err := h.c.Status(context.Background(), operator.StatusReq{})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.Counts["active"] != 2 || st.Counts["quarantined"] != 1 {
		t.Fatalf("counts: %+v", st.Counts)
	}
	for _, k := range []string{"scheduled", "tombstoned", "disputed"} {
		if st.Counts[k] != 0 {
			t.Fatalf("count %q must be 0, got %+v", k, st.Counts)
		}
	}
	if st.Bytes.Used < 0 || st.Bytes.Reserved <= 0 {
		t.Fatalf("footprint must be measured, got %+v", st.Bytes)
	}
	if st.Bytes.Reserved < st.Bytes.Used {
		t.Fatalf("reserved (%d) must not be below used (%d)", st.Bytes.Reserved, st.Bytes.Used)
	}
	if st.Tick.Last != -1 || st.Tick.AgeMS != -1 {
		t.Fatalf("fresh store must report no tick: %+v", st.Tick)
	}
	if st.Holder.PID != os.Getpid() || st.Holder.Socket != h.cfg.UDSPath {
		t.Fatalf("holder identity: %+v (want pid %d socket %s)", st.Holder, os.Getpid(), h.cfg.UDSPath)
	}
	// SPEC §3.2 amendment: the status holder carries the serving
	// binary's own build identity, not a client-supplied one.
	if b := version.Get(); st.Holder.Version != b.Version ||
		st.Holder.Commit != b.Commit || st.Holder.Date != b.Date {
		t.Fatalf("holder build = %+v, want %+v", st.Holder, b)
	}
}

// TestOperator_TickDryRunAndReceipts pins the dry-run/receipt pair:
// the preview names the victim before the tick, the receipt names what
// the tick actually closed, and the tick's age becomes readable.
func TestOperator_TickDryRunAndReceipts(t *testing.T) {
	h := openOperator(t)
	stale := opInput("wh9d", "runs", "yes", "s", "s1", rpc.ACLUser)
	stale.ValidTime = rpc.Interval{
		From: time.Now().Add(-2 * time.Hour).UnixNano(),
		To:   time.Now().Add(-time.Hour).UnixNano(),
	}
	oldID := h.emit(t, stale)

	pre, err := h.c.TickDryRun(context.Background(), operator.TickDryRunReq{})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	found := false
	for _, id := range pre.ExpiredIDs {
		if id == oldID {
			found = true
		}
	}
	if !found {
		t.Fatalf("dry run must name %q, got %+v", oldID, pre.ExpiredIDs)
	}

	if _, _, _, _, err := h.d.ports().Consolidate(0); err != nil {
		t.Fatalf("tick: %v", err)
	}
	rs, err := h.c.Receipts(context.Background(), operator.ReceiptsReq{Limit: 1})
	if err != nil {
		t.Fatalf("receipts: %v", err)
	}
	if len(rs.Receipts) != 1 || rs.Receipts[0].Tick != 0 {
		t.Fatalf("want tick 0 receipt, got %+v", rs.Receipts)
	}
	if len(rs.Receipts[0].Closed) != 1 || rs.Receipts[0].Closed[0] != oldID {
		t.Fatalf("receipt must name the closed version: %+v", rs.Receipts[0])
	}

	st, err := h.c.Status(context.Background(), operator.StatusReq{})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.Tick.Last != 0 || st.Tick.AgeMS < 0 {
		t.Fatalf("tick state after a real tick: %+v", st.Tick)
	}
	if st.Counts["tombstoned"] != 1 || st.Counts["active"] != 0 {
		t.Fatalf("expiry must move the row to tombstoned: %+v", st.Counts)
	}
}

// TestOperator_HistoryAllTier pins SPEC §3.4 against the v1 wire's
// documented narrowing: as_of over gRPC serves low-tier history, the
// operator lane serves every tier.
func TestOperator_HistoryAllTier(t *testing.T) {
	h := openOperator(t)
	sys := opInput("hx9k", "owns", "vault", "ops", "s0", rpc.ACLUser)
	sys.ACL = rpc.ACLSystem
	sys.ValidTime = rpc.Interval{From: 1_000, To: 1 << 62}
	id := h.emit(t, sys)
	now := time.Now().UnixNano()

	resp, err := h.c.History(context.Background(), operator.HistoryReq{
		Subject: "hx9k", Predicate: "owns", Axis: "valid", T: now,
	})
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(resp.Records) != 1 || resp.Records[0].ID != id || resp.Records[0].ACL != string(rpc.ACLSystem) {
		t.Fatalf("all-tier history must include the system record: %+v", resp.Records)
	}

	// The contrast: the v1 read path (low caller) cannot see it.
	low, err := query.AsOf(h.d.store, "hx9k", "owns", now, rpc.AxisValid, rpc.ACLLow)
	if err != nil {
		t.Fatalf("as_of: %v", err)
	}
	if len(low) != 0 {
		t.Fatalf("low-tier as_of must not see the system record: %+v", low)
	}
}

// TestOperator_RejectsBadParams pins fail-loud parameter checks: every
// unusable parameter is invalid_param, never a defaulted guess.
func TestOperator_RejectsBadParams(t *testing.T) {
	h := openOperator(t)
	ctx := context.Background()
	cases := []struct {
		name string
		call func() error
	}{
		{"no caller", func() error {
			_, err := h.c.Explain(ctx, operator.ExplainReq{Subject: "a", Budget: 5})
			return err
		}},
		{"unknown caller", func() error {
			_, err := h.c.Explain(ctx, operator.ExplainReq{Subject: "a", CallerTier: "root", Budget: 5})
			return err
		}},
		{"zero budget", func() error {
			_, err := h.c.Explain(ctx, operator.ExplainReq{Subject: "a", CallerTier: "user"})
			return err
		}},
		{"bad axis", func() error {
			_, err := h.c.History(ctx, operator.HistoryReq{Subject: "a", Predicate: "b", Axis: "wall", T: 1})
			return err
		}},
		{"blank subject", func() error {
			_, err := h.c.History(ctx, operator.HistoryReq{Predicate: "b", Axis: "valid", T: 1})
			return err
		}},
	}
	for _, c := range cases {
		err := c.call()
		var ce *operator.CodedError
		if !errors.As(err, &ce) || ce.Code != operator.CodeInvalidParam {
			t.Fatalf("%s: want invalid_param, got %v", c.name, err)
		}
	}
}

// TestOperator_ConcurrentReadsUnderWrites pins the daemon lock
// discipline: explains run while emits mutate the serving index, and
// every funnel still sums. Run with -race for the real proof.
func TestOperator_ConcurrentReadsUnderWrites(t *testing.T) {
	h := openOperator(t)
	for i := 0; i < 5; i++ {
		h.emit(t, opInput("seed", "runs", "yes", "s", "s1", rpc.ACLUser))
	}
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 25; i++ {
			sub := fmt.Sprintf("c%04x", i*7919)
			if _, _, _, err := h.d.ports().Emit(opInput(sub, "runs", "yes", "s", "s1", rpc.ACLUser)); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 25; i++ {
			resp, err := h.c.Explain(ctx, operator.ExplainReq{
				Terms: []string{"runs"}, CallerTier: "user", Budget: 3,
			})
			if err != nil {
				errs <- err
				return
			}
			if !resp.Funnel.SumOK {
				errs <- errors.New("funnel did not sum under concurrent writes")
				return
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

// TestOperator_WireFields pins every published shape's JSON field set
// (SPEC §3). A field added, renamed or dropped without a SPEC change
// fails here.
func TestOperator_WireFields(t *testing.T) {
	keys := func(v any) []string {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %T: %v", v, err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal %T: %v", v, err)
		}
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	check := func(name string, v any, want ...string) {
		t.Helper()
		sort.Strings(want)
		got := keys(v)
		if len(got) != len(want) {
			t.Fatalf("%s fields = %v, want %v", name, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s fields = %v, want %v", name, got, want)
			}
		}
	}

	check("explain", operator.ExplainResp{},
		"funnel", "reasons", "records")
	check("funnel", operator.Funnel{},
		"candidates", "acl", "eligibility", "eligibility_total", "eligible",
		"selection", "selection_total", "returned", "abstained", "sum_ok")
	check("acl", operator.ACLSplit{},
		"candidates_by_tier", "rejected_tier")
	check("reason", operator.Reason{
		ID: "r", Code: "outranked", Raw: "x", Score: 0.5, Hits: 2, LostTo: "w",
	}, "id", "code", "raw", "score", "hits", "lost_to")
	check("record", operator.RecordView{
		ID: "r", Subject: "s", Predicate: "p", Object: "o",
		ACL: "user", Status: "ACTIVE", Type: "EPISODIC", BaseConfidence: 0.5,
		ValidFrom: 1, ValidTo: 2, TxnFrom: 3, TxnTo: 4, Source: "s", Session: "x",
		Payload: map[string]string{"k": "v"},
	}, "id", "subject", "predicate", "object", "acl", "status", "type",
		"base_confidence", "valid_from", "valid_to", "txn_from", "txn_to",
		"source", "session", "payload")
	check("status", operator.StatusResp{},
		"counts", "bytes", "tick", "holder")
	check("bytes", operator.Bytes{}, "used", "reserved")
	check("tick", operator.TickInfo{}, "last", "age_ms")
	check("holder", operator.HolderInfo{}, "pid", "socket",
		"version", "commit", "date")
	check("receipts", operator.Receipt{
		Tick: 1, AtUnixMS: 2, Closed: []string{"a"}, Synthesized: []string{"b"},
		Counts: map[string]int{"expired": 1},
	}, "tick", "at_unix_ms", "closed", "synthesized", "counts")
	check("receipts_resp", operator.ReceiptsResp{}, "receipts")
	check("history", operator.HistoryResp{}, "records")
	check("tick_dry_run", operator.TickDryRunResp{},
		"expired_ids", "activated_ids", "retired_ids", "calibrated",
		"abstain_threshold", "evict_threshold")
}

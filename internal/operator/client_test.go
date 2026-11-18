package operator

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// TestClient_AllFive pins the client against a live socket: every
// read method round-trips a typed result.
func TestClient_AllFive(t *testing.T) {
	path := startServer(t, newFake())
	c, err := Dial(path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ex, err := c.Explain(ctx, ExplainReq{Subject: "pump", CallerTier: "user"})
	if err != nil || ex.Funnel.Candidates != 7 {
		t.Fatalf("explain: %v %+v", err, ex)
	}
	st, err := c.Status(ctx, StatusReq{})
	if err != nil || st.Counts["active"] != 3 {
		t.Fatalf("status: %v %+v", err, st)
	}
	rc, err := c.Receipts(ctx, ReceiptsReq{Limit: 5})
	if err != nil || len(rc.Receipts) != 1 || rc.Receipts[0].Tick != 4 {
		t.Fatalf("receipts: %v %+v", err, rc)
	}
	hi, err := c.History(ctx, HistoryReq{Subject: "s", Predicate: "p", Axis: "valid", T: 1})
	if err != nil || len(hi.Records) != 1 || hi.Records[0].ID != "h1" {
		t.Fatalf("history: %v %+v", err, hi)
	}
	dr, err := c.TickDryRun(ctx, TickDryRunReq{})
	if err != nil || len(dr.ExpiredIDs) != 1 || !dr.Calibrated {
		t.Fatalf("dry run: %v %+v", err, dr)
	}
}

// TestClient_ServerErrorCode pins code propagation: a provider
// refusal reaches the caller as a coded error, not a string.
func TestClient_ServerErrorCode(t *testing.T) {
	p := newFake()
	p.err = E(CodeInvalidParam, "budget must be positive")
	path := startServer(t, p)
	c, err := Dial(path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = c.Explain(ctx, ExplainReq{Subject: "x", CallerTier: "user", Budget: -1})
	if err == nil {
		t.Fatal("expected an error")
	}
	if CodeOf(err) != CodeInvalidParam {
		t.Fatalf("code = %q, want %q (err %v)", CodeOf(err), CodeInvalidParam, err)
	}
	var ce *CodedError
	if !errors.As(err, &ce) || ce.Message != "budget must be positive" {
		t.Fatalf("message must be bare: %v", err)
	}
}

// TestClient_Timeout pins the deadline path: a slow provider cannot
// hold the CLI past its context deadline.
func TestClient_Timeout(t *testing.T) {
	p := newFake()
	p.delay = 300 * time.Millisecond
	path := startServer(t, p)
	c, err := Dial(path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = c.Status(ctx, StatusReq{})
	if err == nil {
		t.Fatal("expected a timeout")
	}
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("want a net timeout, got %v", err)
	}
}

// TestClient_DialMissing pins the missing-socket error: the caller
// can name the path it tried.
func TestClient_DialMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.sock")
	if _, err := Dial(path); err == nil {
		t.Fatal("dialing an absent socket must fail")
	}
}

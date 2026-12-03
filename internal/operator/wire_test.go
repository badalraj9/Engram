package operator

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

// TestWire_EnvelopeRoundTrip pins the request/response shape: op, id,
// method, params survive a marshal/unmarshal cycle unchanged.
func TestWire_EnvelopeRoundTrip(t *testing.T) {
	raw, err := json.Marshal(Request{Op: Version, ID: "c1", Method: MethodExplain,
		Params: json.RawMessage(`{"caller_tier":"user"}`)})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Request
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Op != Version || back.ID != "c1" || back.Method != MethodExplain {
		t.Fatalf("round trip lost fields: %+v", back)
	}
	var params ExplainReq
	if err := json.Unmarshal(back.Params, &params); err != nil || params.CallerTier != "user" {
		t.Fatalf("params: %v %+v", err, params)
	}
}

// TestWire_ErrorCodes pins the stable code set: five distinct,
// non-empty codes (SPEC §2).
func TestWire_ErrorCodes(t *testing.T) {
	codes := []string{CodeInvalidRequest, CodeUnknownMethod, CodeInvalidParam, CodeNotFound, CodeInternal}
	seen := map[string]bool{}
	for _, c := range codes {
		if c == "" || seen[c] {
			t.Fatalf("empty or duplicate code %q", c)
		}
		seen[c] = true
	}
	if CodeOf(ErrPlain{}) != CodeInternal {
		t.Fatal("unknown Go error must map to internal, never leak its string as a code")
	}
	if CodeOf(E(CodeNotFound, "x")) != CodeNotFound {
		t.Fatal("coded error must keep its code")
	}
}

type ErrPlain struct{}

func (ErrPlain) Error() string { return "boom" }

// TestWire_ExactlyFiveReadMethods pins the read-only surface by
// behaviour: every read method dispatches, every mutating verb the
// system has is refused as unknown_method.
func TestWire_ExactlyFiveReadMethods(t *testing.T) {
	p := &fakeProvider{}
	reads := []string{MethodExplain, MethodStatus, MethodReceipts, MethodHistory, MethodTickDryRun}
	for _, m := range reads {
		resp := handle(context.Background(), p, mustJSON(t, Request{Op: Version, ID: "r", Method: m}))
		if !resp.OK {
			t.Fatalf("read method %q refused: %+v", m, resp.Error)
		}
	}
	for _, m := range []string{"tick", "resolve", "remember", "correct", "attest", "consolidate", ""} {
		resp := handle(context.Background(), p, mustJSON(t, Request{Op: Version, ID: "w", Method: m}))
		if resp.OK || resp.Error == nil || resp.Error.Code != CodeUnknownMethod {
			t.Fatalf("mutating/unknown method %q must be unknown_method, got %+v", m, resp)
		}
	}
}

// TestWire_MalformedAndVersion pins the fail-closed envelope.
func TestWire_MalformedAndVersion(t *testing.T) {
	p := &fakeProvider{}
	resp := handle(context.Background(), p, []byte("{not json"))
	if resp.OK || resp.Error.Code != CodeInvalidRequest {
		t.Fatalf("malformed JSON: %+v", resp)
	}
	resp = handle(context.Background(), p, []byte(""))
	if resp.OK || resp.Error.Code != CodeInvalidRequest {
		t.Fatalf("empty line: %+v", resp)
	}
	resp = handle(context.Background(), p, mustJSON(t, Request{Op: "v2", ID: "x", Method: MethodStatus}))
	if resp.OK || resp.Error.Code != CodeInvalidRequest || resp.ID != "x" {
		t.Fatalf("version mismatch must fail closed and echo id: %+v", resp)
	}
}

// TestWire_OverlongLine pins MaxLine: an overlong request is answered
// once with invalid_request and the connection closes.
func TestWire_OverlongLine(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	go serveConn(server, &fakeProvider{})

	go func() {
		_, _ = client.Write([]byte(strings.Repeat("x", MaxLine+64) + "\n"))
	}()
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 4096)
	n, err := client.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(buf[:n], &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.OK || resp.Error == nil || resp.Error.Code != CodeInvalidRequest {
		t.Fatalf("overlong line must be invalid_request, got %+v", resp)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

package operator

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// fakeProvider is the transport test double: distinctive values so a
// test can prove which provider method the wire reached.
type fakeProvider struct {
	err      error
	delay    time.Duration
	explain  ExplainResp
	status   StatusResp
	receipts ReceiptsResp
	history  HistoryResp
	dry      TickDryRunResp
}

func newFake() *fakeProvider {
	return &fakeProvider{
		explain:  ExplainResp{Funnel: Funnel{Candidates: 7, EligibilityTotal: 5, SelectionTotal: 1, Returned: 1, SumOK: true}},
		status:   StatusResp{Counts: map[string]int{"active": 3, "disputed": 1}},
		receipts: ReceiptsResp{Receipts: []Receipt{{Tick: 4, Closed: []string{"r1"}}}},
		history:  HistoryResp{Records: []RecordView{{ID: "h1", Subject: "s"}}},
		dry:      TickDryRunResp{ExpiredIDs: []string{"e1"}, Calibrated: true},
	}
}

func (f *fakeProvider) wait(ctx context.Context) error {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return f.err
}

func (f *fakeProvider) Explain(ctx context.Context, _ ExplainReq) (ExplainResp, error) {
	if err := f.wait(ctx); err != nil {
		return ExplainResp{}, err
	}
	return f.explain, nil
}

func (f *fakeProvider) Status(ctx context.Context, _ StatusReq) (StatusResp, error) {
	if err := f.wait(ctx); err != nil {
		return StatusResp{}, err
	}
	return f.status, nil
}

func (f *fakeProvider) Receipts(ctx context.Context, _ ReceiptsReq) (ReceiptsResp, error) {
	if err := f.wait(ctx); err != nil {
		return ReceiptsResp{}, err
	}
	return f.receipts, nil
}

func (f *fakeProvider) History(ctx context.Context, _ HistoryReq) (HistoryResp, error) {
	if err := f.wait(ctx); err != nil {
		return HistoryResp{}, err
	}
	return f.history, nil
}

func (f *fakeProvider) TickDryRun(ctx context.Context, _ TickDryRunReq) (TickDryRunResp, error) {
	if err := f.wait(ctx); err != nil {
		return TickDryRunResp{}, err
	}
	return f.dry, nil
}

// startServer binds a temp UDS and serves the fake provider until
// cleanup. Returns the socket path.
func startServer(t *testing.T, p Provider) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "op.sock")
	l, err := Listen(path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		_ = Serve(l, p)
		close(done)
	}()
	t.Cleanup(func() {
		_ = l.Close()
		<-done
	})
	return path
}

func readLine(t *testing.T, r *bufio.Reader) Response {
	t.Helper()
	buf, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read line: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(buf, &resp); err != nil {
		t.Fatalf("decode line: %v", err)
	}
	return resp
}

// TestServe_OneRequestOneLine pins the framing: one line in, one line
// out, id echoed.
func TestServe_OneRequestOneLine(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	go serveConn(server, newFake())
	r := bufio.NewReader(client)
	if _, err := client.Write(append(mustJSON(t, Request{Op: Version, ID: "a", Method: MethodExplain}), '\n')); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := readLine(t, r)
	if !resp.OK || resp.ID != "a" || resp.Op != Version {
		t.Fatalf("bad response: %+v", resp)
	}
	var out ExplainResp
	b, _ := json.Marshal(resp.Result)
	if err := json.Unmarshal(b, &out); err != nil || out.Funnel.Candidates != 7 {
		t.Fatalf("result: %v %+v", err, out)
	}
}

// TestServe_Sequential pins ordered answers on one connection.
func TestServe_Sequential(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	go serveConn(server, newFake())
	r := bufio.NewReader(client)
	for i, m := range []string{MethodStatus, MethodReceipts, MethodTickDryRun} {
		id := string(rune('a' + i))
		if _, err := client.Write(append(mustJSON(t, Request{Op: Version, ID: id, Method: m}), '\n')); err != nil {
			t.Fatalf("write %s: %v", m, err)
		}
		resp := readLine(t, r)
		if !resp.OK || resp.ID != id {
			t.Fatalf("%s: %+v", m, resp)
		}
	}
}

// TestServe_ProviderErrorMapsCode pins the error mapping: the client
// sees the provider's stable code and the bare message.
func TestServe_ProviderErrorMapsCode(t *testing.T) {
	p := newFake()
	p.err = E(CodeNotFound, "no such record")
	server, client := net.Pipe()
	defer client.Close()
	go serveConn(server, p)
	if _, err := client.Write(append(mustJSON(t, Request{Op: Version, ID: "e", Method: MethodStatus}), '\n')); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := readLine(t, bufio.NewReader(client))
	if resp.OK || resp.Error == nil || resp.Error.Code != CodeNotFound {
		t.Fatalf("error mapping: %+v", resp)
	}
	if resp.Error.Message != "no such record" {
		t.Fatalf("message must be bare, got %q", resp.Error.Message)
	}
}

// TestServe_InvalidParams pins param decoding failures: a wrongly
// typed param is invalid_param, never a provider call.
func TestServe_InvalidParams(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	go serveConn(server, newFake())
	req := Request{Op: Version, ID: "p", Method: MethodExplain, Params: json.RawMessage(`{"budget":"lots"}`)}
	if _, err := client.Write(append(mustJSON(t, req), '\n')); err != nil {
		t.Fatalf("write: %v", err)
	}
	resp := readLine(t, bufio.NewReader(client))
	if resp.OK || resp.Error == nil || resp.Error.Code != CodeInvalidParam {
		t.Fatalf("wrong-typed param must be invalid_param: %+v", resp)
	}
}

// TestServe_ConcurrentConns pins the accept loop: independent
// connections are served independently.
func TestServe_ConcurrentConns(t *testing.T) {
	path := startServer(t, newFake())
	const n = 8
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			c, err := Dial(path)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err = c.Status(ctx, StatusReq{})
			errs <- err
		}()
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent call: %v", err)
		}
	}
}

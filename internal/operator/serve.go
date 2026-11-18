package operator

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
)

// Listen binds the operator socket beside the gRPC one: remove a
// stale file, listen, chmod 0600 (the same envelope as
// internal/rpc/server.go Serve — local-only by construction, since a
// browser cannot dial a Unix socket).
func Listen(path string) (net.Listener, error) {
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// Serve accepts operator connections until the listener closes. One
// goroutine per connection; requests on one connection are answered
// in order, one response line each.
func Serve(l net.Listener, p Provider) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go serveConn(c, p)
	}
}

func serveConn(c net.Conn, p Provider) {
	defer c.Close()
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 4096), MaxLine)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		writeResponse(c, handle(context.Background(), p, line))
	}
	if err := sc.Err(); err != nil {
		// ErrTooLong (or a broken read): answer the one thing we can
		// still say, then close — the stream position is unknown.
		writeResponse(c, fail("", CodeInvalidRequest, "request line unreadable or over %d bytes", MaxLine))
	}
}

func writeResponse(c net.Conn, r Response) {
	b, err := json.Marshal(r)
	if err != nil {
		b, _ = json.Marshal(fail(r.ID, CodeInternal, "response encode failed"))
	}
	_, _ = c.Write(append(b, '\n'))
}

// handle parses one line and dispatches it. Id is echoed on every
// path, including failures, so a client can always correlate.
func handle(ctx context.Context, p Provider, line []byte) Response {
	if len(line) == 0 {
		return fail("", CodeInvalidRequest, "empty request line")
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		return fail("", CodeInvalidRequest, "malformed request JSON")
	}
	if req.Op != Version {
		return fail(req.ID, CodeInvalidRequest, "unsupported op %q (want %q)", req.Op, Version)
	}
	return dispatch(ctx, p, req)
}

// dispatch is the entire read surface. There is no write case and no
// default path that could reach one: an unknown method is refused
// before any provider call.
func dispatch(ctx context.Context, p Provider, req Request) Response {
	switch req.Method {
	case MethodExplain:
		var in ExplainReq
		if err := decodeParams(req.Params, &in); err != nil {
			return fail(req.ID, CodeInvalidParam, "explain params: %v", err)
		}
		out, err := p.Explain(ctx, in)
		if err != nil {
			return fromErr(req.ID, err)
		}
		return ok(req.ID, out)
	case MethodStatus:
		out, err := p.Status(ctx, StatusReq{})
		if err != nil {
			return fromErr(req.ID, err)
		}
		return ok(req.ID, out)
	case MethodReceipts:
		var in ReceiptsReq
		if err := decodeParams(req.Params, &in); err != nil {
			return fail(req.ID, CodeInvalidParam, "receipts params: %v", err)
		}
		out, err := p.Receipts(ctx, in)
		if err != nil {
			return fromErr(req.ID, err)
		}
		return ok(req.ID, out)
	case MethodHistory:
		var in HistoryReq
		if err := decodeParams(req.Params, &in); err != nil {
			return fail(req.ID, CodeInvalidParam, "history params: %v", err)
		}
		out, err := p.History(ctx, in)
		if err != nil {
			return fromErr(req.ID, err)
		}
		return ok(req.ID, out)
	case MethodTickDryRun:
		out, err := p.TickDryRun(ctx, TickDryRunReq{})
		if err != nil {
			return fromErr(req.ID, err)
		}
		return ok(req.ID, out)
	default:
		return fail(req.ID, CodeUnknownMethod, "unknown method %q", req.Method)
	}
}

func decodeParams(raw json.RawMessage, out any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func ok(id string, v any) Response {
	raw, err := json.Marshal(v)
	if err != nil {
		return fail(id, CodeInternal, "result encode failed")
	}
	return Response{Op: Version, ID: id, OK: true, Result: raw}
}

func fail(id, code, format string, args ...any) Response {
	return Response{
		Op:    Version,
		ID:    id,
		Error: &ErrorBody{Code: code, Message: fmt.Sprintf(format, args...)},
	}
}

func fromErr(id string, err error) Response {
	msg := err.Error()
	if ce, isCoded := err.(*CodedError); isCoded {
		msg = ce.Message
	}
	return fail(id, CodeOf(err), "%s", msg)
}

package operator

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"strconv"
	"sync"
	"time"
)

// Client is the CLI transport: one JSON line out, one in, correlated
// by ID. Calls on one client are serialized (mu) so a response can
// never be matched to the wrong request. Context deadline becomes the
// socket deadline; cancellation without a deadline is not observed
// (the process exit is the real cancel path for a local CLI).
type Client struct {
	conn net.Conn
	r    *bufio.Reader
	mu   sync.Mutex
	seq  uint64
}

// Dial connects to the operator socket. A missing socket is returned
// as-is — callers name the path they tried.
func Dial(path string) (*Client, error) {
	c, err := net.Dial("unix", path)
	if err != nil {
		return nil, err
	}
	return &Client{conn: c, r: bufio.NewReaderSize(c, 64<<10)}, nil
}

// Close releases the connection.
func (c *Client) Close() error { return c.conn.Close() }

// call performs one request/response round trip.
func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.conn.SetDeadline(dl)
		defer c.conn.SetDeadline(time.Time{})
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return E(CodeInvalidParam, "%s params: %v", method, err)
	}
	c.seq++
	id := strconv.FormatUint(c.seq, 10)
	line, err := json.Marshal(Request{Op: Version, ID: id, Method: method, Params: raw})
	if err != nil {
		return E(CodeInternal, "request encode: %v", err)
	}
	if _, err := c.conn.Write(append(line, '\n')); err != nil {
		return err
	}
	buf, err := c.r.ReadBytes('\n')
	if err != nil {
		return err
	}
	var resp Response
	if err := json.Unmarshal(buf, &resp); err != nil {
		return E(CodeInternal, "response decode: %v", err)
	}
	if resp.Op != Version {
		return E(CodeInternal, "response op %q, want %q", resp.Op, Version)
	}
	if resp.ID != id {
		return E(CodeInternal, "response id %q, want %q", resp.ID, id)
	}
	if !resp.OK {
		if resp.Error == nil {
			return E(CodeInternal, "failed response without error body")
		}
		return &CodedError{Code: resp.Error.Code, Message: resp.Error.Message}
	}
	if out != nil {
		if len(resp.Result) == 0 {
			return E(CodeInternal, "ok response without result")
		}
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return E(CodeInternal, "result decode: %v", err)
		}
	}
	return nil
}

// Explain returns the recall funnel plus the records recall would
// serve.
func (c *Client) Explain(ctx context.Context, req ExplainReq) (ExplainResp, error) {
	var out ExplainResp
	if err := c.call(ctx, MethodExplain, req, &out); err != nil {
		return ExplainResp{}, err
	}
	// SPEC 4.4: the sum check runs in the CLI and the panel, not only
	// on the server. A funnel that does not sum is never published -
	// not clamped, not shown "approximately".
	if !out.Funnel.SumOK {
		f := out.Funnel
		return ExplainResp{}, E(CodeInternal,
			"funnel sum mismatch: candidates=%d (eligibility_total %d + eligible %d), eligible=%d (selection_total %d + returned %d)",
			f.Candidates, f.EligibilityTotal, f.Eligible, f.Eligible, f.SelectionTotal, f.Returned)
	}
	return out, nil
}

// Status returns per-status counts, footprint, tick state and holder
// identity.
func (c *Client) Status(ctx context.Context, _ StatusReq) (StatusResp, error) {
	var out StatusResp
	err := c.call(ctx, MethodStatus, struct{}{}, &out)
	return out, err
}

// Receipts returns the newest txn-close receipts first.
func (c *Client) Receipts(ctx context.Context, req ReceiptsReq) (ReceiptsResp, error) {
	var out ReceiptsResp
	err := c.call(ctx, MethodReceipts, req, &out)
	return out, err
}

// History returns one bi-temporal point across all tiers.
func (c *Client) History(ctx context.Context, req HistoryReq) (HistoryResp, error) {
	var out HistoryResp
	err := c.call(ctx, MethodHistory, req, &out)
	return out, err
}

// TickDryRun returns what the next tick would collect. Zero writes.
func (c *Client) TickDryRun(ctx context.Context, _ TickDryRunReq) (TickDryRunResp, error) {
	var out TickDryRunResp
	err := c.call(ctx, MethodTickDryRun, struct{}{}, &out)
	return out, err
}

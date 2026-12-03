package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"engram/internal/operator"
	"engram/internal/rpc"
)

// runHistory serves one bi-temporal point across ALL tiers (SPEC 3.4):
// the gRPC as_of lane is low-tier only, so this is the operator's
// deeper view, not a duplicate of the MCP tool.
func runHistory(a *App, ctx context.Context, args []string) error {
	fs := a.flagset("history")
	axis := fs.String("axis", string(rpc.AxisValid), "valid|transaction")
	at := fs.String("at", "", "RFC3339 or unix-nanos (default now)")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return usagef("%v", err)
	}
	if err := a.afterFlags(); err != nil {
		return err
	}
	if len(pos) != 2 {
		return usagef("history needs <subject> <predicate>")
	}
	sub, pred := pos[0], pos[1]
	if strings.TrimSpace(sub) == "" || strings.TrimSpace(pred) == "" {
		return usagef("subject and predicate must be non-blank")
	}
	if *axis != string(rpc.AxisValid) && *axis != string(rpc.AxisTransaction) {
		return usagef("--axis must be valid or transaction")
	}
	t, err := parseAt(*at)
	if err != nil {
		return usagef("%v", err)
	}
	r, cctx, cancel, err := a.dialOperator(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	defer r.Close()
	resp, err := r.History(cctx, operator.HistoryReq{Subject: sub, Predicate: pred, Axis: *axis, T: t})
	if err != nil {
		return err
	}
	if a.JSON {
		return writeJSON(a.Stdout, resp)
	}
	if len(resp.Records) == 0 {
		fmt.Fprintln(a.Stdout, "no versions at that instant")
		return nil
	}
	for _, rec := range resp.Records {
		fmt.Fprintln(a.Stdout, historyLine(rec))
	}
	return nil
}

// historyLine keeps the shared row shape and appends both intervals:
// valid time is when the claim was true, transaction time is when
// Engram learned or closed it.
func historyLine(r operator.RecordView) string {
	return fmt.Sprintf("%s  valid [%s .. %s)  txn [%s .. %s)",
		recordLine(r), fmtNanos(r.ValidFrom), fmtNanos(r.ValidTo), fmtNanos(r.TxnFrom), fmtNanos(r.TxnTo))
}

// fmtNanos renders an instant; an open interval end is "open", never
// a bogus 2262 date.
func fmtNanos(n int64) string {
	if n == rpc.OpenEnd {
		return "open"
	}
	return time.Unix(0, n).UTC().Format(time.RFC3339)
}

// parseAt accepts unix-nanos or RFC3339 (default now), so scripts can
// pin an instant exactly while humans type a timestamp.
func parseAt(s string) (int64, error) {
	if strings.TrimSpace(s) == "" {
		return time.Now().UnixNano(), nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 0 {
			return 0, fmt.Errorf("--at must be >= 0")
		}
		return n, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0, fmt.Errorf("--at must be RFC3339 or unix-nanos")
	}
	return t.UnixNano(), nil
}

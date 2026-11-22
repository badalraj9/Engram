package cli

import (
	"context"
	"fmt"
	"time"

	"engram/internal/operator"
)

// doctorJSON is the composite --json shape: three reads, one object.
// Keys are pinned by test so a panel can consume the same document.
type doctorJSON struct {
	Status   operator.StatusResp     `json:"status"`
	Receipts operator.ReceiptsResp   `json:"receipts"`
	DryRun   operator.TickDryRunResp `json:"dry_run"`
}

// runDoctor is the Health screen in text: facts only - status,
// receipts and a zero-write dry run. No pass/fail verdict is invented
// here; thresholds are the owner's numbers, not the CLI's opinion.
func runDoctor(a *App, ctx context.Context, args []string) error {
	fs := a.flagset("doctor")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return usagef("%v", err)
	}
	if err := a.afterFlags(); err != nil {
		return err
	}
	if len(pos) != 0 {
		return usagef("doctor takes no arguments")
	}
	r, cctx, cancel, err := a.dialOperator(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	defer r.Close()
	st, err := r.Status(cctx, operator.StatusReq{})
	if err != nil {
		return err
	}
	rc, err := r.Receipts(cctx, operator.ReceiptsReq{Limit: 5})
	if err != nil {
		return err
	}
	dr, err := r.TickDryRun(cctx, operator.TickDryRunReq{})
	if err != nil {
		return err
	}
	if a.JSON {
		return writeJSON(a.Stdout, doctorJSON{Status: st, Receipts: rc, DryRun: dr})
	}
	fmt.Fprintf(a.Stdout, "status\n")
	fmt.Fprintf(a.Stdout, "  holder  pid %d  socket %s\n", st.Holder.PID, st.Holder.Socket)
	fmt.Fprintf(a.Stdout, "  tick    last %d  %s\n", st.Tick.Last, fmtAge(st.Tick.AgeMS))
	fmt.Fprintf(a.Stdout, "  facts   %s\n", statusCounts(st.Counts))
	fmt.Fprintf(a.Stdout, "  bytes   %s\n", fmtBytes(st.Bytes.Used, st.Bytes.Reserved))
	fmt.Fprintf(a.Stdout, "receipts (last 5)\n")
	if len(rc.Receipts) == 0 {
		fmt.Fprintf(a.Stdout, "  (none)\n")
	}
	for _, rec := range rc.Receipts {
		at := time.UnixMilli(rec.AtUnixMS).UTC().Format(time.RFC3339)
		fmt.Fprintf(a.Stdout, "  tick %d  %s  closed %d  synthesized %d\n",
			rec.Tick, at, len(rec.Closed), len(rec.Synthesized))
	}
	fmt.Fprintf(a.Stdout, "dry run\n")
	fmt.Fprintf(a.Stdout, "  expired %d  activate %d  retired %d\n",
		len(dr.ExpiredIDs), len(dr.ActivatedIDs), len(dr.RetiredIDs))
	if dr.Calibrated {
		fmt.Fprintf(a.Stdout, "  calibrated yes  abstain %.4f  evict %.4f\n",
			dr.AbstainThreshold, dr.EvictThreshold)
	} else {
		fmt.Fprintf(a.Stdout, "  calibrated no\n")
	}
	return nil
}

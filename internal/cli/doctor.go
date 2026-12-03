package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"engram/internal/config"
	"engram/internal/operator"
	"engram/internal/version"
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
		if cfg, cfgErr := a.config(); cfgErr == nil {
			writeSetupPathFacts(a.Stderr, cfg)
		}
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
	writeBuildFacts(a.Stdout, st.Holder, version.Get())
	if cfg, err := a.config(); err == nil {
		writeSetupPathFacts(a.Stdout, cfg)
	}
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

// writeBuildFacts prints the serving build beside this binary's own and
// classifies the pair (SPEC §3.2 amendment 2026-11-26). Facts only: a
// mismatch is reported and never becomes a failing exit, and an
// unstamped pair says "cannot confirm", never "match".
func writeBuildFacts(w io.Writer, h operator.HolderInfo, local version.Info) {
	remote := version.Info{Version: h.Version, Commit: h.Commit, Date: h.Date}
	label := remote.String()
	if h.Version == "" && h.Commit == "" && h.Date == "" {
		label = "unknown (holder predates the build fields)"
	}
	fmt.Fprintf(w, "  build   holder %s\n", label)
	fmt.Fprintf(w, "          this   %s\n", local.String())
	switch version.Compare(remote, local) {
	case version.SameBuild:
		fmt.Fprintf(w, "          builds match\n")
	case version.DifferentBuild:
		fmt.Fprintf(w, "          holder is a different build - restart it\n")
	default:
		fmt.Fprintf(w, "          cannot confirm build match (unstamped build)\n")
	}
}

// Filesystem metadata cannot establish whether the persistent OS lock has an
// owner. State the observation without deleting files or probing another store.
func writeSetupPathFacts(w io.Writer, cfg config.Config) {
	for _, item := range []struct{ label, path string }{
		{"memory socket", cfg.UDSPath}, {"operator socket", cfg.OpUDSPath},
		{"holder lock", filepath.Join(cfg.DataDir, "holder.lock")},
	} {
		state := "present"
		if _, err := os.Stat(item.path); os.IsNotExist(err) {
			state = "absent"
		} else if err != nil {
			state = "metadata unavailable"
		}
		fmt.Fprintf(w, "  %s  %s  %s\n", item.label, state, item.path)
	}
	fmt.Fprintln(w, "  Lock-file presence alone does not identify an owner; no file was removed.")
}

func checkSetupHolder(ctx context.Context, a *App, cfg config.Config) error {
	for _, path := range []string{cfg.UDSPath, cfg.OpUDSPath, filepath.Join(cfg.DataDir, "holder.lock")} {
		if _, err := os.Lstat(path); err == nil {
			writeSetupPathFacts(a.Stdout, cfg)
			break
		}
	}
	conn, err := net.DialTimeout("unix", cfg.OpUDSPath, a.Timeout)
	if err != nil {
		if _, statErr := os.Stat(cfg.OpUDSPath); statErr == nil {
			fmt.Fprintln(a.Stdout, "  Operator socket is present but did not answer; it may be left over or still starting.")
		}
		return nil
	}
	_ = conn.Close()
	r, err := operator.Dial(cfg.OpUDSPath)
	if err != nil {
		return fmt.Errorf("operator changed during preflight; rerun setup: %w", err)
	}
	defer r.Close()
	cctx, cancel := a.callContext(ctx)
	defer cancel()
	st, err := r.Status(cctx, operator.StatusReq{})
	if err != nil {
		return fmt.Errorf("holder preflight could not read status; rerun setup: %w", err)
	}
	local := version.Get()
	writeBuildFacts(a.Stdout, st.Holder, local)
	remote := version.Info{Version: st.Holder.Version, Commit: st.Holder.Commit, Date: st.Holder.Date}
	if version.Compare(remote, local) == version.DifferentBuild {
		return fmt.Errorf("holder is a different build; restart it before connecting a host (no configuration was changed)")
	}
	return nil
}

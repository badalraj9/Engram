package cli

import (
	"context"
	"fmt"
	"strings"

	"engram/internal/operator"
	"engram/internal/processing"
	"engram/internal/rpc"
)

// recallJSON is the stable --json envelope: the same RecordView rows
// the operator channel publishes, so recall, history and (later)
// --why are row-identical by construction.
type recallJSON struct {
	Abstained bool                  `json:"abstained"`
	Records   []operator.RecordView `json:"records"`
}

// runRecall serves ranked facts over the memory socket. ABSTAIN is a
// successful answer (owner ruling 2026-11-22), printed as such and
// exiting 0.
func runRecall(a *App, ctx context.Context, args []string) error {
	fs := a.flagset("recall")
	tier := fs.String("caller-tier", "user", "low|user|system")
	budget := fs.Int("budget", 10, "max records")
	why := fs.Bool("why", false, "explain eligibility and selection using the operator channel")
	terms, err := parseAnywhere(fs, args)
	if err != nil {
		return usagef("%v", err)
	}
	if err := a.afterFlags(); err != nil {
		return err
	}
	if len(terms) == 0 {
		return usagef("recall needs at least one term")
	}
	for _, t := range terms {
		if strings.TrimSpace(t) == "" {
			return usagef("terms must be non-blank")
		}
	}
	if *budget <= 0 {
		return usagef("--budget must be positive")
	}
	if processing.Rank(rpc.AclTier(*tier)) < 0 {
		return usagef("--caller-tier must be low, user or system")
	}
	if *why {
		c, cctx, cancel, err := a.dialOperator(ctx)
		if err != nil {
			return err
		}
		defer cancel()
		defer c.Close()
		explanation, err := c.Explain(cctx, operator.ExplainReq{
			Terms: terms, CallerTier: *tier, Budget: *budget,
		})
		if err != nil {
			return err
		}
		if err := validateWhy(explanation); err != nil {
			return err
		}
		if a.JSON {
			return writeJSON(a.Stdout, explanation)
		}
		return writeWhy(a.Stdout, explanation)
	}
	c, cctx, cancel, err := a.dialMemory(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	defer c.Close()
	recs, abstained, err := c.Recall(cctx, terms, *budget, *tier)
	if err != nil {
		return a.memoryFailure(err)
	}
	views := make([]operator.RecordView, 0, len(recs))
	for _, r := range recs {
		views = append(views, operator.View(r))
	}
	if a.JSON {
		return writeJSON(a.Stdout, recallJSON{Abstained: abstained, Records: views})
	}
	if abstained {
		fmt.Fprintln(a.Stdout, "ABSTAIN: nothing cleared the threshold")
		return nil
	}
	return writeRecords(a.Stdout, views)
}

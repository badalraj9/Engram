package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"engram/internal/operator"
)

// Owner ruling 2026-12-02: limit text details, never the Explain JSON payload.
const whyReasonLimit = 20

// validateWhy enforces SPEC 4.4 before either text or JSON reaches stdout.
// Check arithmetic independently of sum_ok, without overflowing an int on an
// inconsistent response. Map totals and row counts must describe that funnel.
func validateWhy(r operator.ExplainResp) error {
	f := r.Funnel
	bad := func() error { return fmt.Errorf("funnel sum mismatch; no explanation was published") }
	if !f.SumOK || f.Candidates < 0 || f.Eligible < 0 || f.Returned < 0 ||
		f.Abstained != (f.Returned == 0) ||
		f.Returned > f.Eligible || f.Eligible > f.Candidates ||
		f.EligibilityTotal != f.Candidates-f.Eligible ||
		f.SelectionTotal != f.Eligible-f.Returned ||
		len(r.Records) != f.Returned || len(r.Reasons) != f.Candidates-f.Returned {
		return bad()
	}
	for _, row := range []struct {
		counts map[string]int
		want   int
	}{
		{f.ACL.CandidatesByTier, f.Candidates},
		{f.Eligibility, f.EligibilityTotal},
		{f.Selection, f.SelectionTotal},
	} {
		total := 0
		for _, n := range row.counts {
			if n < 0 || n > row.want-total {
				return bad()
			}
			total += n
		}
		if total != row.want {
			return bad()
		}
	}
	if f.ACL.RejectedTier < 0 || f.ACL.RejectedTier != f.Eligibility["tier"] {
		return bad()
	}
	return nil
}

// writeWhy renders the server's rows with the existing record renderer. It
// never reranks, infers a threshold, or edits the returned Explain result.
func writeWhy(w io.Writer, r operator.ExplainResp) error {
	if err := validateWhy(r); err != nil {
		return err
	}
	var b strings.Builder
	if r.Funnel.Abstained {
		fmt.Fprintln(&b, "ABSTAIN: nothing cleared the threshold")
	} else if err := writeRecords(&b, r.Records); err != nil {
		return err
	}
	f := r.Funnel
	fmt.Fprintf(&b, "\nWhy this recall\n  candidates %d  eligible %d  returned %d\n", f.Candidates, f.Eligible, f.Returned)
	fmt.Fprintln(&b, "  ACL candidates")
	whyCounts(&b, f.ACL.CandidatesByTier)
	fmt.Fprintf(&b, "    rejected tier %d\n", f.ACL.RejectedTier)
	fmt.Fprintf(&b, "  eligibility %d rejected\n", f.EligibilityTotal)
	whyCounts(&b, f.Eligibility)
	fmt.Fprintf(&b, "  selection %d dropped\n", f.SelectionTotal)
	whyCounts(&b, f.Selection)
	fmt.Fprintln(&b, "  rejection details")
	if len(r.Reasons) == 0 {
		fmt.Fprintln(&b, "    (none)")
	}
	for i, reason := range r.Reasons {
		if i == whyReasonLimit {
			fmt.Fprintf(&b, "    ... %d more rejected (use --json for all)\n", len(r.Reasons)-i)
			break
		}
		fmt.Fprintf(&b, "    %s  %s", reason.ID, reason.Code)
		if reason.Raw != "" {
			fmt.Fprintf(&b, " (%s)", reason.Raw)
		}
		switch reason.Code {
		case "below-threshold", "shadowed", "outranked", "budget":
			fmt.Fprintf(&b, "  score %.4f  hits %d", reason.Score, reason.Hits)
		}
		if reason.LostTo != "" {
			fmt.Fprintf(&b, "  lost to %s", reason.LostTo)
		}
		fmt.Fprintln(&b)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func whyCounts(w io.Writer, counts map[string]int) {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		fmt.Fprintln(w, "    (none)")
	}
	for _, key := range keys {
		fmt.Fprintf(w, "    %s %d\n", key, counts[key])
	}
}

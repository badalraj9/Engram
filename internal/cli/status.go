package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"engram/internal/operator"
)

// statusOrder is the display order for the counts map: the five
// current-row buckets the daemon publishes, in a stable reading
// order. Unknown future keys are appended sorted, never dropped.
var statusOrder = []string{"active", "disputed", "quarantined", "scheduled", "tombstoned"}

// runStatus prints the holder's footprint and tick state (SPEC 3.2).
// The operator channel is required: status is a live read, never a
// guess from local files.
func runStatus(a *App, ctx context.Context, args []string) error {
	fs := a.flagset("status")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return usagef("%v", err)
	}
	if err := a.afterFlags(); err != nil {
		return err
	}
	if len(pos) != 0 {
		return usagef("status takes no arguments")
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
	if a.JSON {
		return writeJSON(a.Stdout, st)
	}
	fmt.Fprintf(a.Stdout, "holder  pid %d  socket %s\n", st.Holder.PID, st.Holder.Socket)
	fmt.Fprintf(a.Stdout, "tick    last %d  %s\n", st.Tick.Last, fmtAge(st.Tick.AgeMS))
	fmt.Fprintf(a.Stdout, "facts   %s\n", statusCounts(st.Counts))
	fmt.Fprintf(a.Stdout, "bytes   %s\n", fmtBytes(st.Bytes.Used, st.Bytes.Reserved))
	return nil
}

// statusCounts renders the count buckets; zero buckets stay visible
// so "no quarantined rows" is an answer, not an empty column.
func statusCounts(counts map[string]int) string {
	seen := make(map[string]bool, len(statusOrder))
	parts := make([]string, 0, len(counts))
	for _, k := range statusOrder {
		seen[k] = true
		parts = append(parts, fmt.Sprintf("%s %d", k, counts[k]))
	}
	extra := make([]string, 0, len(counts))
	for k := range counts {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		parts = append(parts, fmt.Sprintf("%s %d", k, counts[k]))
	}
	return strings.Join(parts, "  ")
}

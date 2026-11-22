package cli

import (
	"fmt"
	"io"

	"engram/internal/operator"
)

// recordLine is the one human row shape shared by recall, history and
// (later) recall --why: subject | predicate | object, then the status
// marker the visual brief reserves hue for, then confidence, then the
// id a caller needs for attest/correct/resolve.
func recordLine(r operator.RecordView) string {
	status := ""
	if r.Status != "" {
		status = "  " + r.Status
	}
	conf := ""
	if r.BaseConfidence > 0 {
		conf = fmt.Sprintf("  conf %.2f", r.BaseConfidence)
	}
	return fmt.Sprintf("- %s | %s | %s%s%s  id=%s", r.Subject, r.Predicate, r.Object, status, conf, r.ID)
}

// writeRecords prints rows in the order the reader returned them -
// the CLI never re-ranks.
func writeRecords(w io.Writer, recs []operator.RecordView) error {
	for _, r := range recs {
		if _, err := fmt.Fprintln(w, recordLine(r)); err != nil {
			return err
		}
	}
	return nil
}

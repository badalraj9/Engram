package cli

import (
	"encoding/json"
	"fmt"
	"io"
)

// writeJSON emits exactly one JSON document plus a trailing newline.
// HTML escaping is off: paths and facts are shown verbatim, never as
// \u003c soup.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// fmtBytes keeps "used" and "reserved" separate (SPEC 3.2): a
// preallocated store must never read as facts.
func fmtBytes(used, reserved int64) string {
	return fmt.Sprintf("%s used / %s reserved", humanBytes(used), humanBytes(reserved))
}

// humanBytes is binary-unit, one decimal above the first unit.
func humanBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGT"[exp])
}

// fmtAge renders a millisecond age for the tick line. A negative age
// means no tick has ever run.
func fmtAge(ms int64) string {
	if ms < 0 {
		return "never"
	}
	switch {
	case ms < 1000:
		return "just now"
	case ms < 60_000:
		return fmt.Sprintf("%ds ago", ms/1000)
	case ms < 3_600_000:
		return fmt.Sprintf("%dm ago", ms/60_000)
	case ms < 48*3_600_000:
		return fmt.Sprintf("%dh ago", ms/3_600_000)
	default:
		return fmt.Sprintf("%dd ago", ms/(24*3_600_000))
	}
}

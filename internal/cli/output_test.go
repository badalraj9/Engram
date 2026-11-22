package cli

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

type jsonProbe struct {
	Name string `json:"name"`
	End  int64  `json:"end"`
}

// TestWriteJSON_OneDocumentNoEscape pins the JSON contract: exactly
// one document, one trailing newline, no HTML escaping (paths and
// facts are shown verbatim), and int64 survives the round trip - a
// txn_to of MaxInt64 must never become 9.22e18.
func TestWriteJSON_OneDocumentNoEscape(t *testing.T) {
	var b bytes.Buffer
	want := jsonProbe{Name: "<a>&b", End: math.MaxInt64}
	if err := writeJSON(&b, want); err != nil {
		t.Fatalf("write: %v", err)
	}
	s := b.String()
	if !strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "\n\n") {
		t.Fatalf("want exactly one trailing newline: %q", s)
	}
	if strings.Contains(s, `\u003c`) {
		t.Fatalf("HTML escaping must be off: %s", s)
	}
	var got jsonProbe
	if err := json.Unmarshal([]byte(strings.TrimSuffix(s, "\n")), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got != want {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

// TestHumanBytes_Boundaries pins the size units, including the empty
// store (0 B used, never "0 MB of facts").
func TestHumanBytes_Boundaries(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{-5, "0 B"},
		{0, "0 B"},
		{1, "1 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{1024 * 1024, "1.0 MiB"},
		{161 * 1024 * 1024, "161.0 MiB"},
		{1024 * 1024 * 1024, "1.0 GiB"},
	}
	for _, c := range cases {
		if got := humanBytes(c.in); got != c.want {
			t.Fatalf("humanBytes(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestFmtBytes_UsedVsReserved pins SPEC 3.2's two numbers: a fresh
// badger store reserves space without holding facts.
func TestFmtBytes_UsedVsReserved(t *testing.T) {
	got := fmtBytes(0, 169*1024*1024)
	want := "0 B used / 169.0 MiB reserved"
	if got != want {
		t.Fatalf("fmtBytes = %q, want %q", got, want)
	}
}

// TestFmtAge_Boundaries pins the tick age line, including "never" for
// a store that has not ticked.
func TestFmtAge_Boundaries(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{-1, "never"},
		{-1000, "never"},
		{0, "just now"},
		{999, "just now"},
		{1000, "1s ago"},
		{59_999, "59s ago"},
		{60_000, "1m ago"},
		{3_599_999, "59m ago"},
		{3_600_000, "1h ago"},
		{47 * 3_600_000, "47h ago"},
		{48 * 3_600_000, "2d ago"},
	}
	for _, c := range cases {
		if got := fmtAge(c.in); got != c.want {
			t.Fatalf("fmtAge(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"engram/internal/operator"
)

// TestStatus_FixtureTextAndJSON pins the status read end to end:
// text carries the holder, tick, buckets and used-vs-reserved bytes;
// --json is the channel's StatusResp verbatim (and works after the
// verb, as a caller would type it).
func TestStatus_FixtureTextAndJSON(t *testing.T) {
	f := newFixture(t)
	f.emit(t, "pump", "runs", "yes")

	code, out, errb := runCLI(t, "status")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errb)
	}
	for _, want := range []string{"holder", "pid", f.cfg.UDSPath, "tick", "facts", "active 1", "bytes"} {
		if !strings.Contains(out, want) {
			t.Fatalf("status output missing %q:\n%s", want, out)
		}
	}

	code, out, errb = runCLI(t, "status", "--json")
	if code != ExitOK {
		t.Fatalf("json exit = %d, stderr = %q", code, errb)
	}
	var st operator.StatusResp
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("status json: %v (%q)", err, out)
	}
	if st.Holder.PID != os.Getpid() {
		t.Fatalf("holder pid = %d, want %d", st.Holder.PID, os.Getpid())
	}
	if st.Holder.Socket != f.cfg.UDSPath {
		t.Fatalf("holder socket = %q, want %q", st.Holder.Socket, f.cfg.UDSPath)
	}
	if st.Counts["active"] != 1 {
		t.Fatalf("active = %d, want 1 (%v)", st.Counts["active"], st.Counts)
	}
}

// TestStatus_NoHolderExit3 pins the honest exit code: missing operator
// channel is 3, stdout stays empty, stderr names the path.
func TestStatus_NoHolderExit3(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ENGRAM_DATA_DIR", dir)
	t.Setenv("ENGRAM_UDSPATH", filepath.Join(dir, "engram.sock"))
	t.Setenv("ENGRAM_OP_UDS_PATH", filepath.Join(dir, "engram-op.sock"))
	code, out, errb := runCLI(t, "status")
	if code != ExitUnreachable {
		t.Fatalf("exit = %d, want %d (stderr %q)", code, ExitUnreachable, errb)
	}
	if out != "" {
		t.Fatalf("stdout must stay empty: %q", out)
	}
	if !strings.Contains(errb, "engram-op.sock") {
		t.Fatalf("stderr must name the operator socket: %q", errb)
	}
}

// TestRecall_AbstainExit0 pins the abstain ruling: an accurate "no"
// is a success.
func TestRecall_AbstainExit0(t *testing.T) {
	newFixture(t)
	code, out, errb := runCLI(t, "recall", "nothing-here")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errb)
	}
	if !strings.HasPrefix(out, "ABSTAIN:") {
		t.Fatalf("want an ABSTAIN line, got %q", out)
	}
}

// TestRecall_RowsJSONAndGolden pins the row shape (the fence STEP 4
// must not move) and the --json envelope: the same RecordView rows
// the operator channel publishes.
func TestRecall_RowsJSONAndGolden(t *testing.T) {
	f := newFixture(t)
	id := f.emit(t, "pump", "runs", "yes")

	code, out, errb := runCLI(t, "recall", "pump")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errb)
	}
	want := "- pump | runs | yes  ACTIVE  conf 0.50  id=" + id + "\n"
	if out != want {
		t.Fatalf("recall text changed:\n got %q\nwant %q", out, want)
	}

	code, out, errb = runCLI(t, "recall", "pump", "--json")
	if code != ExitOK {
		t.Fatalf("json exit = %d, stderr = %q", code, errb)
	}
	var got recallJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("recall json: %v (%q)", err, out)
	}
	if got.Abstained || len(got.Records) != 1 {
		t.Fatalf("envelope = %+v", got)
	}
	r := got.Records[0]
	if r.ID != id || r.Subject != "pump" || r.Status != "ACTIVE" || r.ACL != "user" {
		t.Fatalf("record view drifted: %+v", r)
	}
	if r.TxnTo != 1<<63-1 {
		t.Fatalf("txn_to = %d, want OpenEnd", r.TxnTo)
	}
}

// TestRecall_UsageErrors pins every caller mistake as exit 2, before
// any dial: a bad invocation must never look like a dead holder.
func TestRecall_UsageErrors(t *testing.T) {
	cases := [][]string{
		{"recall"},
		{"recall", "  "},
		{"recall", "pump", "--budget", "0"},
		{"recall", "pump", "--caller-tier", "admin"},
		{"recall", "pump", "--timeout", "0"},
	}
	for _, args := range cases {
		code, out, errb := runCLI(t, args...)
		if code != ExitUsage {
			t.Fatalf("%v: exit = %d, want %d (stderr %q)", args, code, ExitUsage, errb)
		}
		if out != "" {
			t.Fatalf("%v: stdout must stay empty: %q", args, out)
		}
	}
}

// TestDoctor_Fixture pins the Health composite: three factual
// sections, one JSON object, no invented verdict.
func TestDoctor_Fixture(t *testing.T) {
	newFixture(t)
	code, out, errb := runCLI(t, "doctor")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errb)
	}
	for _, want := range []string{"status", "receipts (last 5)", "(none)", "dry run", "calibrated no"} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor output missing %q:\n%s", want, out)
		}
	}

	code, out, errb = runCLI(t, "doctor", "--json")
	if code != ExitOK {
		t.Fatalf("json exit = %d, stderr = %q", code, errb)
	}
	var got doctorJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("doctor json: %v (%q)", err, out)
	}
	if got.Status.Holder.PID != os.Getpid() {
		t.Fatalf("holder pid = %d, want %d", got.Status.Holder.PID, os.Getpid())
	}
	if len(got.Receipts.Receipts) != 0 {
		t.Fatalf("fresh store must have no receipts: %+v", got.Receipts)
	}
}

// TestHistory_FixtureAndJSON pins the all-tier history read and both
// accepted --at forms.
func TestHistory_FixtureAndJSON(t *testing.T) {
	f := newFixture(t)
	id := f.emit(t, "pump", "runs", "yes")

	code, out, errb := runCLI(t, "history", "pump", "runs")
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr = %q", code, errb)
	}
	for _, want := range []string{id, "valid [", "txn ["} {
		if !strings.Contains(out, want) {
			t.Fatalf("history output missing %q:\n%s", want, out)
		}
	}

	code, out, errb = runCLI(t, "history", "pump", "runs", "--json")
	if code != ExitOK {
		t.Fatalf("json exit = %d, stderr = %q", code, errb)
	}
	var resp operator.HistoryResp
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("history json: %v (%q)", err, out)
	}
	if len(resp.Records) != 1 || resp.Records[0].ID != id {
		t.Fatalf("history rows = %+v", resp.Records)
	}

	if code, _, errb := runCLI(t, "history", "pump", "runs", "--at", "2020-01-01T00:00:00Z"); code != ExitOK {
		t.Fatalf("RFC3339 --at refused: %d %q", code, errb)
	}
	if code, _, errb := runCLI(t, "history", "pump", "runs", "--at", "1700000000000000000"); code != ExitOK {
		t.Fatalf("nanos --at refused: %d %q", code, errb)
	}
}

// TestHistory_UsageErrors pins argument validation as exit 2.
func TestHistory_UsageErrors(t *testing.T) {
	cases := [][]string{
		{"history"},
		{"history", "pump"},
		{"history", "pump", "runs", "--axis", "bogus"},
		{"history", "pump", "runs", "--at", "not-a-time"},
		{"history", " ", "runs"},
	}
	for _, args := range cases {
		code, out, errb := runCLI(t, args...)
		if code != ExitUsage {
			t.Fatalf("%v: exit = %d, want %d (stderr %q)", args, code, ExitUsage, errb)
		}
		if out != "" {
			t.Fatalf("%v: stdout must stay empty: %q", args, out)
		}
	}
}

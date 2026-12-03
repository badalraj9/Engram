package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"engram/internal/operator"
	"engram/internal/version"
)

// BUILD-PLAN D / SPEC 3.1: --why uses one operator Explain read. It must
// still work when the CLI's memory socket is absent, preserve the row golden,
// and emit the complete typed ExplainResp for JSON.
func TestRecall_Why(t *testing.T) {
	f := newFixture(t)
	id := f.emit(t, "pump", "runs", "yes")
	code, plain, errb := runCLI(t, "recall", "pump", "runs", "--budget", "1")
	if code != ExitOK {
		t.Fatalf("plain exit=%d err=%s", code, errb)
	}
	t.Setenv("ENGRAM_UDS_PATH", filepath.Join(f.cfg.DataDir, "absent.sock"))
	code, out, errb := runCLI(t, "recall", "pump", "runs", "--budget", "1", "--caller-tier", "user", "--why")
	if code != ExitOK || !strings.HasPrefix(out, plain+"\nWhy this recall\n") {
		t.Fatalf("why exit=%d err=%s\nplain=%q\nwhy=%s", code, errb, plain, out)
	}
	code, out, errb = runCLI(t, "recall", "pump", "runs", "--budget", "1", "--caller-tier", "user", "--json", "--why")
	if code != ExitOK {
		t.Fatalf("why JSON exit=%d err=%s", code, errb)
	}
	var got operator.ExplainResp
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Funnel.SumOK || got.Funnel.Returned != 1 || len(got.Records) != 1 || got.Records[0].ID != id || got.Records[0].TxnTo != 1<<63-1 {
		t.Fatalf("why JSON drifted: %+v", got)
	}
	// Compare to a direct Explain response, including scores/confidences that
	// plain recall JSON does not carry. Compare records/funnel deterministically;
	// wall-clock changes may alter the last score bits between separate reads.
	c, err := operator.Dial(f.cfg.OpUDSPath)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
	defer cancel()
	want, err := c.Explain(ctx, operator.ExplainReq{Terms: []string{"pump", "runs"}, CallerTier: "user", Budget: 1})
	if err != nil || len(got.Scores) != len(want.Scores) || len(got.Confidences) != len(want.Confidences) || got.Funnel.Candidates != want.Funnel.Candidates {
		t.Fatalf("why/direct Explain mismatch: got=%+v want=%+v err=%v", got, want, err)
	}
}

func TestRecall_WhyAbstain(t *testing.T) {
	newFixture(t)
	code, out, errb := runCLI(t, "recall", "not-here", "--why")
	if code != ExitOK || !strings.HasPrefix(out, "ABSTAIN: nothing cleared the threshold\n") || !strings.Contains(out, "Why this recall") {
		t.Fatalf("why abstain exit=%d err=%s out=%s", code, errb, out)
	}
	code, out, errb = runCLI(t, "recall", "not-here", "--why", "--json")
	var got operator.ExplainResp
	if code != ExitOK || json.Unmarshal([]byte(out), &got) != nil || !got.Funnel.Abstained || !got.Funnel.SumOK {
		t.Fatalf("why abstain JSON exit=%d err=%s out=%s", code, errb, out)
	}
}

// Owner text cap: a real Explain response with 21 selection rejections must
// retain all 21 in JSON while its text shows 20 plus the omitted count.
func TestRecall_WhyAllJSON(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < whyReasonLimit+2; i++ {
		var subject [16]byte
		if _, err := rand.Read(subject[:]); err != nil {
			t.Fatal(err)
		}
		f.emit(t, fmt.Sprintf("%x", subject), "runs", "common")
	}
	code, out, errb := runCLI(t, "recall", "common", "--why", "--budget", "1", "--json")
	var got operator.ExplainResp
	if code != ExitOK || json.Unmarshal([]byte(out), &got) != nil || len(got.Reasons) != whyReasonLimit+1 {
		t.Fatalf("why JSON lost reasons: exit=%d err=%s body=%s", code, errb, out)
	}
	code, out, errb = runCLI(t, "recall", "common", "--why", "--budget", "1")
	if code != ExitOK || !strings.Contains(out, "... 1 more rejected (use --json for all)") {
		t.Fatalf("why omission notice: exit=%d err=%s body=%s", code, errb, out)
	}
}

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
	for _, want := range []string{"status", "receipts (last 5)", "(none)", "dry run", "calibrated no",
		"build   holder", "this   engram", "cannot confirm build match"} {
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
	// SPEC §3.2 amendment: the status document carries the serving
	// build so a client can spot a stale holder after an upgrade.
	if got.Status.Holder.Version != version.Get().Version {
		t.Fatalf("holder version = %q, want %q",
			got.Status.Holder.Version, version.Get().Version)
	}
	if len(got.Receipts.Receipts) != 0 {
		t.Fatalf("fresh store must have no receipts: %+v", got.Receipts)
	}
}

// TestDoctor_BuildFacts pins the three build verdicts doctor can print
// (SPEC §3.2 amendment): same, different, and unstamped. Both
// identities are always shown, and no branch invents a pass/fail.
func TestDoctor_BuildFacts(t *testing.T) {
	stamped := version.Info{
		Version: "0.1.0", Commit: "abc123def456", Date: "2026-11-25T17:53:34Z",
	}
	cases := []struct {
		name   string
		holder operator.HolderInfo
		local  version.Info
		want   string
	}{
		{
			name:   "older holder sends no build fields",
			holder: operator.HolderInfo{PID: 7, Socket: "s"},
			local:  stamped,
			want:   "cannot confirm build match",
		},
		{
			name:   "unstamped pair (dev build)",
			holder: operator.HolderInfo{Version: "dev", Commit: "abc", Date: "d"},
			local:  version.Info{Version: "dev", Commit: "abc", Date: "d"},
			want:   "cannot confirm build match",
		},
		{
			name: "same build",
			holder: operator.HolderInfo{
				Version: stamped.Version, Commit: stamped.Commit, Date: stamped.Date,
			},
			local: stamped,
			want:  "builds match",
		},
		{
			name: "version differs",
			holder: operator.HolderInfo{
				Version: "0.1.1", Commit: stamped.Commit, Date: stamped.Date,
			},
			local: stamped,
			want:  "holder is a different build - restart it",
		},
		{
			name: "commit differs",
			holder: operator.HolderInfo{
				Version: stamped.Version, Commit: "ffffffffffff", Date: stamped.Date,
			},
			local: stamped,
			want:  "holder is a different build - restart it",
		},
		{
			name: "date differs",
			holder: operator.HolderInfo{
				Version: stamped.Version, Commit: stamped.Commit, Date: "2026-11-26T00:00:00Z",
			},
			local: stamped,
			want:  "holder is a different build - restart it",
		},
	}
	for _, c := range cases {
		var b strings.Builder
		writeBuildFacts(&b, c.holder, c.local)
		out := b.String()
		if !strings.Contains(out, c.want) {
			t.Fatalf("%s: %q missing %q", c.name, out, c.want)
		}
		if !strings.Contains(out, "this   engram") {
			t.Fatalf("%s: local identity not printed: %q", c.name, out)
		}
	}
	var old strings.Builder
	writeBuildFacts(&old, operator.HolderInfo{PID: 1, Socket: "s"}, stamped)
	if !strings.Contains(old.String(), "holder predates the build fields") {
		t.Fatalf("old holder must be labelled, got %q", old.String())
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

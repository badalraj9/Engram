package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	goClient "engram/client/go"
	"engram/internal/config"
	"engram/internal/daemon"
	"engram/internal/rpc"
)

var exePath string

// TestMain builds the binary once and removes it: the child-process
// tests prove main wiring, exit codes and stdout purity against the
// real executable, not a re-implementation.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "engram-cli-exe-")
	if err != nil {
		panic(err)
	}
	exePath = filepath.Join(dir, "engram-under-test.exe")
	build := exec.Command("go", "build", "-o", exePath, ".")
	if out, err := build.CombinedOutput(); err != nil {
		_ = os.RemoveAll(dir)
		panic("build: " + err.Error() + ": " + string(out))
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// cleanEnv strips inherited ENGRAM_* so a developer machine's config
// can never satisfy a test by accident.
func cleanEnv(extra ...string) []string {
	out := make([]string, 0, len(os.Environ())+len(extra))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(strings.ToUpper(kv), "ENGRAM_") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, extra...)
}

func runExe(t *testing.T, env []string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(exePath, args...)
	cmd.Env = env
	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run: %v", err)
		}
		code = ee.ExitCode()
	}
	return code, out.String(), errb.String()
}

// TestCLI_HelpUnknownAndNoHolder pins the process-level contract:
// help is 0, an unknown verb is 2, and a missing holder is 3 naming
// the socket - never a silent success.
func TestCLI_HelpUnknownAndNoHolder(t *testing.T) {
	dir := t.TempDir()
	env := cleanEnv(
		"ENGRAM_DATA_DIR="+dir,
		"ENGRAM_UDSPATH="+filepath.Join(dir, "engram.sock"),
		"ENGRAM_OP_UDS_PATH="+filepath.Join(dir, "engram-op.sock"),
	)
	if code, out, _ := runExe(t, env, "--help"); code != 0 || !strings.Contains(out, "usage:") {
		t.Fatalf("help: exit %d out %q", code, out)
	}
	if code, _, errb := runExe(t, env, "nope"); code != 2 || !strings.Contains(errb, "unknown command") {
		t.Fatalf("unknown: exit %d err %q", code, errb)
	}
	code, out, errb := runExe(t, env, "status")
	if code != 3 {
		t.Fatalf("no holder: exit %d, want 3 (err %q)", code, errb)
	}
	if out != "" {
		t.Fatalf("stdout must stay empty: %q", out)
	}
	if !strings.Contains(errb, "engram-op.sock") {
		t.Fatalf("stderr must name the socket: %q", errb)
	}
}

// liveDaemon starts one daemon+operator pair and returns its env.
func liveDaemon(t *testing.T) []string {
	t.Helper()
	base := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = base
	cfg.UDSPath = filepath.Join(base, "engram.sock")
	cfg.OpUDSPath = filepath.Join(base, "engram-op.sock")
	cfg.RateLimitPerSec = 100000
	d, err := daemon.Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	op, err := d.ServeOperator(cfg.OpUDSPath)
	if err != nil {
		t.Fatalf("operator: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- d.Serve(cfg.UDSPath) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(cfg.UDSPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket never appeared")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(func() {
		d.Stop()
		<-serveErr
		op.Stop()
		_ = d.Close()
	})
	// Seed one fact through the public wire.
	c, err := goClient.Dial(cfg.UDSPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, _, _, err := c.Emit(ctx, rpc.InputRecord{
		Subject: "pump", Predicate: "runs", Object: "yes",
		ValidTime:  rpc.Interval{From: 0, To: 1 << 62},
		Provenance: rpc.Provenance{Source: "child-test", Session: "s1"},
		ACL:        rpc.ACLUser, BaseConfidence: 0.5,
	}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	return cleanEnv(
		"ENGRAM_DATA_DIR="+cfg.DataDir,
		"ENGRAM_UDSPATH="+cfg.UDSPath,
		"ENGRAM_OP_UDS_PATH="+cfg.OpUDSPath,
	)
}

// TestCLI_LiveStatusAndRecallJSON proves main wiring and stdout
// purity: each --json run puts exactly one JSON document on stdout,
// nothing else.
func TestCLI_LiveStatusAndRecallJSON(t *testing.T) {
	env := liveDaemon(t)

	code, out, errb := runExe(t, env, "status", "--json")
	if code != 0 {
		t.Fatalf("status: exit %d err %q", code, errb)
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("status stdout is not one JSON document: %q", out)
	}
	var st struct {
		Counts map[string]int `json:"counts"`
		Holder struct {
			PID int `json:"pid"`
		} `json:"holder"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("status json: %v", err)
	}
	if st.Holder.PID != os.Getpid() || st.Counts["active"] != 1 {
		t.Fatalf("status payload = %+v", st)
	}

	code, out, errb = runExe(t, env, "recall", "pump", "--json")
	if code != 0 {
		t.Fatalf("recall: exit %d err %q", code, errb)
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("recall stdout is not one JSON document: %q", out)
	}
	var rr struct {
		Abstained bool `json:"abstained"`
		Records   []struct {
			Subject string `json:"subject"`
		} `json:"records"`
	}
	if err := json.Unmarshal([]byte(out), &rr); err != nil {
		t.Fatalf("recall json: %v", err)
	}
	if rr.Abstained || len(rr.Records) != 1 || rr.Records[0].Subject != "pump" {
		t.Fatalf("recall payload = %+v", rr)
	}
}

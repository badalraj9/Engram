package cli

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"engram/internal/config"
)

// tempEnv pins both sockets inside a fresh directory so a developer
// machine's real environment can never satisfy a test by accident.
func tempEnv(t *testing.T) config.Config {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ENGRAM_DATA_DIR", dir)
	t.Setenv("ENGRAM_UDSPATH", filepath.Join(dir, "engram.sock"))
	t.Setenv("ENGRAM_OP_UDS_PATH", filepath.Join(dir, "engram-op.sock"))
	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	return cfg
}

func testApp() *App {
	return &App{Stdout: io.Discard, Stderr: io.Discard, Timeout: time.Second}
}

// TestDialOperator_MissingSocketNamesPath pins exit 3 with the path:
// "operator channel unavailable at <path>" is actionable; a bare
// connection-refused is not.
func TestDialOperator_MissingSocketNamesPath(t *testing.T) {
	cfg := tempEnv(t)
	a := testApp()
	_, _, _, err := a.dialOperator(context.Background())
	if err == nil {
		t.Fatal("dialing a missing operator socket must fail")
	}
	var re *unreachableError
	if !errors.As(err, &re) {
		t.Fatalf("want *unreachableError, got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), cfg.OpUDSPath) {
		t.Fatalf("message must name %q: %v", cfg.OpUDSPath, err)
	}
	if got := exitCode(err); got != ExitUnreachable {
		t.Fatalf("exit = %d, want %d", got, ExitUnreachable)
	}
}

// TestDialMemory_MissingSocketNamesPath: same contract on the memory
// socket, checked before gRPC can turn it into a generic deadline.
func TestDialMemory_MissingSocketNamesPath(t *testing.T) {
	cfg := tempEnv(t)
	a := testApp()
	_, _, _, err := a.dialMemory(context.Background())
	if err == nil {
		t.Fatal("dialing a missing memory socket must fail")
	}
	var re *unreachableError
	if !errors.As(err, &re) {
		t.Fatalf("want *unreachableError, got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), cfg.UDSPath) {
		t.Fatalf("message must name %q: %v", cfg.UDSPath, err)
	}
	if got := exitCode(err); got != ExitUnreachable {
		t.Fatalf("exit = %d, want %d", got, ExitUnreachable)
	}
}

// TestDialMemory_ConfigErrorIsExit1: a bad config is the operator's
// mistake, not a missing holder. It must never be reported as exit 3.
func TestDialMemory_ConfigErrorIsExit1(t *testing.T) {
	a := testApp()
	a.ConfigPath = filepath.Join(t.TempDir(), "absent.toml")
	_, _, _, err := a.dialMemory(context.Background())
	if err == nil {
		t.Fatal("a missing explicit config must fail")
	}
	if got := exitCode(err); got != ExitError {
		t.Fatalf("exit = %d, want %d (%v)", got, ExitError, err)
	}
	var re *unreachableError
	if errors.As(err, &re) {
		t.Fatalf("config error must not be unreachable: %v", err)
	}
}

// TestDialMemory_InvalidConfigIsExit1: a config that loads but does
// not validate is also exit 1.
func TestDialMemory_InvalidConfigIsExit1(t *testing.T) {
	t.Setenv("ENGRAM_DATA_DIR", "")
	t.Setenv("ENGRAM_UDSPATH", "")
	t.Setenv("ENGRAM_OP_UDS_PATH", "")
	a := testApp()
	_, _, _, err := a.dialMemory(context.Background())
	if err == nil {
		t.Fatal("an empty data_dir must be rejected")
	}
	if got := exitCode(err); got != ExitError {
		t.Fatalf("exit = %d, want %d (%v)", got, ExitError, err)
	}
}

// TestMemoryFailure_MapsTransportOnly: gRPC Unavailable/Deadline is
// "no holder" (exit 3); anything else stays a normal error (exit 1).
func TestMemoryFailure_MapsTransportOnly(t *testing.T) {
	tempEnv(t)
	a := testApp()
	if err := a.memoryFailure(nil); err != nil {
		t.Fatalf("nil stays nil: %v", err)
	}
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded} {
		err := a.memoryFailure(status.Error(code, "down"))
		if got := exitCode(err); got != ExitUnreachable {
			t.Fatalf("%v: exit = %d, want %d", code, got, ExitUnreachable)
		}
	}
	if got := exitCode(a.memoryFailure(errors.New("boom"))); got != ExitError {
		t.Fatalf("plain error: exit = %d, want %d", got, ExitError)
	}
}

// TestCallContext_HasDeadline: every call runs under the configured
// ceiling; a stuck holder cannot hang the CLI.
func TestCallContext_HasDeadline(t *testing.T) {
	a := testApp()
	ctx, cancel := a.callContext(context.Background())
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("call context must carry a deadline")
	}
}

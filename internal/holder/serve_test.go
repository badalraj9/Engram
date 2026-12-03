package holder

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	goClient "engram/client/go"
	"engram/internal/config"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	base := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = base
	cfg.UDSPath = filepath.Join(base, "engram.sock")
	cfg.OpUDSPath = filepath.Join(base, "engram-op.sock")
	cfg.RateLimitPerSec = 100000
	return cfg
}

type running struct {
	done     chan error
	finished chan struct{}
	stdin    *io.PipeWriter
}

// start runs one holder on cfg and waits until its socket serves.
func start(t *testing.T, cfg config.Config, grace time.Duration) *running {
	t.Helper()
	r, w := io.Pipe()
	run := &running{done: make(chan error, 1), finished: make(chan struct{}), stdin: w}
	go func() {
		err := Serve(cfg, Options{
			Grace:  grace,
			Stdin:  r,
			Stdout: io.Discard,
			Logf:   func(string, ...any) {},
		})
		run.done <- err
		close(run.finished)
	}()
	t.Cleanup(func() {
		_ = w.Close()
		select {
		case <-run.finished:
		case <-time.After(15 * time.Second):
			t.Errorf("holder did not exit during cleanup")
		}
	})
	if err := waitSock(cfg.UDSPath, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return run
}

func (r *running) alive() bool {
	select {
	case <-r.finished:
		return false
	default:
		return true
	}
}

// TestServe_GraceHoldsForOtherSessions pins the 30s-grace contract at
// its core: after the holder's own stdio ends, an attached session
// keeps the holder alive; the holder exits only after that session
// ends plus the grace window.
func TestServe_GraceHoldsForOtherSessions(t *testing.T) {
	cfg := testConfig(t)
	h := start(t, cfg, 300*time.Millisecond)

	other, err := goClient.Dial(cfg.UDSPath)
	if err != nil {
		t.Fatalf("second dial: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if _, _, err := other.Recall(ctx, []string{"probe"}, 1, "user"); err != nil {
		cancel()
		t.Fatalf("attach call: %v", err)
	}
	cancel()
	_ = h.stdin.Close()

	time.Sleep(700 * time.Millisecond)
	if !h.alive() {
		t.Fatal("holder exited while a session was still attached")
	}
	if _, err := os.Stat(cfg.UDSPath); err != nil {
		t.Fatalf("socket must stay while a session is attached: %v", err)
	}

	_ = other.Close()
	select {
	case <-h.finished:
	case <-time.After(5 * time.Second):
		t.Fatal("holder did not exit after the last session + grace")
	}
	if err := <-h.done; err != nil {
		t.Fatalf("serve error: %v", err)
	}
	if _, err := os.Stat(cfg.UDSPath); !os.IsNotExist(err) {
		t.Fatalf("socket must be removed on stop, stat err = %v", err)
	}
}

// TestServe_GraceZeroExitsOnEOF pins engramd --mcp behavior: grace 0
// stops as soon as its own stdio session ends.
func TestServe_GraceZeroExitsOnEOF(t *testing.T) {
	cfg := testConfig(t)
	h := start(t, cfg, 0)
	_ = h.stdin.Close()
	select {
	case <-h.finished:
	case <-time.After(5 * time.Second):
		t.Fatal("grace-0 holder did not exit on EOF")
	}
	if err := <-h.done; err != nil {
		t.Fatalf("serve error: %v", err)
	}
}

// TestServe_SecondSessionDials pins the two-host rule: the second
// `engram mcp` never opens the store, exits on its own EOF, and
// leaves the first holder serving.
func TestServe_SecondSessionDials(t *testing.T) {
	cfg := testConfig(t)
	h1 := start(t, cfg, 500*time.Millisecond)
	h2 := start(t, cfg, 500*time.Millisecond)

	_ = h2.stdin.Close()
	select {
	case <-h2.finished:
	case <-time.After(5 * time.Second):
		t.Fatal("dialer session did not exit on EOF")
	}
	if err := <-h2.done; err != nil {
		t.Fatalf("dialer error: %v", err)
	}
	if !h1.alive() {
		t.Fatal("holder exited when a dialer session ended")
	}
	if _, err := os.Stat(cfg.UDSPath); err != nil {
		t.Fatalf("holder socket must survive: %v", err)
	}
}

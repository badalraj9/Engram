package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	goClient "engram/client/go"
	"engram/internal/config"
	"engram/internal/daemon"
	"engram/internal/rpc"
)

// fixture is one live daemon (memory socket + operator channel) with
// its config pinned in the environment, so Run's own config.Load sees
// exactly what the daemon serves.
type fixture struct {
	cfg config.Config
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = base
	cfg.UDSPath = filepath.Join(base, "engram.sock")
	cfg.OpUDSPath = filepath.Join(base, "engram-op.sock")
	cfg.RateLimitPerSec = 100000

	d, err := daemon.Open(cfg)
	if err != nil {
		t.Fatalf("daemon open: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })

	op, err := d.ServeOperator(cfg.OpUDSPath)
	if err != nil {
		t.Fatalf("operator listen: %v", err)
	}
	t.Cleanup(op.Stop)

	serveErr := make(chan error, 1)
	go func() { serveErr <- d.Serve(cfg.UDSPath) }()
	waitSocket(t, cfg.UDSPath)
	t.Cleanup(func() {
		d.Stop()
		<-serveErr
	})

	t.Setenv("ENGRAM_DATA_DIR", cfg.DataDir)
	t.Setenv("ENGRAM_UDSPATH", cfg.UDSPath)
	t.Setenv("ENGRAM_OP_UDS_PATH", cfg.OpUDSPath)
	return &fixture{cfg: cfg}
}

func waitSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("socket %s never appeared", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// emit writes one always-true user-tier fact through the public wire.
func (f *fixture) emit(t *testing.T, sub, pred, obj string) string {
	t.Helper()
	c, err := goClient.Dial(f.cfg.UDSPath)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, id, _, err := c.Emit(ctx, rpc.InputRecord{
		Subject: sub, Predicate: pred, Object: obj,
		ValidTime:  rpc.Interval{From: 0, To: 1 << 62},
		Provenance: rpc.Provenance{Source: "cli-test", Session: "s1"},
		ACL:        rpc.ACLUser, BaseConfidence: 0.5,
	})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if id == "" {
		t.Fatal("emit returned an empty id")
	}
	return id
}

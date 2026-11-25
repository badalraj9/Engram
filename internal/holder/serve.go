package holder

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	goClient "engram/client/go"
	"engram/internal/config"
	"engram/internal/daemon"
	"engram/internal/mcpshim"
	"engram/internal/rpc"
)

// DialRetryWindow bounds how long a starter that LOST the holder race
// waits for the winner's socket. Bounded on purpose: a process holding
// the lock but never serving is a fault, not an invitation to hang.
const (
	DialRetryWindow   = 5 * time.Second
	DialRetryInterval = 50 * time.Millisecond
)

// Options configures one holder run.
type Options struct {
	// Grace is how long the holder waits after its own stdio session
	// ends before stopping, so another host can attach without
	// re-opening the store. 0 means "stop immediately" (engramd
	// --mcp keeps its historical behavior).
	Grace time.Duration
	// Stdin/Stdout are the MCP channel. Nil means the real process
	// stdio.
	Stdin  io.Reader
	Stdout io.Writer
	// Logf is stderr logging (never stdout: stdout is protocol).
	Logf func(format string, args ...any)
}

// Serve runs one MCP session, becoming the holder when no live holder
// answers. It blocks until the session ends (plus Grace when another
// session may still attach) or a signal arrives.
func Serve(cfg config.Config, opt Options) error {
	if opt.Stdin == nil {
		opt.Stdin = os.Stdin
	}
	if opt.Stdout == nil {
		opt.Stdout = os.Stdout
	}
	if opt.Logf == nil {
		opt.Logf = log.Printf
	}

	// Fast path: someone already serves this data dir.
	if live(cfg.UDSPath) {
		return dialShim(cfg, opt)
	}

	lock, acquired, err := Acquire(cfg.DataDir)
	if err != nil {
		return err
	}
	if !acquired {
		// The winner is mid-start (or wedged): dial it, bounded.
		opt.Logf("holder: store locked by another starter; waiting to dial %s", cfg.UDSPath)
		if waitLive(cfg.UDSPath, DialRetryWindow) {
			return dialShim(cfg, opt)
		}
		return fmt.Errorf("holder: %s is locked by another process but no holder answered at %s within %s",
			cfg.DataDir, cfg.UDSPath, DialRetryWindow)
	}
	defer func() { _ = lock.Close() }()

	counter := &sessionCounter{}
	d, err := daemon.OpenWith(cfg, rpc.WithStatsHandler(counter))
	if err != nil {
		if !storeLocked(err) {
			return err
		}
		// An older holder (no holder.lock) owns the store; dial it.
		opt.Logf("holder: store locked by another starter; waiting to dial %s", cfg.UDSPath)
		if waitLive(cfg.UDSPath, DialRetryWindow) {
			return dialShim(cfg, opt)
		}
		return fmt.Errorf("holder: store at %s is locked but no holder answered at %s within %s",
			cfg.DataDir, cfg.UDSPath, DialRetryWindow)
	}
	defer func() { _ = d.Close() }()
	return serve(cfg, d, counter, opt)
}

// serve runs socket + operator + stdio for an already-open daemon,
// then honors Grace once the stdio session ends.
func serve(cfg config.Config, d *daemon.Daemon, counter *sessionCounter, opt Options) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- d.Serve(cfg.UDSPath) }()

	op, opErr := d.ServeOperator(cfg.OpUDSPath)
	if opErr != nil {
		// Non-fatal: the operator channel is auxiliary (Windows UDS
		// length limits); losing it must not kill memory service.
		opt.Logf("engram: operator channel unavailable at %s: %v", cfg.OpUDSPath, opErr)
	} else {
		defer op.Stop()
	}

	if err := waitSock(cfg.UDSPath, 10*time.Second); err != nil {
		d.Stop()
		return err
	}
	c, err := goClient.Dial(cfg.UDSPath)
	if err != nil {
		d.Stop()
		return err
	}
	shimErr := make(chan error, 1)
	go func() { shimErr <- mcpshim.New(c).Serve(opt.Stdin, opt.Stdout) }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var shimResult error
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		_ = c.Close()
		d.Stop()
		return err
	case err := <-shimErr:
		shimResult = err
	}
	_ = c.Close()
	if shimResult != nil {
		d.Stop()
		return shimResult
	}
	if opt.Grace > 0 {
		if err := drain(counter, opt.Grace, serveErr, ctx); err != nil {
			d.Stop()
			return err
		}
	}
	d.Stop()
	return nil
}

// drain waits for the last other session to disappear, then for the
// full Grace period with no session attached. A new session resets the
// clock; a dead socket or a signal ends the wait immediately.
func drain(counter *sessionCounter, grace time.Duration, serveErr <-chan error, ctx context.Context) error {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	var idleSince time.Time
	for {
		if counter.live() == 0 {
			if idleSince.IsZero() {
				idleSince = time.Now()
			}
			if time.Since(idleSince) >= grace {
				return nil
			}
		} else {
			idleSince = time.Time{}
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-serveErr:
			return err
		case <-t.C:
		}
	}
}

// dialShim connects to the live holder and serves MCP over stdio.
func dialShim(cfg config.Config, opt Options) error {
	c, err := goClient.Dial(cfg.UDSPath)
	if err != nil {
		return err
	}
	defer c.Close()
	return mcpshim.New(c).Serve(opt.Stdin, opt.Stdout)
}

// live probes the socket with one real round trip. A present-but-dead
// socket dials fine and fails per-call, so only an ANSWER counts
// (ABSTAIN is an answer).
func live(sock string) bool {
	if _, err := os.Stat(sock); err != nil {
		return false
	}
	c, err := goClient.Dial(sock)
	if err != nil {
		return false
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _, err = c.Recall(ctx, []string{"engram-holder-probe"}, 1, "system")
	return err == nil
}

// waitLive polls live() until it answers or the deadline passes.
func waitLive(sock string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if live(sock) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(DialRetryInterval)
	}
}

// waitSock polls for the socket file; bounded, never forever.
func waitSock(sock string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(sock); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("socket %s never appeared", sock)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// storeLocked reports whether err is badger's directory-lock conflict.
// Matched on badger's fixed message (pinned v4.9.6); truth.Open and
// daemon.Open wrap it string-preservingly.
func storeLocked(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Another process is using this Badger database")
}

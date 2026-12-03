// Command engramd runs the Engram memory daemon (P6 — BUILD-RANKS E;
// Q1 adds the MCP modes; R0 adds holder takeover to --mcp).
//
// Three modes, one binary:
//
//	engramd               serve the UDS socket only (no-MCP users; stdout clean)
//	engramd --mcp         stdio MCP translator: connects to a live holder,
//	                      or — when none answers — becomes the holder
//	                      (same Open→Serve path as --both; lock-gated;
//	                      losing the store race falls back to dialing)
//	engramd --both        co-start: one process opens the store once and
//	                      serves socket + stdio together (one command start)
//
// Thin shell by design: flags, config, open/dial, serve to signal or
// stdio EOF, drain, close. Zero domain logic. The host owns the clock
// and the lifecycle; this binary never schedules itself (FR10).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	goClient "engram/client/go"
	"engram/internal/config"
	"engram/internal/daemon"
	"engram/internal/holder"
	"engram/internal/mcpshim"
	"engram/internal/version"
)

func main() {
	if err := run(); err != nil {
		log.Printf("engramd: %v", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "TOML config path (empty = defaults + ENGRAM_* env)")
	mcp := flag.Bool("mcp", false, "stdio MCP shim only (dials a live socket, opens no store)")
	both := flag.Bool("both", false, "co-start: serve socket + stdio MCP in one process")
	tick := flag.Int64("tick", -1, "one-shot maintenance tick N via the live socket (daemon must run; prints counts)")
	showVersion := flag.Bool("version", false, "print the build version and exit")
	flag.Parse()
	if *showVersion {
		printVersion()
		return nil
	}
	modes := 0
	for _, on := range []bool{*mcp, *both, *tick >= 0} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		return fmt.Errorf("--mcp, --both, and --tick are exclusive")
	}
	switch {
	case *mcp:
		return runShim(*configPath)
	case *both:
		return runBoth(*configPath)
	case *tick >= 0:
		return runTick(*configPath, *tick)
	default:
		return runServe(*configPath)
	}
}

// printVersion is the one stdout write in this package outside the
// tick verb: --version is a product answer, never protocol noise.
func printVersion() {
	fmt.Println(version.Get().String())
}

// runServe is the P6 serve-only path, unchanged.
func runServe(configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	d, err := daemon.Open(cfg)
	if err != nil {
		return err
	}
	defer func() {
		_ = d.Close()
	}()
	// Read-only operator channel (OP-CHANNEL-SPEC §1): same process,
	// same store, same single writer. A bind failure is loud but not
	// fatal: Windows caps UDS paths near 108 chars, and losing memory
	// service over an auxiliary read surface would be worse than a
	// logged, dialable failure the CLI reports as unavailable.
	op, opErr := d.ServeOperator(cfg.OpUDSPath)
	if opErr != nil {
		log.Printf("engramd: operator channel unavailable at %s: %v", cfg.OpUDSPath, opErr)
	} else {
		defer op.Stop()
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() {
		errCh <- d.Serve(cfg.UDSPath)
	}()
	select {
	case <-ctx.Done():
	case err := <-errCh:
		return err
	}
	d.Stop()
	if err := <-errCh; err != nil {
		return err
	}
	return nil
}

// runShim is --mcp: the shared holder lifecycle with grace 0. Grace 0
// preserves engramd's historical behavior — the process exits as soon
// as its own stdio session ends; only `engram mcp` waits for other
// sessions.
func runShim(configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	return holder.Serve(cfg, holder.Options{Grace: 0})
}

// runBoth is the Q1 co-start rule: one process, one store open, socket
// plus stdio together. Ends on stdio EOF (host disconnect) or signal.
func runBoth(configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	d, err := daemon.Open(cfg)
	if err != nil {
		return err
	}
	defer func() {
		_ = d.Close()
	}()
	return holderServe(cfg, d)
}

// holderServe runs the socket+stdio loop for an already-open daemon —
// shared verbatim by --both and the takeover winner in runShim.
func holderServe(cfg config.Config, d *daemon.Daemon) error {
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- d.Serve(cfg.UDSPath)
	}()
	// The holder also serves the read-only operator channel (SPEC §1).
	// Non-fatal on failure: see runServe's note (Windows UDS length).
	op, opErr := d.ServeOperator(cfg.OpUDSPath)
	if opErr != nil {
		log.Printf("engramd: operator channel unavailable at %s: %v", cfg.OpUDSPath, opErr)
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
	defer c.Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	shimErr := make(chan error, 1)
	go func() {
		shimErr <- mcpshim.New(c).Serve(os.Stdin, os.Stdout)
	}()
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		d.Stop()
		return err
	case err := <-shimErr:
		if err != nil {
			d.Stop()
			return err
		}
	}
	d.Stop()
	return nil
}

// runTick runs one maintenance tick through the LIVE daemon's socket
// (Q2 dogfood trigger). It deliberately dials instead of opening the
// store: a second store open on the same DataDir would hit the Badger
// directory lock, and bypassing the server would skip its FR16
// threshold refresh. Single writer preserved by construction.
func runTick(configPath string, tick int64) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfg.UDSPath); err != nil {
		return fmt.Errorf("tick: no live socket at %s: %w", cfg.UDSPath, err)
	}
	c, err := goClient.Dial(cfg.UDSPath)
	if err != nil {
		return err
	}
	defer c.Close()
	cons, pruned, err := c.Consolidate(context.Background(), tick)
	if err != nil {
		return err
	}
	fmt.Printf("tick=%d consolidated=%d pruned=%d\n", tick, cons, pruned)
	return nil
}

// waitSock polls for the socket file (same discipline as the daemon
// test harness — bounded, never forever).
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

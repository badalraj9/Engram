package cli

import (
	"context"
	"os"
	"time"

	"engram/internal/holder"
)

// mcpGrace is how long `engram mcp` keeps the holder alive after its
// own host session ends, so the next host can attach without paying a
// store open (owner ruling 2026-11-22).
const mcpGrace = 30 * time.Second

// runMCP is the host entry point: stdio JSON-RPC on the process's
// real stdin/stdout, holder lifecycle on the data dir. Nothing but
// JSON-RPC may ever reach stdout; usage and errors go elsewhere.
func runMCP(a *App, ctx context.Context, args []string) error {
	fs := a.flagset("mcp")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return usagef("%v", err)
	}
	if err := a.afterFlags(); err != nil {
		return err
	}
	if len(pos) != 0 {
		return usagef("mcp takes no arguments")
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	return holder.Serve(cfg, holder.Options{
		Grace:  mcpGrace,
		Stdin:  os.Stdin,
		Stdout: a.Stdout,
	})
}

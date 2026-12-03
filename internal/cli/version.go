package cli

import (
	"context"
	"fmt"

	"engram/internal/version"
)

// runVersion answers "which build is this?" - the setup preflight's
// version-mismatch check compares the same Info from both binaries.
func runVersion(a *App, ctx context.Context, args []string) error {
	fs := a.flagset("version")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return usagef("%v", err)
	}
	if err := a.afterFlags(); err != nil {
		return err
	}
	if len(pos) != 0 {
		return usagef("version takes no arguments")
	}
	info := version.Get()
	if a.JSON {
		return writeJSON(a.Stdout, info)
	}
	fmt.Fprintln(a.Stdout, info.String())
	return nil
}

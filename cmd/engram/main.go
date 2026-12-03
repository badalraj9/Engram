// Command engram is the operator surface (BUILD-PLAN "Operator
// surface"): one binary, explicit commands, no TTY inference. It
// never opens the store - the holder is the one writer. All behavior
// lives in internal/cli so the same code is testable in-process.
package main

import (
	"context"
	"os"

	"engram/internal/cli"
)

func main() {
	os.Exit(cli.RunWithInput(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

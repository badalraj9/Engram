// Package cli is the engram operator surface (BUILD-PLAN "Operator
// surface", STEP 3): argument parsing, transport selection, exit
// codes and rendering. It never opens the store - the holder is the
// one writer - and it never invents an answer: a read that cannot
// reach the holder fails loud with the path it tried.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"engram/internal/config"
	"engram/internal/version"
)

// Exit codes (owner ruling 2026-11-22): 0 success including ABSTAIN
// (an accurate answer, not a failure), 1 a failed read or write, 2 a
// usage error, 3 no holder or no operator channel.
const (
	ExitOK          = 0
	ExitError       = 1
	ExitUsage       = 2
	ExitUnreachable = 3
)

// DefaultTimeout bounds every dial and every call. A local socket
// answers in milliseconds; ten seconds is a stuck-holder ceiling,
// not a performance budget.
const DefaultTimeout = 10 * time.Second

// App is one invocation's environment. Tests drive it through Run;
// nothing here reaches os.Stdout/os.Stdin directly.
type App struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	// ConfigPath is --config ("" = defaults + ENGRAM_* env, exactly
	// what the daemon does).
	ConfigPath string
	// JSON selects machine output.
	JSON bool
	// Timeout bounds each dial and call.
	Timeout time.Duration

	// The config is loaded at most once per invocation; a bad config
	// is exit 1, never "unreachable".
	cfg       config.Config
	cfgErr    error
	cfgLoaded bool
}

// verbFunc runs one command. Run maps its error to an exit code:
// *usageError -> 2, *unreachableError -> 3, anything else -> 1.
type verbFunc func(a *App, ctx context.Context, args []string) error

// flagset builds a verb's flag set. The global flags are bound again
// here so `engram status --json` and `engram --json status` are the
// same invocation; help output is suppressed because usage is Run's
// job.
func (a *App) flagset(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("engram "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&a.JSON, "json", a.JSON, "machine-readable JSON on stdout")
	fs.StringVar(&a.ConfigPath, "config", a.ConfigPath, "TOML config path")
	fs.DurationVar(&a.Timeout, "timeout", a.Timeout, "deadline for each dial and call")
	return fs
}

// afterFlags re-checks global values a verb-level flag may have
// overwritten.
func (a *App) afterFlags() error {
	if a.Timeout <= 0 {
		return usagef("--timeout must be positive")
	}
	return nil
}

// parseAnywhere parses flags wherever they appear, so
// `engram recall pump --json` and `engram recall --json pump` are the
// same invocation. The flag package stops at the first positional;
// this helper peels flags out, keeps positionals in order, and honors
// `--` as "everything after is positional".
func parseAnywhere(fs *flag.FlagSet, args []string) ([]string, error) {
	flags := make([]string, 0, len(args))
	pos := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			pos = append(pos, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name = name[:eq]
		}
		flags = append(flags, arg)
		if f := fs.Lookup(name); f != nil && !isBoolFlag(f) && !strings.Contains(arg, "=") {
			if i+1 >= len(args) {
				return nil, fmt.Errorf("flag %s needs a value", arg)
			}
			i++
			flags = append(flags, args[i])
		}
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return pos, nil
}

// boolFlag mirrors the flag package's unexported marker interface.
func isBoolFlag(f *flag.Flag) bool {
	bf, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && bf.IsBoolFlag()
}

// Run is the one entry point: parse global flags, dispatch the verb,
// return the process exit code. It writes only through stdout and
// stderr.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return RunWithInput(ctx, args, strings.NewReader(""), stdout, stderr)
}

// RunWithInput supplies setup's input explicitly. No command infers a mode
// from terminal state; Run remains available for existing read-only callers.
func RunWithInput(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &App{Stdin: stdin, Stdout: stdout, Stderr: stderr, Timeout: DefaultTimeout}
	fs := flag.NewFlagSet("engram", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // usage is printed where Run decides
	fs.StringVar(&a.ConfigPath, "config", "", "TOML config path (empty = defaults + ENGRAM_* env)")
	fs.BoolVar(&a.JSON, "json", false, "machine-readable JSON on stdout")
	fs.DurationVar(&a.Timeout, "timeout", DefaultTimeout, "deadline for each dial and call")
	showVersion := fs.Bool("version", false, "print the build version and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.usage(fs, a.Stdout)
			return ExitOK
		}
		fmt.Fprintln(a.Stderr, "engram:", err)
		a.usage(fs, a.Stderr)
		return ExitUsage
	}
	if *showVersion {
		fmt.Fprintln(a.Stdout, version.Get().String())
		return ExitOK
	}
	if a.Timeout <= 0 {
		fmt.Fprintln(a.Stderr, "engram: --timeout must be positive")
		return ExitUsage
	}
	rest := fs.Args()
	if len(rest) == 0 {
		a.usage(fs, a.Stderr)
		return ExitUsage
	}
	name := rest[0]
	if name == "help" {
		a.usage(fs, a.Stdout)
		return ExitOK
	}
	verb, ok := verbs[name]
	if !ok {
		fmt.Fprintf(a.Stderr, "engram: unknown command %q\n", name)
		a.usage(fs, a.Stderr)
		return ExitUsage
	}
	if err := verb(a, ctx, rest[1:]); err != nil {
		fmt.Fprintf(a.Stderr, "engram %s: %v\n", name, err)
		return exitCode(err)
	}
	return ExitOK
}

// usage prints the contract. Commands come from the table, so help
// can never advertise a verb that does not exist.
func (a *App) usage(fs *flag.FlagSet, w io.Writer) {
	fmt.Fprintln(w, "engram - operator surface for the local Engram memory service")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "usage:")
	fmt.Fprintln(w, "  engram [--config path] [--json] [--timeout duration] <command> [arguments]")
	fmt.Fprintln(w, "  engram recall <terms...> [--caller-tier user] [--budget 10] [--why] [--json]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  help    show this help")
	names := make([]string, 0, len(verbs))
	for n := range verbs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "  %s\n", n)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "flags:")
	fs.SetOutput(w)
	fs.PrintDefaults()
	fs.SetOutput(io.Discard)
}

// usageError is a caller mistake: exit 2, never a daemon error.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// usagef builds a usage error for a verb's own argument checks.
func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// exitCode is the single mapping from an error to the process code.
func exitCode(err error) int {
	var ue *usageError
	if errors.As(err, &ue) {
		return ExitUsage
	}
	var re *unreachableError
	if errors.As(err, &re) {
		return ExitUnreachable
	}
	return ExitError
}

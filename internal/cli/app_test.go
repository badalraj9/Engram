package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// runCLI drives Run like main does, with captured writers.
func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

// TestRun_HelpExitsZeroOnStdout pins the contract: --help is not an
// error, and usage goes to stdout so `engram --help | less` works.
func TestRun_HelpExitsZeroOnStdout(t *testing.T) {
	code, out, errb := runCLI(t, "--help")
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}
	if !strings.Contains(out, "usage:") || !strings.Contains(out, "engram") {
		t.Fatalf("stdout missing usage: %q", out)
	}
	if errb != "" {
		t.Fatalf("stderr must stay empty on --help: %q", errb)
	}
}

// TestRun_NoArgsIsUsageError pins the no-argument contract: usage on
// stderr, exit 2. A CI caller must never get a silent success.
func TestRun_NoArgsIsUsageError(t *testing.T) {
	code, out, errb := runCLI(t)
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d", code, ExitUsage)
	}
	if out != "" {
		t.Fatalf("stdout must stay empty: %q", out)
	}
	if !strings.Contains(errb, "usage:") {
		t.Fatalf("stderr missing usage: %q", errb)
	}
}

// TestRun_UnknownCommandExits2: a verb that does not exist is refused
// by name, never treated as a write op or silently accepted.
func TestRun_UnknownCommandExits2(t *testing.T) {
	code, out, errb := runCLI(t, "nope")
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d", code, ExitUsage)
	}
	if out != "" {
		t.Fatalf("stdout must stay empty: %q", out)
	}
	if !strings.Contains(errb, `unknown command "nope"`) {
		t.Fatalf("stderr missing the refusal: %q", errb)
	}
}

// TestRun_BadFlagExits2: flag misuse is a usage error, not a crash.
func TestRun_BadFlagExits2(t *testing.T) {
	code, _, errb := runCLI(t, "--not-a-flag")
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(errb, "not-a-flag") {
		t.Fatalf("stderr must name the flag: %q", errb)
	}
}

// TestRun_NonPositiveTimeoutExits2: a zero timeout would mean "no
// deadline" in net terms; refuse it instead of hanging forever.
func TestRun_NonPositiveTimeoutExits2(t *testing.T) {
	code, _, errb := runCLI(t, "--timeout", "0", "status")
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d", code, ExitUsage)
	}
	if !strings.Contains(errb, "timeout") {
		t.Fatalf("stderr must name the flag: %q", errb)
	}
}

// TestRun_HelpVerbExitsZero: `engram help` is the same door as
// `--help`, on stdout, exit 0.
func TestRun_HelpVerbExitsZero(t *testing.T) {
	code, out, errb := runCLI(t, "help")
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d", code, ExitOK)
	}
	if !strings.Contains(out, "usage:") {
		t.Fatalf("stdout missing usage: %q", out)
	}
	if errb != "" {
		t.Fatalf("stderr must stay empty: %q", errb)
	}
}

// TestRun_UsageIsASCII pins the console-safety rule for chrome. Data
// from the store may be Unicode; labels and separators may not.
func TestRun_UsageIsASCII(t *testing.T) {
	_, out, _ := runCLI(t, "--help")
	for _, r := range out {
		if r > 127 {
			t.Fatalf("non-ASCII rune %q in usage", r)
		}
	}
}

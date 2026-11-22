package version

import "testing"

// TestInfo_String pins the one-line identity both binaries print.
func TestInfo_String(t *testing.T) {
	got := Info{Version: "0.1.0", Commit: "abc123def456", Date: "2026-11-22T00:00:00Z"}.String()
	want := "engram 0.1.0 (commit abc123def456, 2026-11-22T00:00:00Z)"
	if got != want {
		t.Fatalf("String = %q, want %q", got, want)
	}
}

// TestGet_DevDefault pins the unstamped build identity: tests run
// without -X, so the version is "dev" and commit/date are never empty.
func TestGet_DevDefault(t *testing.T) {
	info := Get()
	if info.Version != "dev" {
		t.Fatalf("Version = %q, want dev", info.Version)
	}
	if info.Commit == "" || info.Date == "" {
		t.Fatalf("identity must never be blank: %+v", info)
	}
}

// TestShortRev pins the abbreviation boundary.
func TestShortRev(t *testing.T) {
	if got := shortRev("0123456789abcdef"); got != "0123456789ab" {
		t.Fatalf("shortRev = %q", got)
	}
	if got := shortRev("abc"); got != "abc" {
		t.Fatalf("shortRev = %q", got)
	}
}

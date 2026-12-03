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

// TestCompare_EveryFieldCounts pins the owner ruling (2026-11-26,
// setup block): a difference in ANY of the three stamped values is a
// different build, not a commit-only comparison.
func TestCompare_EveryFieldCounts(t *testing.T) {
	base := Info{Version: "0.1.0", Commit: "abc123def456", Date: "2026-11-25T17:53:34Z"}
	if got := Compare(base, base); got != SameBuild {
		t.Fatalf("identical pair = %v, want same build", got)
	}
	cases := []struct {
		name  string
		other Info
	}{
		{"version", Info{Version: "0.1.1", Commit: base.Commit, Date: base.Date}},
		{"commit", Info{Version: base.Version, Commit: "ffffffffffff", Date: base.Date}},
		{"date", Info{Version: base.Version, Commit: base.Commit, Date: "2026-11-26T00:00:00Z"}},
		{"dirty tree", Info{Version: base.Version, Commit: base.Commit + "+dirty", Date: base.Date}},
	}
	for _, c := range cases {
		if got := Compare(base, c.other); got != DifferentBuild {
			t.Fatalf("%s differs: got %v, want different build", c.name, got)
		}
	}
}

// TestCompare_UnstampedIsNeverSame pins the other half: "dev", "none",
// "unknown", and an older holder's three empty strings are all
// CannotConfirm in both directions — never SameBuild.
func TestCompare_UnstampedIsNeverSame(t *testing.T) {
	stamped := Info{Version: "0.1.0", Commit: "abc123def456", Date: "2026-11-25T17:53:34Z"}
	unstamped := []Info{
		{Version: "dev", Commit: "abc123def456", Date: "2026-11-25T17:53:34Z"},
		{Version: "0.1.0", Commit: "none", Date: "2026-11-25T17:53:34Z"},
		{Version: "0.1.0", Commit: "abc123def456", Date: "unknown"},
		{},
	}
	for _, u := range unstamped {
		if u.Stamped() {
			t.Fatalf("%+v must not count as stamped", u)
		}
		if got := Compare(stamped, u); got != CannotConfirm {
			t.Fatalf("Compare(stamped, %+v) = %v, want cannot confirm", u, got)
		}
		if got := Compare(u, u); got != CannotConfirm {
			t.Fatalf("Compare(%+v, itself) = %v, want cannot confirm", u, got)
		}
	}
}

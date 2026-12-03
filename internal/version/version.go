// Package version carries the build identity of both binaries.
//
// Version is the only stamped value (release builds pass
// -X engram/internal/version.Version=<tag>); commit and date come
// from the Go toolchain's embedded VCS metadata, so a dev build
// reports the checkout it came from instead of a hand-typed string.
package version

import (
	"fmt"
	"runtime/debug"
)

// Version is set by the release build. Dev builds print "dev".
var Version = "dev"

// Info is the machine-readable identity (`engram version --json`).
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

// Get resolves the running binary's identity. Missing VCS metadata
// (a build from a tarball) degrades to "none"/"unknown", never a
// fabricated revision.
func Get() Info {
	info := Info{Version: Version, Commit: "none", Date: "unknown"}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if s.Value != "" {
				info.Commit = shortRev(s.Value)
			}
		case "vcs.time":
			if s.Value != "" {
				info.Date = s.Value
			}
		case "vcs.modified":
			if s.Value == "true" && info.Commit != "none" {
				info.Commit += "+dirty"
			}
		}
	}
	return info
}

// Stamped reports whether this identity came from a real build: the
// release stamp plus the toolchain's VCS revision and time. An older
// holder that predates the operator status build fields sends three
// empty strings - that is unstamped, not a build named "".
func (i Info) Stamped() bool {
	return i.Version != "" && i.Version != "dev" &&
		i.Commit != "" && i.Commit != "none" &&
		i.Date != "" && i.Date != "unknown"
}

// Agreement is the verdict when two build identities are compared.
type Agreement int

const (
	// CannotConfirm is the zero value and the safe answer: at least
	// one side is unstamped, so the pair is no evidence either way.
	CannotConfirm Agreement = iota
	// SameBuild: all three stamped values are equal.
	SameBuild
	// DifferentBuild: at least one stamped value differs.
	DifferentBuild
)

// Compare classifies two identities (owner ruling 2026-11-26, setup
// block): every field counts, not the commit alone - a re-tag keeps
// the commit but changes version, and a rebuild can keep version and
// date while carrying another commit. Unstamped on either side is
// CannotConfirm, never SameBuild.
func Compare(a, b Info) Agreement {
	if !a.Stamped() || !b.Stamped() {
		return CannotConfirm
	}
	if a.Version == b.Version && a.Commit == b.Commit && a.Date == b.Date {
		return SameBuild
	}
	return DifferentBuild
}

// String names the verdict so test failures and future logs read as
// words, not integers.
func (a Agreement) String() string {
	switch a {
	case SameBuild:
		return "same build"
	case DifferentBuild:
		return "different build"
	default:
		return "cannot confirm"
	}
}

// String is the one-line human form, identical in both binaries.
func (i Info) String() string {
	return fmt.Sprintf("engram %s (commit %s, %s)", i.Version, i.Commit, i.Date)
}

func shortRev(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

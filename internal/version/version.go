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

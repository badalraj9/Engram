// Package holder owns the "one memory service per data dir" lifecycle
// shared by `engram mcp` and `engramd --mcp`: probe for a live holder,
// win or lose the holder lock, serve socket + operator + stdio, and
// stop when the last MCP session is gone.
//
// The lock is an OS file lock, not a PID file: it is released by the
// kernel on process death (no stale-PID guessing), and the lock FILE
// is never deleted (deleting it would race a concurrent starter into
// believing the lock is free).
package holder

import (
	"fmt"
	"os"
	"path/filepath"
)

// lockName is the file the OS locks; it lives beside the store so a
// wiped data dir wipes the lock with it.
const lockName = "holder.lock"

// Lock is the held data-dir lock. Close releases it; process death
// releases it just the same.
type Lock struct{ f *os.File }

// Acquire takes the exclusive holder lock for dir. acquired=false
// means a live process already holds it — the caller must dial that
// holder instead of opening the store.
func Acquire(dir string) (*Lock, bool, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	path := filepath.Join(dir, lockName)
	f, ok, err := openLockFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("holder lock %s: %w", path, err)
	}
	if !ok {
		return nil, false, nil
	}
	return &Lock{f: f}, true, nil
}

// Close releases the lock. Safe on a nil Lock.
func (l *Lock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	return l.f.Close()
}

// Package config holds Engram's tunable constants (TECH-STACK §2.10).
//
// Everything the SRS flags as fit-not-guessed (beta, thresholds,
// dimension, caps, rate limits) lives here so it can be recalibrated
// without a rebuild.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Discover selects an explicit, nearest project, or per-user config for the
// operator CLI (BUILD-PLAN setup). Load itself retains legacy daemon semantics.
// An empty result means no file exists; callers may still use defaults/env.
func Discover(explicit string) (string, error) {
	if explicit != "" {
		return filepath.Abs(explicit)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	user, err := UserConfigPath()
	if err != nil {
		return "", err
	}
	return discoverAt(cwd, user)
}

func discoverAt(cwd, user string) (string, error) {
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, ".engram", "engram.toml")
		if found, err := configExists(path); found || err != nil {
			return path, err
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	if found, err := configExists(user); found || err != nil {
		return user, err
	}
	return "", nil
}

func configExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("config: %s is not a regular file", path)
	}
	return true, nil
}

// UserConfigPath is the canonical shared config; it is distinct from data.
func UserConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "engram", "engram.toml"), nil
}

// UserDataDir follows the owner-locked data locations, never UserCacheDir.
func UserDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return userDataDir(runtime.GOOS, home, os.Getenv("LOCALAPPDATA")), nil
}

func userDataDir(goos, home, local string) string {
	switch goos {
	case "windows":
		if local == "" {
			local = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(local, "engram")
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "engram")
	default:
		return filepath.Join(home, ".local", "share", "engram")
	}
}

// Config is the validated daemon configuration.
type Config struct {
	DataDir string
	// UDSPath is the holder's socket. Load derives it when no source
	// (file or env) sets one: <DataDir>/engram.sock — so pinning
	// ENGRAM_DATA_DIR alone moves the socket with the store (STEP 0
	// ruling: the data dir derives the socket, never the CWD). An
	// explicit uds_path from any source always wins verbatim.
	UDSPath string
	// OpUDSPath is the read-only operator channel socket
	// (docs/OP-CHANNEL-SPEC.md §1). Same derivation rule as UDSPath:
	// <DataDir>/engram-op.sock so it moves with the store; an
	// explicit op_uds_path from any source wins verbatim.
	OpUDSPath        string
	Beta             float64
	Dim              int
	WorkingCap       int
	AbstainThreshold float64
	TrustLow         float64
	TrustUser        float64
	TrustSystem      float64
	RateLimitPerSec  int
	CompactionGuard  bool
	// Operator surface (R0): the local panel. Port 0 = off (v1
	// default — today's behavior unchanged); a set port REQUIRES a
	// token (fail-closed: the panel never serves unauthenticated).
	PanelPort  int
	PanelToken string
}

// Default returns the v1 starting values (SRS FR6 beta ~ 0.5, d = 2048).
// UDSPath follows the derived shape (<DataDir>/engram.sock) so a
// hand-built Config is immediately valid; Load re-derives it against
// whatever data dir the file and env actually pinned.
func Default() Config {
	cfg := Config{
		DataDir:          "./engram-data",
		Beta:             0.5,
		Dim:              2048,
		WorkingCap:       64,
		AbstainThreshold: 0.5,
		TrustLow:         0.25,
		TrustUser:        1.0,
		TrustSystem:      1.5,
		RateLimitPerSec:  100,
		CompactionGuard:  true,
	}
	cfg.UDSPath = filepath.Join(cfg.DataDir, "engram.sock")
	cfg.OpUDSPath = filepath.Join(cfg.DataDir, "engram-op.sock")
	return cfg
}

// Validate rejects unusable configurations.
func (c Config) Validate() error {
	if strings.TrimSpace(c.DataDir) == "" {
		return errors.New("config: data_dir is required")
	}
	if strings.TrimSpace(c.UDSPath) == "" {
		return errors.New("config: uds_path is required")
	}
	if strings.TrimSpace(c.OpUDSPath) == "" {
		return errors.New("config: op_uds_path is required")
	}
	if c.Beta < 0 || c.Beta > 2 {
		return errors.New("config: beta must be in [0,2]")
	}
	if c.Dim <= 0 || c.Dim%64 != 0 {
		return errors.New("config: dim must be a positive multiple of 64")
	}
	if c.WorkingCap <= 0 {
		return errors.New("config: working_cap must be positive")
	}
	if c.AbstainThreshold < 0 {
		return errors.New("config: abstain_threshold must be >= 0 (FR6 score scale is unbounded)")
	}
	if c.TrustLow <= 0 || c.TrustUser <= 0 || c.TrustSystem <= 0 {
		return errors.New("config: trust weights must be positive")
	}
	if c.RateLimitPerSec <= 0 {
		return errors.New("config: rate_limit_per_sec must be positive")
	}
	if c.PanelPort < 0 || c.PanelPort > 65535 {
		return errors.New("config: panel_port must be 0 (off) or in [1,65535]")
	}
	if c.PanelPort != 0 && strings.TrimSpace(c.PanelToken) == "" {
		return errors.New("config: panel_port set requires panel_token (the panel never serves unauthenticated)")
	}
	return nil
}

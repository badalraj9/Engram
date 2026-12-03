package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"engram/internal/config"
)

// setupReport is also the read-only `setup --json` inspection shape. An
// installer must invoke interactive setup explicitly, outside the MCP stream.
type setupReport struct {
	Configured bool         `json:"configured"`
	ConfigPath string       `json:"config_path"`
	DataDir    string       `json:"data_dir"`
	Hosts      []hostChange `json:"hosts"`
}

func runSetup(a *App, ctx context.Context, args []string) error {
	fs := a.flagset("setup")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return usagef("%v", err)
	}
	if err := a.afterFlags(); err != nil {
		return err
	}
	if len(pos) != 0 {
		return usagef("setup takes no positional arguments")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	project, err := projectDir(cwd)
	if err != nil {
		return err
	}
	shared, err := config.UserConfigPath()
	if err != nil {
		return err
	}
	data, err := config.UserDataDir()
	if err != nil {
		return err
	}
	if a.JSON {
		path, err := config.Discover(a.ConfigPath)
		if err != nil {
			return err
		}
		report := setupReport{ConfigPath: shared, DataDir: data}
		if path != "" {
			stored, err := config.LoadStored(path)
			if err != nil {
				return err
			}
			report.Configured, report.ConfigPath, report.DataDir = true, path, stored.DataDir
		}
		report.Hosts, err = setupHosts(project, report.ConfigPath)
		if err != nil {
			return err
		}
		return writeJSON(a.Stdout, report)
	}

	fmt.Fprintln(a.Stdout, "Engram setup\nPersistent memory for your AI tools.")
	fmt.Fprintf(a.Stdout, "\n1  Choose where this memory belongs\n   1  This project   %s\n   2  Shared         Across projects for this user\n", project)
	input := a.Stdin
	if input == nil {
		input = strings.NewReader("")
	}
	in := bufio.NewReader(input)
	var scope string
	for {
		scope, err = setupLine(ctx, in, a.Stdout, "Scope [1 or 2, q to cancel]: ")
		if err != nil {
			return fmt.Errorf("setup cancelled before configuration was written: %w", err)
		}
		if scope == "q" {
			fmt.Fprintln(a.Stdout, "Setup cancelled. No configuration was changed.")
			return nil
		}
		if scope == "1" || scope == "2" {
			break
		}
		fmt.Fprintln(a.Stdout, "Choose 1 for this project or 2 for shared memory.")
	}
	path, label := shared, "Shared"
	if scope == "1" {
		path, data, label = filepath.Join(project, ".engram", "engram.toml"), filepath.Join(project, ".engram"), "This project"
	}
	if a.ConfigPath != "" {
		path, err = filepath.Abs(a.ConfigPath)
		if err != nil {
			return err
		}
	}
	cfg := config.Default()
	old, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	existing := readErr == nil
	if existing {
		cfg, err = config.LoadStored(path)
		if err != nil {
			return fmt.Errorf("existing configuration is invalid; it was not replaced: %w", err)
		}
		data = cfg.DataDir
		fmt.Fprintf(a.Stdout, "\nExisting configuration: %s\n", path)
	}
	fmt.Fprintln(a.Stdout, "\n2  Choose where memory is saved")
	chosen, err := setupLine(ctx, in, a.Stdout, fmt.Sprintf("Data directory [%s]: ", data))
	if err != nil {
		return fmt.Errorf("setup cancelled before configuration was written: %w", err)
	}
	if chosen != "" {
		data = chosen
	}
	data, err = filepath.Abs(data)
	if err != nil {
		return err
	}
	if existing && filepath.Clean(data) == filepath.Clean(cfg.DataDir) {
		if info, err := os.Stat(data); err != nil || !info.IsDir() {
			return fmt.Errorf("configured memory directory is missing at %s; restore it or choose a different location; existing history was not recreated", data)
		}
	}
	// A changed location is a new selection, never a migration. Preserve custom
	// sockets on an unchanged rerun; derive them when selecting another store.
	if !existing || filepath.Clean(data) != filepath.Clean(cfg.DataDir) {
		if existing {
			fmt.Fprintln(a.Stdout, "The selected location changes. Existing memory will not be moved.")
		}
		cfg.DataDir = data
		cfg.UDSPath = filepath.Join(data, "engram.sock")
		cfg.OpUDSPath = filepath.Join(data, "engram-op.sock")
	}
	if err := checkSetupConfig(cfg); err != nil {
		return err
	}
	if err := checkSetupHolder(ctx, a, cfg); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if scope == "1" {
		if err := ignoreProjectMemory(project); err != nil {
			return fmt.Errorf("could not protect project memory with .gitignore: %w", err)
		}
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	if !existing || cfgChanged(path, cfg) {
		// Detect a concurrent edit before replacing the config selected above.
		current, err := os.ReadFile(path)
		if existing && (err != nil || !bytes.Equal(current, old)) || !existing && !os.IsNotExist(err) {
			return fmt.Errorf("configuration changed during setup at %s; rerun setup", path)
		}
		if err := config.Write(path, cfg); err != nil {
			return err
		}
		fmt.Fprintln(a.Stdout, "\nConfiguration saved")
	} else {
		fmt.Fprintln(a.Stdout, "\nAlready configured")
	}
	fmt.Fprintf(a.Stdout, "  Scope    %s\n  Memory   %s\n  Config   %s\n", label, cfg.DataDir, path)
	if err := connectSetupHosts(ctx, a, in, project, path, scope == "1"); err != nil {
		return fmt.Errorf("Engram configuration is saved; host connection setup is unfinished: %w", err)
	}
	fmt.Fprintln(a.Stdout, "\nConfigured. Host connection has not been verified yet.")
	fmt.Fprintln(a.Stdout, "  Reopen your assistant and enable its Engram connection.")
	fmt.Fprintln(a.Stdout, "  Ask it to remember a project fact, then recall it in a fresh conversation.")
	fmt.Fprintln(a.Stdout, "  Call consolidate at session start using a tick greater than the last accepted tick.")
	fmt.Fprintln(a.Stdout, "\nEngram starts with a connected host. After the last connection ends,")
	fmt.Fprintln(a.Stdout, "it waits 30 seconds and stops. Saved memory remains on disk.")
	return nil
}

func setupLine(ctx context.Context, in *bufio.Reader, out io.Writer, prompt string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := fmt.Fprint(out, prompt); err != nil {
		return "", err
	}
	line, err := in.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func projectDir(cwd string) (string, error) {
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if filepath.Dir(dir) == dir {
			return cwd, nil
		}
	}
}

func cfgChanged(path string, cfg config.Config) bool {
	stored, err := config.LoadStored(path)
	return err != nil || stored != cfg
}

func checkSetupConfig(cfg config.Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	// Bounds follow the target platform's sockaddr_un path field, reserving
	// its terminating NUL (Go syscall definitions: 108, Darwin 104 bytes).
	limit := socketPathLimit(runtime.GOOS)
	for _, path := range []string{cfg.UDSPath, cfg.OpUDSPath} {
		if strings.ContainsRune(path, 0) || len([]byte(path)) > limit {
			return fmt.Errorf("socket path cannot be used: %s; choose a shorter memory directory (maximum %d path bytes)", path, limit)
		}
	}
	for key, expected := range map[string]string{
		"ENGRAM_DATA_DIR": cfg.DataDir, "ENGRAM_UDS_PATH": cfg.UDSPath, "ENGRAM_OP_UDS_PATH": cfg.OpUDSPath,
	} {
		if value, set := os.LookupEnv(key); set && filepath.Clean(value) != filepath.Clean(expected) {
			return fmt.Errorf("%s overrides this selection with %q; change or unset it before setup (environment still wins)", key, value)
		}
	}
	if info, err := os.Stat(cfg.DataDir); err == nil && !info.IsDir() {
		return fmt.Errorf("memory location is a file: %s", cfg.DataDir)
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func socketPathLimit(goos string) int {
	if goos == "darwin" {
		return 103
	}
	return 107
}

func ignoreProjectMemory(project string) error {
	path := filepath.Join(project, ".gitignore")
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, line := range strings.Split(string(old), "\n") {
		if strings.TrimSpace(line) == ".engram/" || strings.TrimSpace(line) == "/.engram/" {
			return nil
		}
	}
	eol := "\n"
	if bytes.Contains(old, []byte("\r\n")) {
		eol = "\r\n"
	}
	body := append([]byte(nil), old...)
	if len(body) > 0 && body[len(body)-1] != '\n' {
		body = append(body, eol...)
	}
	body = append(body, ".engram/"+eol...)
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return config.WriteAtomic(path, body, mode)
}

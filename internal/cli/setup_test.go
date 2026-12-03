package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"engram/internal/config"
)

func setupEnv(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	home, project := filepath.Join(root, "h"), filepath.Join(root, "p")
	for _, dir := range []string{home, project} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The temporary project is itself a repository boundary. Without this,
	// tests rooted in the workspace can walk up into the real checkout.
	if err := os.Mkdir(filepath.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ENGRAM_DATA_DIR", "ENGRAM_UDS_PATH", "ENGRAM_OP_UDS_PATH", "OPENCODE_CONFIG"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", filepath.Join(root, "c"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "l"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "c"))
	t.Chdir(project)
	return home, project
}

func runSetupInput(input string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := RunWithInput(context.Background(), append([]string{"setup"}, args...), strings.NewReader(input), &out, &errb)
	return code, out.String(), errb.String()
}

// BUILD-PLAN setup: one scoped config, private project data, precise host
// preview, then idempotent rerun. No store is opened and no fact is fabricated.
func TestSetupFlow(t *testing.T) {
	_, project := setupEnv(t)
	ignore := filepath.Join(project, ".gitignore")
	if err := os.WriteFile(ignore, []byte("existing\r\nlast"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errb := runSetupInput("1\n\ny\n")
	if code != ExitOK {
		t.Fatalf("exit=%d stderr=%s\n%s", code, errb, out)
	}
	for _, want := range []string{"Engram setup", "Configuration saved", "Claude Code", "OpenCode", "--config", "Host connection has not been verified", "30 seconds"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	path := filepath.Join(project, ".engram", "engram.toml")
	cfg, err := config.LoadStored(path)
	if err != nil || cfg.DataDir != filepath.Join(project, ".engram") {
		t.Fatalf("stored=%+v err=%v", cfg, err)
	}
	if !strings.HasPrefix(cfg.DataDir, project+string(os.PathSeparator)) {
		t.Fatal("setup escaped the temporary repository")
	}
	before, _ := os.ReadFile(path)
	beforeIgnore, _ := os.ReadFile(ignore)
	if string(beforeIgnore) != "existing\r\nlast\r\n.engram/\r\n" {
		t.Fatalf("ignore bytes = %q", beforeIgnore)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "MANIFEST")); !os.IsNotExist(err) {
		t.Fatal("setup must not open a Badger store")
	}
	code, out, errb = runSetupInput("1\n\n")
	if code != ExitOK || !strings.Contains(out, "Already configured") {
		t.Fatalf("rerun exit=%d err=%s\n%s", code, errb, out)
	}
	after, _ := os.ReadFile(path)
	afterIgnore, _ := os.ReadFile(ignore)
	if !bytes.Equal(before, after) || !bytes.Equal(beforeIgnore, afterIgnore) {
		t.Fatal("rerun rewrote an unchanged config or ignore file")
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "engram.sock")); !os.IsNotExist(err) {
		t.Fatal("setup left a service running")
	}
}

func TestSetupShared(t *testing.T) {
	_, project := setupEnv(t)
	code, out, errb := runSetupInput("2\n\nn\n")
	if code != ExitOK {
		t.Fatalf("exit=%d err=%s\n%s", code, errb, out)
	}
	path, _ := config.UserConfigPath()
	data, _ := config.UserDataDir()
	cfg, err := config.LoadStored(path)
	if err != nil || cfg.DataDir != data {
		t.Fatalf("shared=%+v, %v", cfg, err)
	}
	for _, p := range []string{filepath.Join(project, ".engram"), filepath.Join(project, ".gitignore")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("shared setup changed project path %s", p)
		}
	}
}

func TestSetupCancel(t *testing.T) {
	_, project := setupEnv(t)
	for _, input := range []string{"", "1\n", "q\n"} {
		_, out, _ := runSetupInput(input)
		if strings.Contains(out, "Configuration saved") {
			t.Fatal("cancel claimed saved configuration")
		}
		entries, _ := os.ReadDir(project)
		if len(entries) != 1 || entries[0].Name() != ".git" {
			t.Fatal("cancel before directory acceptance changed the project")
		}
	}
	t.Setenv("ENGRAM_DATA_DIR", "other-memory")
	code, out, errb := runSetupInput("1\n\n")
	if code != ExitError || !strings.Contains(errb, "environment still wins") {
		t.Fatalf("override exit=%d err=%s\n%s", code, errb, out)
	}
	entries, _ := os.ReadDir(project)
	if len(entries) != 1 || entries[0].Name() != ".git" {
		t.Fatal("conflicting override created project data")
	}
}

func TestSetupJSON(t *testing.T) {
	_, project := setupEnv(t)
	code, out, errb := runSetupInput("", "--json")
	var got setupReport
	if code != ExitOK || json.Unmarshal([]byte(out), &got) != nil || got.Configured || len(got.Hosts) != 2 {
		t.Fatalf("json exit=%d err=%s body=%s", code, errb, out)
	}
	entries, _ := os.ReadDir(project)
	if len(entries) != 1 || entries[0].Name() != ".git" {
		t.Fatal("JSON inspection must not configure the project")
	}
}

// BUILD-PLAN setup: configured-but-missing data is not silently re-created
// by `engram mcp` or another ordinary command.
func TestSetupMissing(t *testing.T) {
	_, project := setupEnv(t)
	cfg := config.Default()
	cfg.DataDir = filepath.Join(project, "absent")
	path := filepath.Join(project, ".engram", "engram.toml")
	if err := config.Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	code, _, errb := runCLI(t, "mcp")
	if code != ExitError || !strings.Contains(errb, "history is not recreated") {
		t.Fatalf("exit=%d stderr=%s", code, errb)
	}
	if _, err := os.Stat(cfg.DataDir); !os.IsNotExist(err) {
		t.Fatal("ordinary command recreated missing memory")
	}
	code, _, errb = runSetupInput("1\n\n")
	if code != ExitError || !strings.Contains(errb, "history was not recreated") {
		t.Fatalf("setup exit=%d stderr=%s", code, errb)
	}
}

// BUILD-PLAN setup: both sides of the sockaddr path cap, measured in bytes.
func TestSetupSocketCap(t *testing.T) {
	setupEnv(t)
	for _, goos := range []string{"windows", "linux", "darwin"} {
		want := 107
		if goos == "darwin" {
			want = 103
		}
		if got := socketPathLimit(goos); got != want {
			t.Fatalf("%s limit=%d", goos, got)
		}
	}
	cfg := config.Default()
	limit := socketPathLimit(runtime.GOOS)
	for _, size := range []int{limit, limit + 1} {
		cfg.UDSPath, cfg.OpUDSPath = strings.Repeat("x", size), strings.Repeat("y", size)
		err := checkSetupConfig(cfg)
		if (err != nil) != (size > limit) {
			t.Fatalf("%d bytes: %v", size, err)
		}
	}
}

func TestSetupStale(t *testing.T) {
	_, project := setupEnv(t)
	cfg := config.Default()
	cfg.DataDir = project
	cfg.UDSPath, cfg.OpUDSPath = filepath.Join(project, "s"), filepath.Join(project, "o")
	for _, p := range []string{cfg.OpUDSPath, filepath.Join(project, "holder.lock")} {
		if err := os.WriteFile(p, []byte("leftover"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Timeout: DefaultTimeout}
	if err := checkSetupHolder(context.Background(), a, cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "may be left over") || !strings.Contains(out.String(), "does not identify an owner") {
		t.Fatalf("preflight invented or omitted lock/socket facts: %s", out.String())
	}
	for _, p := range []string{cfg.OpUDSPath, filepath.Join(project, "holder.lock")} {
		b, err := os.ReadFile(p)
		if err != nil || string(b) != "leftover" {
			t.Fatal("preflight changed an existing socket/lock file")
		}
	}
}

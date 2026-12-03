package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// BUILD-PLAN setup: host edits preserve other settings and MCP servers across
// Claude Code, existing OpenCode V1, and existing OpenCode V2 schemas.
func TestHostMerge(t *testing.T) {
	for _, tc := range []struct{ name, container, body string }{
		{"Claude Code", "mcpServers", `{"other":{"value":9007199254740993},"mcpServers":{"keep":{"command":"keep"}}}`},
		{"OpenCode", "mcp", `{"theme":"mine","mcp":{"keep":{"type":"local","command":["keep"]}}}`},
		{"OpenCode", "mcp", `{"theme":"mine","mcp":{"timeout":1234,"servers":{"keep":{"type":"local","command":["keep"]}}}}`},
	} {
		path := filepath.Join(t.TempDir(), "host.json")
		old := []byte(tc.body)
		if err := os.WriteFile(path, old, 0o600); err != nil {
			t.Fatal(err)
		}
		entry := map[string]any{"command": []string{`C:\Program Files\Engram\engram.exe`, "mcp", "--config", `C:\memory #1\engram.toml`}, "type": "local"}
		p, err := planHostChange(tc.name, path, tc.container, entry)
		if err != nil || !p.Editable {
			t.Fatalf("%s: %+v %v", tc.name, p, err)
		}
		if !bytes.Contains(p.after, []byte(`"keep"`)) || !bytes.Contains(p.after, []byte(`"other"`)) && tc.name == "Claude Code" {
			t.Fatalf("other entries lost: %s", p.after)
		}
		if tc.name == "Claude Code" && !bytes.Contains(p.after, []byte("9007199254740993")) {
			t.Fatal("unrelated integer lost precision")
		}
		if strings.Contains(tc.body, "timeout") && !bytes.Contains(p.after, []byte("1234")) {
			t.Fatal("V2 MCP options lost")
		}
		backup, err := applyHostChange(p, backupHost)
		if err != nil {
			t.Fatal(err)
		}
		copied, _ := os.ReadFile(backup)
		if !bytes.Equal(copied, old) {
			t.Fatal("backup must preserve the exact previous bytes")
		}
		got, _ := os.ReadFile(path)
		if !json.Valid(got) || !bytes.Equal(got, p.after) {
			t.Fatalf("bad merged JSON: %s", got)
		}
		again, err := planHostChange(tc.name, path, tc.container, entry)
		if err != nil || !again.Unchanged {
			t.Fatalf("same registration must be a no-op: %+v %v", again, err)
		}
	}
}

func TestHostRefuse(t *testing.T) {
	for _, body := range []string{
		"{ // retain this comment\n\"mcpServers\": {}\n}",
		`{"same":1,"same":2}`, `{"mcpServers":null}`, `{"mcpServers":[]}`,
	} {
		path := filepath.Join(t.TempDir(), "host.jsonc")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := planHostChange("Claude Code", path, "mcpServers", map[string]any{"command": "engram"})
		if err != nil || p.Editable {
			t.Fatalf("unsupported config must stay manual: %+v %v", p, err)
		}
		if _, err := applyHostChange(p, backupHost); err == nil {
			t.Fatal("unsupported edit must be refused")
		}
		got, _ := os.ReadFile(path)
		if string(got) != body {
			t.Fatal("unsupported host config was rewritten")
		}
	}
	path := filepath.Join(t.TempDir(), "absent.json")
	p, err := planHostChange("OpenCode", path, "mcp", map[string]any{"type": "local", "command": []string{"engram"}})
	if err != nil || p.Editable || !strings.Contains(p.Note, "V2 example") {
		t.Fatalf("absent host config cannot establish OpenCode version: %+v %v", p, err)
	}
}

func TestHostBackupFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "host.json")
	old := []byte(`{"mcpServers":{}}`)
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := planHostChange("Claude Code", path, "mcpServers", map[string]any{"command": "engram"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = applyHostChange(p, func(string, []byte) (string, error) { return "", errors.New("backup denied") })
	if err == nil {
		t.Fatal("backup failure must stop the edit")
	}
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, old) {
		t.Fatal("backup failure changed host config")
	}
	changed := []byte(`{"mcpServers":{},"concurrent":"edit"}`)
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := applyHostChange(p, backupHost); err == nil {
		t.Fatal("changed-after-preview host file must be refused")
	}
	got, _ = os.ReadFile(path)
	if !bytes.Equal(got, changed) {
		t.Fatal("concurrent edit was overwritten")
	}
}

func TestHostDecline(t *testing.T) {
	home, _ := setupEnv(t)
	path := filepath.Join(home, ".claude.json")
	old := []byte(`{"other":"keep"}`)
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errb := runSetupInput("2\n\nn\n")
	if code != ExitOK || !strings.Contains(out, "Skipped") {
		t.Fatalf("decline exit=%d err=%s\n%s", code, errb, out)
	}
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, old) {
		t.Fatal("declining must not rewrite host config")
	}
	backups, _ := filepath.Glob(path + ".engram-backup-*")
	if len(backups) != 0 {
		t.Fatal("declining must not create backups")
	}
}

func TestHostPaths(t *testing.T) {
	home, project := setupEnv(t)
	plans, err := setupHostsForScope(project, filepath.Join(project, ".engram", "engram.toml"), true)
	if err != nil || len(plans) != 2 {
		t.Fatalf("plans=%+v %v", plans, err)
	}
	if plans[0].Path != filepath.Join(project, ".mcp.json") || plans[1].Path != filepath.Join(project, "opencode.json") {
		t.Fatalf("wrong project paths: %+v", plans)
	}
	for _, p := range plans {
		if !json.Valid(p.Entry) || !bytes.Contains(p.Entry, []byte("--config")) {
			t.Fatalf("invalid host entry: %s", p.Entry)
		}
	}
	plans, err = setupHostsForScope(project, filepath.Join(home, "config.toml"), false)
	if err != nil || plans[0].Path != filepath.Join(home, ".claude.json") {
		t.Fatalf("wrong shared path: %+v %v", plans, err)
	}
	// An explicit JSON inspection never asks to change a host config.
	var out, stderr bytes.Buffer
	if code := RunWithInput(context.Background(), []string{"setup", "--json"}, strings.NewReader(""), &out, &stderr); code != ExitOK {
		t.Fatalf("json exit=%d err=%s", code, &stderr)
	}
}

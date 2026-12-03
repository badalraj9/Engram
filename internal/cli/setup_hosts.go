package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"engram/internal/config"
)

// This is the sole path/template registry (BUILD-PLAN setup section 4).
// OpenCode's two supported shapes are distinguished from existing config;
// absence of config is not evidence of the installed host's version.
var setupHostSpecs = []struct {
	name, userPath, projectPath, container string
}{
	{"Claude Code", ".claude.json", ".mcp.json", "mcpServers"},
	{"OpenCode", ".config/opencode/opencode.json", "opencode.json", "mcp"},
}

type hostChange struct {
	Name      string          `json:"name"`
	Path      string          `json:"path"`
	Entry     json.RawMessage `json:"entry"`
	Editable  bool            `json:"editable"`
	Unchanged bool            `json:"unchanged"`
	Note      string          `json:"note,omitempty"`
	before    []byte
	after     []byte
	oldEntry  json.RawMessage
	existed   bool
	mode      os.FileMode
}

func setupHosts(project, configPath string) ([]hostChange, error) {
	projectScope := filepath.Clean(filepath.Dir(configPath)) == filepath.Join(project, ".engram")
	return setupHostsForScope(project, configPath, projectScope)
}

func setupHostsForScope(project, configPath string, projectScope bool) ([]hostChange, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	var plans []hostChange
	for _, spec := range setupHostSpecs {
		path := filepath.Join(home, filepath.FromSlash(spec.userPath))
		if projectScope {
			path = filepath.Join(project, spec.projectPath)
		} else if spec.name == "OpenCode" {
			if base := os.Getenv("XDG_CONFIG_HOME"); base != "" {
				path = filepath.Join(base, "opencode", "opencode.json")
			}
			if explicit := os.Getenv("OPENCODE_CONFIG"); explicit != "" {
				path, err = filepath.Abs(explicit)
				if err != nil {
					return nil, err
				}
			}
		}
		ambiguous := false
		if spec.name == "OpenCode" && filepath.Ext(path) == ".json" {
			other := path + "c"
			_, first := os.Stat(path)
			_, second := os.Stat(other)
			if os.IsNotExist(first) && second == nil {
				path = other
			} else if first == nil && second == nil {
				ambiguous = true
			}
		}
		entry := map[string]any{"command": exe, "args": []string{"mcp", "--config", configPath}, "type": "stdio"}
		if spec.name == "OpenCode" {
			entry = map[string]any{"type": "local", "command": []string{exe, "mcp", "--config", configPath}}
		}
		plan, err := planHostChange(spec.name, path, spec.container, entry)
		if err != nil {
			return nil, err
		}
		if ambiguous {
			plan.Editable = false
			plan.Note = "Both JSON and JSONC files exist; choose the host's active file before editing."
		}
		plans = append(plans, plan)
	}
	return plans, nil
}

func planHostChange(name, path, container string, entry map[string]any) (hostChange, error) {
	p := hostChange{Name: name, Path: path, Editable: true, mode: 0o600}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return hostChange{}, fmt.Errorf("host configuration is not a regular file: %s; resolve its target before setup", path)
		}
		p.mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return hostChange{}, err
	}
	body, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return hostChange{}, err
	}
	p.before, p.existed = body, err == nil
	root := map[string]json.RawMessage{}
	if p.existed {
		if err := decodeConfigObject(body, &root); err != nil {
			p.Editable = false
			p.Note = "Existing JSON/JSONC cannot be safely rewritten; merge the displayed entry manually."
			root = map[string]json.RawMessage{}
		}
	}
	servers := map[string]json.RawMessage{}
	if raw, ok := root[container]; ok && p.Editable {
		if err := decodeConfigObject(raw, &servers); err != nil {
			p.Editable = false
			p.Note = "The host's MCP configuration shape is unsupported; merge manually."
		}
	}
	modern := false
	if name == "OpenCode" {
		_, modern = servers["servers"]
		if modern {
			inner := map[string]json.RawMessage{}
			if err := decodeConfigObject(servers["servers"], &inner); err != nil {
				p.Editable = false
				p.Note = "OpenCode mcp.servers is not an object; no file was changed."
			}
			servers = inner
		} else if len(servers) == 0 {
			// Current documented V2 shape, explicitly an example if the
			// installed version cannot be established from existing config.
			modern = true
			p.Editable = false
			p.Note = "OpenCode V2 example. Verify your installed version before merging; V1 stores server entries directly under mcp."
		} else {
			for _, raw := range servers {
				var old struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(raw, &old) != nil || old.Type != "local" && old.Type != "remote" {
					p.Editable = false
					p.Note = "OpenCode version/schema is ambiguous; verify it before merging."
				}
			}
		}
	}
	if servers == nil {
		servers = map[string]json.RawMessage{}
	}
	value, _ := json.Marshal(entry)
	p.oldEntry = servers["engram"]
	p.Unchanged = equalJSON(p.oldEntry, value)
	servers["engram"] = value
	serverJSON, _ := json.Marshal(servers)
	entryOnly := map[string]any{"engram": entry}
	if modern {
		// Preserve V2 options such as mcp.timeout alongside mcp.servers.
		outer := map[string]json.RawMessage{}
		if raw := root[container]; raw != nil {
			_ = json.Unmarshal(raw, &outer)
		}
		if outer == nil {
			outer = map[string]json.RawMessage{}
		}
		outer["servers"] = serverJSON
		root[container], _ = json.Marshal(outer)
		entryOnly = map[string]any{"servers": entryOnly}
	} else {
		root[container] = serverJSON
	}
	p.Entry, _ = json.MarshalIndent(map[string]any{container: entryOnly}, "", "  ")
	p.after, err = json.MarshalIndent(root, "", "  ")
	p.after = append(p.after, '\n')
	return p, err
}

// Reject duplicate keys as well as unsupported/commented JSON before edits;
// otherwise decoding into maps could discard unrelated host configuration.
func decodeConfigObject(body []byte, out *map[string]json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := uniqueJSON(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("expected one JSON value")
	}
	if err := json.Unmarshal(body, out); err != nil {
		return err
	}
	if *out == nil {
		return fmt.Errorf("expected a JSON object")
	}
	return nil
}

func uniqueJSON(dec *json.Decoder) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	for dec.More() {
		if delim == '{' {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || seen[name] {
				return fmt.Errorf("duplicate or invalid object key")
			}
			seen[name] = true
		}
		if err := uniqueJSON(dec); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

func equalJSON(a, b []byte) bool {
	var x, y any
	da, db := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	da.UseNumber()
	db.UseNumber()
	return da.Decode(&x) == nil && db.Decode(&y) == nil && reflect.DeepEqual(x, y)
}

func connectSetupHosts(ctx context.Context, a *App, in *bufio.Reader, project, path string, projectScope bool) error {
	plans, err := setupHostsForScope(project, path, projectScope)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.Stdout, "\n3  Connect your assistant")
	for _, p := range plans {
		fmt.Fprintf(a.Stdout, "\n%s\n  File  %s\n", p.Name, p.Path)
		if p.Unchanged {
			fmt.Fprintln(a.Stdout, "  Already configured. No file changed.")
			continue
		}
		fmt.Fprintf(a.Stdout, "%s\n", p.Entry)
		if p.Note != "" {
			fmt.Fprintf(a.Stdout, "  %s\n", p.Note)
		}
		if !p.Editable {
			continue
		}
		if len(p.oldEntry) > 0 {
			fmt.Fprintf(a.Stdout, "  Replace the existing engram entry:\n- %s\n", p.oldEntry)
		} else {
			fmt.Fprintln(a.Stdout, "  Add the displayed engram entry.")
		}
		fmt.Fprintln(a.Stdout, "  Other settings are retained. JSON formatting may change.")
		answer, err := setupLine(ctx, in, a.Stdout, "Apply this change? A backup is saved first. [y/N]: ")
		if err != nil {
			return err
		}
		answer = strings.ToLower(answer)
		if answer != "y" && answer != "yes" {
			fmt.Fprintln(a.Stdout, "  Skipped. Copy the entry when you are ready.")
			continue
		}
		backup, err := applyHostChange(p, backupHost)
		if err != nil {
			return err
		}
		if backup != "" {
			fmt.Fprintf(a.Stdout, "  Backup  %s\n", backup)
		}
		fmt.Fprintln(a.Stdout, "  Configuration updated. Reconnect the host to verify it.")
	}
	return nil
}

func applyHostChange(p hostChange, backup func(string, []byte) (string, error)) (string, error) {
	if !p.Editable {
		return "", fmt.Errorf("host configuration requires manual review: %s", p.Path)
	}
	current, err := os.ReadFile(p.Path)
	if p.existed && (err != nil || !bytes.Equal(current, p.before)) || !p.existed && !os.IsNotExist(err) {
		return "", fmt.Errorf("host configuration changed after preview at %s; rerun setup", p.Path)
	}
	var saved string
	if p.existed {
		saved, err = backup(p.Path, current)
		if err != nil {
			return "", fmt.Errorf("backup failed; host configuration was not changed: %w", err)
		}
	}
	return saved, config.WriteAtomic(p.Path, p.after, p.mode)
}

func backupHost(path string, body []byte) (string, error) {
	name := path + ".engram-backup-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(body); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return name, nil
}

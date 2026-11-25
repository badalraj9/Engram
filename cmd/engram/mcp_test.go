package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mcpChild is one real `engram mcp` process over pipes. Every stdout
// line is parsed as JSON-RPC, so purity is enforced by reading.
type mcpChild struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	lines chan string
	errb  *strings.Builder
}

func startMCP(t *testing.T, env []string) *mcpChild {
	t.Helper()
	cmd := exec.Command(exePath, "mcp")
	cmd.Env = env
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	errb := &strings.Builder{}
	cmd.Stderr = errb
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	lines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	t.Cleanup(func() {
		_ = in.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})
	return &mcpChild{cmd: cmd, in: in, lines: lines, errb: errb}
}

func (c *mcpChild) send(t *testing.T, frame string) {
	t.Helper()
	if _, err := io.WriteString(c.in, frame+"\n"); err != nil {
		t.Fatalf("send: %v", err)
	}
}

func (c *mcpChild) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			t.Fatalf("stdout closed; stderr=%s", c.errb.String())
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("stdout line is not one JSON document: %q", line)
		}
		return m
	case <-time.After(15 * time.Second):
		t.Fatalf("no reply; stderr=%s", c.errb.String())
		return nil
	}
}

func mcpFrame(id int, method, params string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, id, method, params)
}

// TestMCP_HolderLifecycle proves the CLI entry end to end: `engram mcp`
// becomes the holder, answers initialize + remember on stdout with
// nothing but JSON-RPC, a second `engram mcp` dials it and exits on its
// own EOF, and closing the holder's stdin leaves it alive inside the
// grace window.
func TestMCP_HolderLifecycle(t *testing.T) {
	base := t.TempDir()
	sock := filepath.Join(base, "engram.sock")
	env := cleanEnv(
		"ENGRAM_DATA_DIR="+base,
		"ENGRAM_UDSPATH="+sock,
		"ENGRAM_OP_UDS_PATH="+filepath.Join(base, "engram-op.sock"),
	)

	h := startMCP(t, env)
	h.send(t, mcpFrame(1, "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}`))
	if res, _ := h.next(t)["result"].(map[string]any); res == nil {
		t.Fatal("initialize returned no result")
	}
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	h.send(t, mcpFrame(2, "tools/call", `{"name":"remember","arguments":{"subject":"pump","predicate":"runs","object":"yes","source":"cli-test","session":"s1"}}`))
	res, _ := h.next(t)["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("remember result shape: %v", res)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "verdict=INSERT") {
		t.Fatalf("remember text = %q", text)
	}
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("holder socket missing: %v", err)
	}

	// A second session must dial, not race the store.
	d := startMCP(t, env)
	d.send(t, mcpFrame(1, "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"second","version":"0"}}`))
	if res, _ := d.next(t)["result"].(map[string]any); res == nil {
		t.Fatal("second session initialize failed")
	}
	_ = d.in.Close()
	select {
	case <-d.lines:
	case <-time.After(10 * time.Second):
		t.Fatal("dialer session did not exit on stdin EOF")
	}

	// Grace: the holder must outlive its own stdin close.
	_ = h.in.Close()
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("holder stopped inside the grace window: %v", err)
	}
}

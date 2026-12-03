package config

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// BUILD-PLAN setup: writer syntax is exactly the existing parser's subset,
// and environmental tuning is never persisted on a setup rerun.
func TestWrite_RoundTrip(t *testing.T) {
	cfg := Default()
	cfg.DataDir = `C:\a path\quote" and #hash`
	cfg.PanelToken = "quoted \"token\" # with \\ and\ttab"
	cfg.PanelPort = 1212
	cfg.Beta, cfg.AbstainThreshold = 0.25, 1.23456789
	path := filepath.Join(t.TempDir(), "engram.toml")
	if err := Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGRAM_DATA_DIR", "environment-only")
	got, err := LoadStored(path)
	if err != nil || got != cfg {
		t.Fatalf("round trip = %+v, %v; want %+v", got, err, cfg)
	}
	cfg.DataDir = "replacement"
	if err := Write(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, err = LoadStored(path)
	if err != nil || got != cfg {
		t.Fatalf("replace = %+v, %v", got, err)
	}
	before, _ := os.ReadFile(path)
	cfg.PanelToken = ""
	if err := Write(path, cfg); err == nil {
		t.Fatal("invalid config must not replace the file")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("reject changed the old file")
	}
}

// BUILD-PLAN setup / abrupt-death rule: kill a real child after the sibling
// file is synced, both before and after replacement. Reopening sees a complete
// old or new config. This is process-crash evidence, not a power-loss claim.
func TestWrite_Crash(t *testing.T) {
	if path := os.Getenv("ENGRAM_SETUP_CRASH_PATH"); path != "" {
		wait := func() {
			fmt.Println("ready")
			for {
				time.Sleep(time.Hour)
			}
		}
		body := []byte("data_dir = \"new\"\n")
		var hook func()
		if os.Getenv("ENGRAM_SETUP_CRASH_STAGE") == "before" {
			hook = wait
		}
		if err := writeAtomic(path, body, 0o600, hook); err != nil {
			t.Fatal(err)
		}
		wait()
		return
	}
	for _, stage := range []string{"before", "after"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "engram.toml")
			if err := os.WriteFile(path, []byte("data_dir = \"old\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestWrite_Crash$")
			cmd.Env = append(os.Environ(), "ENGRAM_SETUP_CRASH_PATH="+path, "ENGRAM_SETUP_CRASH_STAGE="+stage)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			})
			ready := make(chan string, 1)
			go func() {
				s := bufio.NewScanner(stdout)
				if s.Scan() {
					ready <- s.Text()
				} else {
					ready <- "no child output"
				}
			}()
			select {
			case line := <-ready:
				if line != "ready" {
					t.Fatalf("child %q: %s", line, stderr.String())
				}
			case <-time.After(15 * time.Second):
				t.Fatal("child never reached the replacement boundary")
			}
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			got, err := LoadStored(path)
			want := "old"
			if stage == "after" {
				want = "new"
			}
			if err != nil || got.DataDir != want {
				t.Fatalf("after %s kill: data=%q err=%v, want %q", stage, got.DataDir, err, want)
			}
		})
	}
}

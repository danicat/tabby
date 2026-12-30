// SPDX-License-Identifier: Apache-2.0
//go:build !windows

package local_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/backend"
	localbe "github.com/danicat/tabby/internal/backend/local"
	"github.com/danicat/tabby/internal/domain"
)

// TestACPOrphanHelperProcess spawns a grandchild inside the same process group
// and optionally ignores SIGTERM so we verify both SIGTERM and SIGKILL teardown.
func TestACPOrphanHelperProcess(t *testing.T) {
	if os.Getenv("TABBY_ORPHAN_HELPER") != "1" {
		return
	}
	defer os.Exit(0)

	ignoreTerm := os.Getenv("TABBY_IGNORE_TERM") == "1"
	if ignoreTerm {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
	}

	child := exec.Command("sleep", "60")
	if err := child.Start(); err != nil {
		os.Exit(2)
	}
	_ = os.WriteFile(os.Getenv("TABBY_GRANDCHILD_PID_FILE"), []byte(strconv.Itoa(child.Process.Pid)), 0o644)

	sc := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var req struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"sessionId": "s1"}})
		case "session/set_config_option":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
		case "session/prompt":
			if os.Getenv("TABBY_NORMAL_EXIT") == "1" {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": `{"outcome":"advance","summary":"Done with detached grandchild."}`}},
				}})
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
				return
			}
			// Wait until terminated by parent process group teardown.
			time.Sleep(30 * time.Second)
		}
	}
}

func TestACPZeroOrphanTeardownUnix(t *testing.T) {
	repo := initTestGitRepo(t)
	cases := []struct {
		name       string
		ignoreTerm bool
		normalExit bool
	}{
		{"cancel_sigterm_kills_grandchild", false, false},
		{"cancel_sigkill_escalation_kills_stubborn_group", true, false},
		{"normal_exit_kills_lingering_grandchild", false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
			factory := func(ctx context.Context, tmpGeminiDir string, args []string) *exec.Cmd {
				cmd := exec.Command(os.Args[0], "-test.run=TestACPOrphanHelperProcess", "--")
				env := append(os.Environ(),
					"TABBY_ORPHAN_HELPER=1",
					"TABBY_GRANDCHILD_PID_FILE="+pidFile,
				)
				if tc.ignoreTerm {
					env = append(env, "TABBY_IGNORE_TERM=1")
				}
				if tc.normalExit {
					env = append(env, "TABBY_NORMAL_EXIT=1")
				}
				cmd.Env = env
				return cmd
			}
			be, err := localbe.New(localbe.Config{
				WorktreeRoot:   filepath.Join(t.TempDir(), "wt"),
				TeardownGrace:  150 * time.Millisecond,
				CommandFactory: factory,
			})
			if err != nil {
				t.Fatal(err)
			}
			h, err := be.Start(context.Background(), backend.RunSpec{
				CardID: "T-0010", ColumnID: "build", Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
				IdleTimeout: 5 * time.Second,
				HardTimeout: 10 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}

			// Wait until grandchild PID file is written.
			deadline := time.Now().Add(3 * time.Second)
			var gpid int
			for time.Now().Before(deadline) {
				if raw, err := os.ReadFile(pidFile); err == nil {
					if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && n > 0 {
						gpid = n
						break
					}
				}
				time.Sleep(15 * time.Millisecond)
			}
			if gpid == 0 {
				t.Fatal("grandchild process never started")
			}

			if !tc.normalExit {
				alive, err := be.Probe(context.Background(), h.ID())
				if err != nil || !alive {
					t.Fatalf("expected Probe=true while running, got alive=%v err=%v", alive, err)
				}
				if err := be.Cancel(context.Background(), h.ID()); err != nil {
					t.Fatalf("Cancel: %v", err)
				}
			}
			_ = h.Wait()
			if alive, err := be.Probe(context.Background(), h.ID()); err != nil || alive {
				t.Fatalf("expected Probe=false after Wait, got alive=%v err=%v", alive, err)
			}

			// Verify zero orphan processes remain.
			killDeadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(killDeadline) {
				err := syscall.Kill(gpid, 0)
				if errors.Is(err, syscall.ESRCH) {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			_ = syscall.Kill(gpid, syscall.SIGKILL)
			t.Fatalf("orphaned grandchild pid %d survived teardown", gpid)
		})
	}
}

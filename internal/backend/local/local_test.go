// SPDX-License-Identifier: Apache-2.0

package local_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/backend"
	localbe "github.com/danicat/tabby/internal/backend/local"
	"github.com/danicat/tabby/internal/domain"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tabby Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Tabby Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("config", "user.name", "Tabby Test")
	run("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "initial commit")
	return dir
}

func helperCommandFactory(t *testing.T, mode string, extraEnv ...string) localbe.CommandFactory {
	t.Helper()
	return func(ctx context.Context, tmpGeminiDir string, args []string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestACPHelperProcess", "--")
		cmd.Env = append(os.Environ(),
			"TABBY_ACP_HELPER=1",
			"TABBY_ACP_MODE="+mode,
			"TABBY_ACP_TMPDIR="+tmpGeminiDir,
			"TABBY_ACP_ARGS="+strings.Join(args, "|"),
		)
		cmd.Env = append(cmd.Env, extraEnv...)
		return cmd
	}
}

// TestACPHelperProcess acts as a fake `agy acp --stdio` server for unit tests.
func TestACPHelperProcess(t *testing.T) {
	if os.Getenv("TABBY_ACP_HELPER") != "1" {
		return
	}
	defer os.Exit(0)

	mode := os.Getenv("TABBY_ACP_MODE")
	if argsFile := os.Getenv("TABBY_ACP_ARGS_FILE"); argsFile != "" {
		_ = os.WriteFile(argsFile, []byte(os.Getenv("TABBY_ACP_ARGS")+"\n"+os.Getenv("TABBY_ACP_TMPDIR")), 0o644)
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	enc := json.NewEncoder(os.Stdout)

	var seenMethods []string
	write := func(v any) { _ = enc.Encode(v) }

	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params map[string]any  `json:"params"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		seenMethods = append(seenMethods, req.Method)
		switch req.Method {
		case "initialize":
			if ciFile := os.Getenv("TABBY_ACP_CLIENTINFO_FILE"); ciFile != "" {
				if ci, ok := req.Params["clientInfo"].(map[string]any); ok {
					if v, ok := ci["version"].(string); ok {
						_ = os.WriteFile(ciFile, []byte(v), 0o644)
					}
				}
			}
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"sessionId": "sess-test-1"}})
		case "session/set_config_option":
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"ok": true}})
		case "session/prompt":
			switch mode {
			case "multi_turn_and_server_req":
				// 1. Pre-tool narration containing misleading JSON that must be reset on tool_call.
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": `Let me inspect {"outcome":"reject","summary":"stale pre-tool"}`}},
				}})
				// 2. tool_call resets msgText buffer.
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "tool_call", "name": "run_command", "title": "go test"},
				}})
				// 3. Server-initiated requests with colliding numeric ID AND string ID.
				write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "method": "fs/read_text_file", "params": map[string]any{"path": "README.md"}})
				write(map[string]any{"jsonrpc": "2.0", "id": "srv-req-1", "method": "session/request_permission", "params": map[string]any{}})
				// Read back both -32601 error replies before completing session/prompt.
				gotReplies := 0
				for gotReplies < 2 && sc.Scan() {
					var rep struct {
						ID    json.RawMessage `json:"id"`
						Error *struct {
							Code int `json:"code"`
						} `json:"error"`
					}
					if json.Unmarshal(sc.Bytes(), &rep) == nil && rep.Error != nil && rep.Error.Code == -32601 {
						gotReplies++
					}
				}
				if gotReplies != 2 {
					write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "did not receive -32601 replies"}})
					continue
				}
				// 4. Final turn with prose + extra JSON + fenced final verdict JSON + trailing prose.
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": "Checked {\"info\":1} and finished:\n```json\n{\"outcome\":\"advance\",\"summary\":\"Multi-turn verdict parsed cleanly.\",\"checks_run\":[\"go test\"]}\n```\nAll done."}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
			case "ok_fenced":
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "tool_call", "name": "run_command", "title": "go test"},
				}})
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "tool_call_update", "name": "run_command", "status": "completed"},
				}})
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"text": "checking"}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": "```json\n{\"outcome\":\"advance\","}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": "\"summary\":\"Implemented feature and ran tests.\",\"checks_run\":[\"go test ./...\"]}\n```"}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "usage_update"},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
			case "invalid_json":
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": "I did it!"}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
			case "heartbeat_reset":
				for range 4 {
					time.Sleep(35 * time.Millisecond)
					write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
						"update": map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"text": "working"}},
					}})
				}
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": `{"outcome":"advance","summary":"Kept alive by heartbeats."}`}},
				}})
				write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
			case "idle_stall":
				time.Sleep(5 * time.Second)
			case "idle_stall_after_tool":
				write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"update": map[string]any{"sessionUpdate": "tool_call", "name": "run_command", "title": "go test ./..."},
				}})
				time.Sleep(5 * time.Second)
			case "hard_timeout":
				for range 200 {
					time.Sleep(15 * time.Millisecond)
					write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
						"update": map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"text": "loop"}},
					}})
				}
			case "rpc_error":
				write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "quota exceeded"}})
			}
		case "session/close":
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
		}
	}
	if mFile := os.Getenv("TABBY_ACP_METHODS_FILE"); mFile != "" {
		_ = os.WriteFile(mFile, []byte(strings.Join(seenMethods, ",")), 0o644)
	}
}

func TestACPFullHandshakeAndHeartbeats(t *testing.T) {
	repo := initTestGitRepo(t)
	wtRoot := filepath.Join(t.TempDir(), "wt")
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	clientInfoFile := filepath.Join(t.TempDir(), "client-version.txt")

	be, err := localbe.New(localbe.Config{
		WorktreeRoot:   wtRoot,
		Version:        "0.1.0-acp-test",
		TeardownGrace:  200 * time.Millisecond,
		CommandFactory: helperCommandFactory(t, "ok_fenced", "TABBY_ACP_ARGS_FILE="+argsFile, "TABBY_ACP_CLIENTINFO_FILE="+clientInfoFile),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	h, err := be.Start(context.Background(), backend.RunSpec{
		CardID:      "T-0001",
		ColumnID:    "build",
		Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		Model:       "gemini-helium",
		Prompt:      "implement feature",
		IdleTimeout: 5 * time.Second,
		HardTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	var events []backend.RunEvent
	for ev := range h.Events() {
		events = append(events, ev)
	}
	res := h.Wait()
	if res.Err != nil || res.EnvError {
		t.Fatalf("unexpected error: err=%v envErr=%v", res.Err, res.EnvError)
	}
	if res.Verdict.Outcome != backend.VerdictAdvance || !strings.Contains(res.Verdict.Summary, "Implemented feature") {
		t.Fatalf("unexpected verdict: %+v", res.Verdict)
	}
	if len(events) < 4 {
		t.Fatalf("expected started + heartbeats + finished events, got %d", len(events))
	}
	if alive, err := be.Probe(context.Background(), h.ID()); err != nil || alive {
		t.Fatalf("expected Probe=false after completion, got alive=%v err=%v", alive, err)
	}

	wantWT := filepath.Join(wtRoot, "T-0001")
	if _, err := os.Stat(filepath.Join(wantWT, ".git")); err != nil {
		t.Fatalf("expected flat worktree at %q: %v", wantWT, err)
	}

	rawVer, err := os.ReadFile(clientInfoFile)
	if err != nil {
		t.Fatalf("read client version file: %v", err)
	}
	if string(rawVer) != "0.1.0-acp-test" {
		t.Fatalf("ACP initialize clientInfo.version = %q, want %q", string(rawVer), "0.1.0-acp-test")
	}

	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if !strings.Contains(lines[0], "--include-default-customizations=false") ||
		!strings.Contains(lines[0], "--process-per-session") ||
		!strings.Contains(lines[0], "--dangerously-skip-permissions") {
		t.Fatalf("missing required ACP flags: %s", lines[0])
	}
	if len(lines) > 1 {
		if _, err := os.Stat(lines[1]); !os.IsNotExist(err) {
			t.Fatalf("expected temp gemini dir %q to be removed on exit", lines[1])
		}
	}
}

func TestACPMultiTurnNarrationAndServerRequests(t *testing.T) {
	repo := initTestGitRepo(t)
	be, err := localbe.New(localbe.Config{
		WorktreeRoot:   filepath.Join(t.TempDir(), "wt"),
		TeardownGrace:  150 * time.Millisecond,
		CommandFactory: helperCommandFactory(t, "multi_turn_and_server_req"),
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := be.Start(context.Background(), backend.RunSpec{
		CardID: "T-0099", ColumnID: "build", Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		IdleTimeout: 5 * time.Second,
		HardTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	res := h.Wait()
	if res.Err != nil || res.EnvError {
		t.Fatalf("unexpected error: err=%v envErr=%v", res.Err, res.EnvError)
	}
	if res.Verdict.Outcome != backend.VerdictAdvance || res.Verdict.Summary != "Multi-turn verdict parsed cleanly." {
		t.Fatalf("unexpected verdict: %+v", res.Verdict)
	}
	if alive, err := be.Probe(context.Background(), h.ID()); err != nil || alive {
		t.Fatalf("expected completed run pruned (Probe=false), got alive=%v err=%v", alive, err)
	}
}

func TestACPInvalidVerdictAndRPCError(t *testing.T) {
	repo := initTestGitRepo(t)
	t.Run("invalid_json_not_env_error", func(t *testing.T) {
		be, err := localbe.New(localbe.Config{
			WorktreeRoot:   filepath.Join(t.TempDir(), "wt"),
			TeardownGrace:  150 * time.Millisecond,
			CommandFactory: helperCommandFactory(t, "invalid_json"),
		})
		if err != nil {
			t.Fatal(err)
		}
		h, err := be.Start(context.Background(), backend.RunSpec{
			CardID: "T-0002", ColumnID: "build", Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}
		res := h.Wait()
		if res.Err == nil || res.EnvError {
			t.Fatalf("want non-env parse error, got err=%v envErr=%v", res.Err, res.EnvError)
		}
	})
	t.Run("rpc_error_is_env_error", func(t *testing.T) {
		be, err := localbe.New(localbe.Config{
			WorktreeRoot:   filepath.Join(t.TempDir(), "wt"),
			TeardownGrace:  150 * time.Millisecond,
			CommandFactory: helperCommandFactory(t, "rpc_error"),
		})
		if err != nil {
			t.Fatal(err)
		}
		h, err := be.Start(context.Background(), backend.RunSpec{
			CardID: "T-0003", ColumnID: "build", Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}
		res := h.Wait()
		if res.Err == nil || !res.EnvError {
			t.Fatalf("want EnvError=true on RPC error, got err=%v envErr=%v", res.Err, res.EnvError)
		}
	})
}

func TestACPWatchdogs(t *testing.T) {
	repo := initTestGitRepo(t)
	t.Run("heartbeats_reset_idle_watchdog", func(t *testing.T) {
		be, err := localbe.New(localbe.Config{
			WorktreeRoot:   filepath.Join(t.TempDir(), "wt"),
			TeardownGrace:  150 * time.Millisecond,
			CommandFactory: helperCommandFactory(t, "heartbeat_reset"),
		})
		if err != nil {
			t.Fatal(err)
		}
		h, err := be.Start(context.Background(), backend.RunSpec{
			CardID: "T-0004", ColumnID: "build", Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
			IdleTimeout: 100 * time.Millisecond,
			HardTimeout: 3 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		res := h.Wait()
		if res.Err != nil || res.Verdict.Outcome != backend.VerdictAdvance {
			t.Fatalf("expected heartbeat reset success, got err=%v verdict=%+v", res.Err, res.Verdict)
		}
	})

	t.Run("idle_watchdog_fires", func(t *testing.T) {
		be, err := localbe.New(localbe.Config{
			WorktreeRoot:   filepath.Join(t.TempDir(), "wt"),
			TeardownGrace:  150 * time.Millisecond,
			CommandFactory: helperCommandFactory(t, "idle_stall"),
		})
		if err != nil {
			t.Fatal(err)
		}
		h, err := be.Start(context.Background(), backend.RunSpec{
			CardID: "T-0005", ColumnID: "build", Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
			IdleTimeout: 90 * time.Millisecond,
			HardTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		res := h.Wait()
		if res.Err == nil || !res.EnvError || !strings.Contains(res.Err.Error(), "stalled") ||
			!strings.Contains(res.Err.Error(), "last activity: waiting for ACP response") {
			t.Fatalf("expected idle stall EnvError with initial last activity, got err=%v envErr=%v", res.Err, res.EnvError)
		}
	})

	t.Run("idle_watchdog_reports_last_activity", func(t *testing.T) {
		be, err := localbe.New(localbe.Config{
			WorktreeRoot:   filepath.Join(t.TempDir(), "wt"),
			TeardownGrace:  150 * time.Millisecond,
			CommandFactory: helperCommandFactory(t, "idle_stall_after_tool"),
		})
		if err != nil {
			t.Fatal(err)
		}
		h, err := be.Start(context.Background(), backend.RunSpec{
			CardID: "T-0005b", ColumnID: "build", Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
			IdleTimeout: 90 * time.Millisecond,
			HardTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		res := h.Wait()
		if res.Err == nil || !res.EnvError || !strings.Contains(res.Err.Error(), "stalled") ||
			!strings.Contains(res.Err.Error(), "last activity: tool_call: go test ./...") {
			t.Fatalf("expected idle stall EnvError with tool last activity, got err=%v envErr=%v", res.Err, res.EnvError)
		}
	})

	t.Run("hard_timeout_fires_despite_heartbeats", func(t *testing.T) {
		be, err := localbe.New(localbe.Config{
			WorktreeRoot:   filepath.Join(t.TempDir(), "wt"),
			TeardownGrace:  150 * time.Millisecond,
			CommandFactory: helperCommandFactory(t, "hard_timeout"),
		})
		if err != nil {
			t.Fatal(err)
		}
		h, err := be.Start(context.Background(), backend.RunSpec{
			CardID: "T-0006", ColumnID: "build", Environment: domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
			IdleTimeout: 2 * time.Second,
			HardTimeout: 120 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}
		res := h.Wait()
		if res.Err == nil || !res.EnvError || !strings.Contains(res.Err.Error(), "hard timeout") ||
			!strings.Contains(res.Err.Error(), "last activity: thinking") {
			t.Fatalf("expected hard timeout EnvError with last activity, got err=%v envErr=%v", res.Err, res.EnvError)
		}
	})
}

func TestWorktreeLifecycleDiffCleanAutoMergeAndSweep(t *testing.T) {
	ctx := context.Background()
	nonGit := t.TempDir()
	wtRoot := filepath.Join(t.TempDir(), "wt")
	be, err := localbe.New(localbe.Config{
		WorktreeRoot:   wtRoot,
		CommandFactory: helperCommandFactory(t, "ok_fenced"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := be.HealthCheck(ctx, ""); err != nil {
		t.Fatalf("expected HealthCheck with empty workspace to pass when binary/factory is ready: %v", err)
	}
	if err := be.HealthCheck(ctx, nonGit); err != nil {
		t.Fatalf("expected HealthCheck to accept empty non-git dir: %v", err)
	}
	notDir := filepath.Join(nonGit, "plain.txt")
	if err := os.WriteFile(notDir, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := be.HealthCheck(ctx, notDir); err == nil {
		t.Fatal("expected HealthCheck fail-fast on regular file path")
	}
	if err := be.HealthCheck(ctx, "https://github.com/danicat/tabby"); err == nil {
		t.Fatal("expected HealthCheck fail-fast on remote workspace URI")
	}
	if _, err := be.Start(ctx, backend.RunSpec{CardID: "T-0001", ColumnID: "build"}); err == nil {
		t.Fatal("expected Start fail-fast on empty environment")
	}
	// Non-git dir fails fast in Git and Worktree modes, and succeeds in Folder mode.
	if _, err := be.Start(ctx, backend.RunSpec{
		CardID: "T-0001", ColumnID: "build",
		Environment: domain.Environment{Path: nonGit, Mode: domain.EnvModeGit},
		Prompt:      "init dir",
	}); err == nil {
		t.Fatal("expected Start fail-fast on non-git dir in git mode")
	}
	if _, err := be.Start(ctx, backend.RunSpec{
		CardID: "T-0001", ColumnID: "build",
		Environment: domain.Environment{Path: nonGit, Mode: domain.EnvModeWorktree},
		Prompt:      "init dir",
	}); err == nil {
		t.Fatal("expected Start fail-fast on non-git dir in worktree mode")
	}
	hNonGit, err := be.Start(ctx, backend.RunSpec{
		CardID: "T-0001", ColumnID: "build",
		Environment: domain.Environment{Path: nonGit, Mode: domain.EnvModeFolder},
		Prompt:      "init dir",
	})
	if err != nil {
		t.Fatalf("expected Start to succeed on non-git dir in folder mode: %v", err)
	}
	for range hNonGit.Events() {
	}
	if res := hNonGit.Wait(); res.Err != nil {
		t.Fatalf("expected non-git run to complete cleanly, got: %v", res.Err)
	}

	repo := initTestGitRepo(t)
	wt := be.Worktrees()

	dir1, br1, err := wt.EnsureWorktree(ctx, repo, "T-0001")
	if err != nil || br1 != "tabby/T-0001" {
		t.Fatalf("EnsureWorktree: dir=%q br=%q err=%v", dir1, br1, err)
	}
	if dir1 != filepath.Join(wtRoot, "T-0001") {
		t.Fatalf("expected flat worktree path %q, got %q", filepath.Join(wtRoot, "T-0001"), dir1)
	}
	// Reuse existing worktree across stages.
	dir1Again, _, err := wt.EnsureWorktree(ctx, repo, "T-0001")
	if err != nil || dir1Again != dir1 {
		t.Fatalf("expected worktree reuse, got %q err=%v", dir1Again, err)
	}

	hasDiff, _, _, err := wt.CheckDiff(ctx, dir1)
	if err != nil || hasDiff {
		t.Fatalf("expected no diff initially, got hasDiff=%v err=%v", hasDiff, err)
	}

	// Dirty working tree fails CheckCleanGit.
	if err := os.WriteFile(filepath.Join(dir1, "feat.txt"), []byte("work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clean, statusOut, err := wt.CheckCleanGit(ctx, dir1)
	if err != nil || clean || !strings.Contains(statusOut, "feat.txt") {
		t.Fatalf("expected dirty working tree, got clean=%v out=%q err=%v", clean, statusOut, err)
	}

	commitIn := func(dir, file, content, msg string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"add", file}, {"commit", "-m", msg}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=Tabby Test", "GIT_AUTHOR_EMAIL=test@example.com",
				"GIT_COMMITTER_NAME=Tabby Test", "GIT_COMMITTER_EMAIL=test@example.com",
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
	}
	commitIn(dir1, "feat.txt", "work\n", "add feat")

	clean, _, err = wt.CheckCleanGit(ctx, dir1)
	if err != nil || !clean {
		t.Fatalf("expected clean tree after commit, got clean=%v err=%v", clean, err)
	}
	hasDiff, stat, sha, err := wt.CheckDiff(ctx, dir1)
	if err != nil || !hasDiff || stat == "" || len(sha) < 7 {
		t.Fatalf("expected diff after commit, got hasDiff=%v stat=%q sha=%q err=%v", hasDiff, stat, sha, err)
	}

	// Second card to test concurrent serialized AutoMerge.
	dir2, _, err := wt.EnsureWorktree(ctx, repo, "T-0002")
	if err != nil {
		t.Fatal(err)
	}
	commitIn(dir2, "second.txt", "second\n", "add second")

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, cid := range []string{"T-0001", "T-0002"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			headSHA, diffStat, err := wt.AutoMerge(ctx, repo, id)
			if err != nil {
				errs <- err
				return
			}
			if len(headSHA) < 7 || diffStat == "" {
				errs <- fmt.Errorf("missing merge facts for %s: sha=%q stat=%q", id, headSHA, diffStat)
			}
		}(cid)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent AutoMerge error: %v", err)
	}
	if _, err := os.Stat(dir1); !os.IsNotExist(err) {
		t.Fatalf("expected worktree %q removed after AutoMerge", dir1)
	}
	if _, err := os.Stat(filepath.Join(repo, "feat.txt")); err != nil {
		t.Fatalf("expected feat.txt merged into main: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "second.txt")); err != nil {
		t.Fatalf("expected second.txt merged into main: %v", err)
	}

	// Orphan sweep keeps active card and deletes inactive worktree.
	activeDir, _, err := wt.EnsureWorktree(ctx, repo, "T-0003")
	if err != nil {
		t.Fatal(err)
	}
	orphanDir, _, err := wt.EnsureWorktree(ctx, repo, "T-0004")
	if err != nil {
		t.Fatal(err)
	}
	if err := wt.SweepOrphans(ctx, func(cardID string) bool {
		return cardID == "T-0003"
	}); err != nil {
		t.Fatalf("SweepOrphans: %v", err)
	}
	if _, err := os.Stat(activeDir); err != nil {
		t.Fatalf("active worktree should survive sweep: %v", err)
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("orphan worktree %q should be removed by sweep", orphanDir)
	}
}

func TestCheckCleanGitIgnoresSymlinkedGitignoredDir(t *testing.T) {
	ctx := context.Background()
	repo := initTestGitRepo(t)
	// Add a trailing-slash `.gitignore` rule (standard in JS/Python/Rust repos).
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("node_modules/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", ".gitignore"}, {"commit", "-m", "ignore node_modules"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tabby Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Tabby Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "other_dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
	if err != nil {
		t.Fatal(err)
	}
	dir, _, err := wt.EnsureWorktree(ctx, repo, "T-0099")
	if err != nil {
		t.Fatal(err)
	}

	// Symlink to gitignored directory passes CheckCleanGit.
	if err := os.Symlink(filepath.Join(repo, "node_modules"), filepath.Join(dir, "node_modules")); err != nil {
		t.Fatal(err)
	}
	clean, statusOut, err := wt.CheckCleanGit(ctx, dir)
	if err != nil || !clean {
		t.Fatalf("expected clean tree with symlinked gitignored node_modules, got clean=%v out=%q err=%v", clean, statusOut, err)
	}

	// Symlink to a NON-ignored directory must still fail closed.
	if err := os.Symlink(filepath.Join(repo, "other_dir"), filepath.Join(dir, "other_dir")); err != nil {
		t.Fatal(err)
	}
	clean, statusOut, err = wt.CheckCleanGit(ctx, dir)
	if err != nil || clean || !strings.Contains(statusOut, "other_dir") {
		t.Fatalf("expected dirty tree for non-ignored symlink, got clean=%v out=%q err=%v", clean, statusOut, err)
	}
}

func TestPrepareWorkspaceModesAndMissingGit(t *testing.T) {
	ctx := context.Background()
	wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
	if err != nil {
		t.Fatal(err)
	}

	// Folder mode runs directly on plain or new directories without touching git.
	newFolder := filepath.Join(t.TempDir(), "fresh-dir")
	workDir, br, usedWT, err := wt.PrepareWorkspace(ctx, domain.Environment{Path: newFolder, Mode: domain.EnvModeFolder}, "T-0101")
	if err != nil || workDir != newFolder || br != "" || usedWT {
		t.Fatalf("folder mode failed: dir=%q br=%q wt=%v err=%v", workDir, br, usedWT, err)
	}

	// Git mode runs in place on a Git repo (even with 0 commits) without creating a worktree.
	zeroCommitRepo := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = zeroCommitRepo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, out)
	}
	workDir, br, usedWT, err = wt.PrepareWorkspace(ctx, domain.Environment{Path: zeroCommitRepo, Mode: domain.EnvModeGit}, "T-0102")
	if err != nil || workDir != zeroCommitRepo || br != "" || usedWT {
		t.Fatalf("git mode on 0-commit repo failed: dir=%q br=%q wt=%v err=%v", workDir, br, usedWT, err)
	}

	// Worktree mode fails fast on a 0-commit repo with clear guidance.
	if _, _, _, err := wt.PrepareWorkspace(ctx, domain.Environment{Path: zeroCommitRepo, Mode: domain.EnvModeWorktree}, "T-0103"); err == nil || !strings.Contains(err.Error(), "no commits yet") {
		t.Fatalf("expected no-commits error in worktree mode, got %v", err)
	}

	// Missing git on PATH fails fast with an explicit git-not-found error (never a fake non-git error).
	t.Setenv("PATH", t.TempDir())
	if _, err := wt.ValidateGitRepo(ctx, zeroCommitRepo); err == nil || !strings.Contains(err.Error(), "git CLI not found on PATH") {
		t.Fatalf("expected explicit missing-git error, got %v", err)
	}
	if _, _, _, err := wt.PrepareWorkspace(ctx, domain.Environment{Path: zeroCommitRepo, Mode: domain.EnvModeGit}, "T-0104"); err == nil || !strings.Contains(err.Error(), "git CLI not found on PATH") {
		t.Fatalf("expected explicit missing-git error in git mode, got %v", err)
	}
	// Folder mode still succeeds even when git is absent from PATH.
	if _, _, _, err := wt.PrepareWorkspace(ctx, domain.Environment{Path: newFolder, Mode: domain.EnvModeFolder}, "T-0105"); err != nil {
		t.Fatalf("expected folder mode to succeed without git on PATH, got %v", err)
	}
}

func TestWorktreeHasRemoteAndAutoMergeFailClosed(t *testing.T) {
	ctx := context.Background()
	wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
	if err != nil {
		t.Fatal(err)
	}

	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Tabby Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Tabby Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	repo := initTestGitRepo(t)
	wtDir, _, err := wt.EnsureWorktree(ctx, repo, "T-0200")
	if err != nil {
		t.Fatal(err)
	}

	// Local-only repository and its worktree report no remote.
	if has, err := wt.HasRemote(ctx, repo); err != nil || has {
		t.Fatalf("HasRemote(local-only repo) = (%v, %v), want (false, nil)", has, err)
	}
	if has, err := wt.HasRemote(ctx, wtDir); err != nil || has {
		t.Fatalf("HasRemote(local-only worktree) = (%v, %v), want (false, nil)", has, err)
	}

	// Adding a remote switches HasRemote to true for both primary repo and worktree.
	bare := t.TempDir()
	runGit(bare, "init", "--bare")
	runGit(repo, "remote", "add", "origin", bare)

	if has, err := wt.HasRemote(ctx, repo); err != nil || !has {
		t.Fatalf("HasRemote(with origin) = (%v, %v), want (true, nil)", has, err)
	}
	if has, err := wt.HasRemote(ctx, wtDir); err != nil || !has {
		t.Fatalf("HasRemote(worktree with origin) = (%v, %v), want (true, nil)", has, err)
	}

	// Removing the remote returns to false.
	runGit(repo, "remote", "remove", "origin")
	if has, err := wt.HasRemote(ctx, repo); err != nil || has {
		t.Fatalf("HasRemote(after remove) = (%v, %v), want (false, nil)", has, err)
	}

	// Fail closed on invalid paths, non-git directories, and canceled contexts.
	if has, err := wt.HasRemote(ctx, ""); err == nil || has {
		t.Fatalf("HasRemote(empty) = (%v, %v), want (false, error)", has, err)
	}
	if has, err := wt.HasRemote(ctx, filepath.Join(t.TempDir(), "does-not-exist")); err == nil || has {
		t.Fatalf("HasRemote(missing) = (%v, %v), want (false, error)", has, err)
	}
	if has, err := wt.HasRemote(ctx, t.TempDir()); err == nil || has {
		t.Fatalf("HasRemote(non-git) = (%v, %v), want (false, error)", has, err)
	}
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if has, err := wt.HasRemote(canceledCtx, repo); err == nil || has {
		t.Fatalf("HasRemote(canceled) = (%v, %v), want (false, error)", has, err)
	}

	// Dirty primary checkout fails AutoMerge without losing uncommitted work or deleting worktree.
	if err := os.WriteFile(filepath.Join(wtDir, "branch.txt"), []byte("from branch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(wtDir, "add", "branch.txt")
	runGit(wtDir, "commit", "-m", "branch commit")

	dirtyFile := filepath.Join(repo, "wip.txt")
	if err := os.WriteFile(dirtyFile, []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wt.AutoMerge(ctx, repo, "T-0200"); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("expected dirty primary checkout error from AutoMerge, got %v", err)
	}
	if _, err := os.Stat(wtDir); err != nil {
		t.Fatalf("expected worktree preserved after dirty AutoMerge failure: %v", err)
	}
	if err := os.Remove(dirtyFile); err != nil {
		t.Fatal(err)
	}

	// Merge conflict fails AutoMerge, aborts cleanly, and preserves worktree.
	if err := os.WriteFile(filepath.Join(wtDir, "README.md"), []byte("worktree side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(wtDir, "add", "README.md")
	runGit(wtDir, "commit", "-m", "worktree edit")

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("main side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repo, "add", "README.md")
	runGit(repo, "commit", "-m", "main edit")

	if _, _, err := wt.AutoMerge(ctx, repo, "T-0200"); err == nil || !strings.Contains(err.Error(), "aborted cleanly") {
		t.Fatalf("expected aborted merge conflict error from AutoMerge, got %v", err)
	}
	clean, statusOut, err := wt.CheckCleanGit(ctx, repo)
	if err != nil || !clean {
		t.Fatalf("expected clean primary checkout after conflict abort, got clean=%v out=%q err=%v", clean, statusOut, err)
	}
	if _, err := os.Stat(wtDir); err != nil {
		t.Fatalf("expected worktree preserved after conflict AutoMerge failure: %v", err)
	}

	// Missing git on PATH fails HasRemote closed with explicit error.
	t.Setenv("PATH", t.TempDir())
	if has, err := wt.HasRemote(ctx, repo); err == nil || has || !strings.Contains(err.Error(), "git CLI not found on PATH") {
		t.Fatalf("HasRemote(missing git) = (%v, %v), want explicit missing-git error", has, err)
	}
}

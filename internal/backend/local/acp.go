// SPDX-License-Identifier: Apache-2.0

package local

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/danicat/tabby/internal/backend"
	"github.com/danicat/tabby/internal/domain"
)

const (
	defaultIdleTimeout   = 20 * time.Minute
	defaultHardTimeout   = 60 * time.Minute
	defaultTeardownGrace = 5 * time.Second
	maxScannerBytes      = 4 << 20
)

var _ backend.Backend = (*Backend)(nil)

// CommandFactory builds the ACP subprocess command; tests inject this seam to
// verify the JSON-RPC handshake, watchdogs, and process-group teardown offline.
type CommandFactory func(ctx context.Context, tmpGeminiDir string, args []string) *exec.Cmd

// Config configures the local Antigravity ACP backend.
type Config struct {
	WorktreeRoot   string
	Binary         string
	Version        string
	TeardownGrace  time.Duration
	CommandFactory CommandFactory
}

// Backend runs Tabby stages locally via `agy acp --stdio` inside per-card git worktrees.
type Backend struct {
	binary        string
	version       string
	teardownGrace time.Duration
	cmdFactory    CommandFactory
	worktrees     *WorktreeManager

	mu   sync.RWMutex
	runs map[string]*runHandle
}

// New initializes a local ACP backend and its per-card worktree manager.
func New(cfg Config) (*Backend, error) {
	wt, err := NewWorktreeManager(cfg.WorktreeRoot)
	if err != nil {
		return nil, err
	}
	bin := strings.TrimSpace(cfg.Binary)
	if bin == "" {
		bin = "agy"
	}
	ver := strings.TrimSpace(cfg.Version)
	if ver == "" {
		ver = "dev"
	}
	grace := cfg.TeardownGrace
	if grace <= 0 {
		grace = defaultTeardownGrace
	}
	return &Backend{
		binary: bin, version: ver, teardownGrace: grace, cmdFactory: cfg.CommandFactory,
		worktrees: wt, runs: make(map[string]*runHandle),
	}, nil
}

func (b *Backend) Name() string                { return "local-acp" }
func (b *Backend) Worktrees() *WorktreeManager { return b.worktrees }

func (b *Backend) HealthCheck(ctx context.Context, workspace string) error {
	if ws := strings.TrimSpace(workspace); ws != "" {
		expanded, err := domain.ExpandHomePath(ws)
		if err != nil {
			return fmt.Errorf("invalid environment path %q: %w", ws, err)
		}
		if !filepath.IsAbs(expanded) {
			return fmt.Errorf("environment path %q must be an absolute local directory path", ws)
		}
		if info, statErr := os.Stat(expanded); statErr == nil && !info.IsDir() {
			return fmt.Errorf("environment path %q is not a directory", ws)
		}
	}
	if b.cmdFactory == nil {
		if _, err := exec.LookPath(b.binary); err != nil {
			return fmt.Errorf("antigravity CLI %q not found on PATH: install agy before running automatic columns", b.binary)
		}
		if strings.TrimSpace(workspace) == "" {
			if err := EnsureGitInstalled(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *Backend) Start(ctx context.Context, spec backend.RunSpec) (backend.RunHandle, error) {
	env, err := domain.NormalizeEnvironment(&spec.Environment)
	if err != nil {
		return nil, err
	}
	if env == nil {
		return nil, errors.New("card environment path is empty; assign a folder on the card before running an automatic stage")
	}
	spec.Environment = *env
	if err := b.HealthCheck(ctx, env.Path); err != nil {
		return nil, err
	}
	workDir, _, _, err := b.worktrees.PrepareWorkspace(ctx, *env, spec.CardID)
	if err != nil {
		return nil, err
	}
	runID := newRunID()
	runCtx, cancel := context.WithCancel(ctx)
	h := &runHandle{
		id: runID, events: make(chan backend.RunEvent, 256), done: make(chan struct{}), cancel: cancel,
	}
	b.mu.Lock()
	b.runs[runID] = h
	b.mu.Unlock()

	go b.execute(runCtx, h, spec, workDir)
	return h, nil
}

func (b *Backend) Cancel(ctx context.Context, runID string) error {
	b.mu.RLock()
	h := b.runs[runID]
	b.mu.RUnlock()
	if h == nil {
		return nil
	}
	h.mu.Lock()
	h.canceled = true
	h.mu.Unlock()
	h.cancel()
	select {
	case <-h.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *Backend) Probe(_ context.Context, runID string) (bool, error) {
	b.mu.RLock()
	h := b.runs[runID]
	b.mu.RUnlock()
	if h == nil {
		return false, nil
	}
	select {
	case <-h.done:
		return false, nil
	default:
		return true, nil
	}
}

type runHandle struct {
	id     string
	events chan backend.RunEvent
	done   chan struct{}
	cancel context.CancelFunc

	mu       sync.Mutex
	canceled bool
	result   backend.RunResult
}

func (h *runHandle) ID() string                      { return h.id }
func (h *runHandle) Events() <-chan backend.RunEvent { return h.events }
func (h *runHandle) Wait() backend.RunResult         { <-h.done; return h.result }

func (h *runHandle) emit(kind, msg string) {
	ev := backend.RunEvent{RunID: h.id, Kind: kind, Message: msg, Timestamp: time.Now().UTC()}
	select {
	case h.events <- ev:
	default:
	}
}

func (h *runHandle) finish(res backend.RunResult) {
	h.mu.Lock()
	h.result = res
	h.mu.Unlock()
	msg := fmt.Sprintf("%s: %s", res.Verdict.Outcome, res.Verdict.Summary)
	if res.Err != nil {
		msg = res.Err.Error()
	}
	h.emit("finished", msg)
	close(h.events)
	close(h.done)
}

func (b *Backend) execute(ctx context.Context, h *runHandle, spec backend.RunSpec, workDir string) {
	res := backend.RunResult{RunID: h.id}
	defer func() {
		h.finish(res)
		b.mu.Lock()
		delete(b.runs, h.id)
		b.mu.Unlock()
	}()

	tmpDir, err := os.MkdirTemp("", "tabby-acp-*")
	if err != nil {
		res.EnvError, res.Err = true, fmt.Errorf("create isolated ACP temp dir: %w", err)
		return
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	args := []string{
		"acp", "--stdio",
		"--gemini-dir", tmpDir,
		"--include-default-customizations=false",
		"--process-per-session",
		"--dangerously-skip-permissions",
	}
	var cmd *exec.Cmd
	if b.cmdFactory != nil {
		cmd = b.cmdFactory(ctx, tmpDir, args)
	} else {
		cmd = exec.Command(b.binary, args...)
	}
	cmd.Dir = workDir
	prepareCmd(cmd)

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		res.EnvError, res.Err = true, fmt.Errorf("open ACP stdin pipe: %w", err)
		return
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		res.EnvError, res.Err = true, fmt.Errorf("open ACP stdout pipe: %w", err)
		return
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	stderrBuf := backend.NewCappedBuffer(8192)
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		res.EnvError, res.Err = true, fmt.Errorf("start ACP process: %w", err)
		return
	}
	_ = stdinR.Close()
	_ = stdoutW.Close()

	pg, _ := attachProcessGroup(cmd)
	waitDone := make(chan struct{})
	go func() { _ = cmd.Wait(); close(waitDone) }()
	defer func() {
		_ = stdinW.Close()
		_ = stdoutR.Close()
		pg.terminate(waitDone, b.teardownGrace)
	}()

	h.emit("started", "ACP session started in "+workDir)
	idle, hard := spec.IdleTimeout, spec.HardTimeout
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	if hard <= 0 {
		hard = defaultHardTimeout
	}

	verdict, envErr, runErr := runACPSession(ctx, stdinW, stdoutR, spec, workDir, b.version, idle, hard, h)
	if runErr != nil {
		h.mu.Lock()
		canceled := h.canceled
		h.mu.Unlock()
		if canceled || ctx.Err() != nil {
			if ctx.Err() != nil {
				res.Err = ctx.Err()
			} else {
				res.Err = runErr
			}
			return
		}
		if envErr {
			if s := strings.TrimSpace(stderrBuf.String()); s != "" {
				runErr = fmt.Errorf("%w (stderr: %s)", runErr, s)
			}
		}
		res.EnvError, res.Err = envErr, runErr
		return
	}
	res.Verdict = verdict
}

type rpcMsg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func parseRPCIntID(raw json.RawMessage) (int, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, false
	}
	var id int
	if err := json.Unmarshal(trimmed, &id); err != nil {
		return 0, false
	}
	return id, true
}

func runACPSession(
	ctx context.Context, stdin io.Writer, stdout io.Reader,
	spec backend.RunSpec, workDir, clientVersion string, idleTimeout, hardTimeout time.Duration, h *runHandle,
) (backend.StageVerdict, bool, error) {
	type scanItem struct {
		line []byte
		err  error
	}
	lines := make(chan scanItem, 32)
	stopScan := make(chan struct{})
	defer close(stopScan)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), maxScannerBytes)
		for sc.Scan() {
			select {
			case lines <- scanItem{line: append([]byte(nil), sc.Bytes()...)}:
			case <-stopScan:
				return
			}
		}
		if err := sc.Err(); err != nil {
			select {
			case lines <- scanItem{err: err}:
			case <-stopScan:
			}
		}
	}()

	hardTimer, idleTimer := time.NewTimer(hardTimeout), time.NewTimer(idleTimeout)
	defer hardTimer.Stop()
	defer idleTimer.Stop()
	resetIdle := func() {
		if !idleTimer.Stop() {
			select {
			case <-idleTimer.C:
			default:
			}
		}
		idleTimer.Reset(idleTimeout)
	}

	var msgText strings.Builder
	lastActivity := "waiting for ACP response"
	nextID := 0
	send := func(method string, params any) (int, error) {
		nextID++
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": nextID, "method": method, "params": params})
		if err != nil {
			return 0, err
		}
		if _, err := stdin.Write(append(raw, '\n')); err != nil {
			return 0, fmt.Errorf("write %s: %w", method, err)
		}
		return nextID, nil
	}
	call := func(method string, params any) (json.RawMessage, error) {
		wantID, err := send(method, params)
		if err != nil {
			return nil, err
		}
		for {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-hardTimer.C:
				return nil, fmt.Errorf("ACP run exceeded hard timeout of %s (last activity: %s)", hardTimeout, lastActivity)
			case <-idleTimer.C:
				return nil, fmt.Errorf("ACP run stalled without heartbeat for %s (last activity: %s)", idleTimeout, lastActivity)
			case item, ok := <-lines:
				if !ok {
					return nil, errors.New("ACP process closed stdout before responding")
				}
				if item.err != nil {
					return nil, fmt.Errorf("read ACP stdout: %w", item.err)
				}
				if len(bytes.TrimSpace(item.line)) == 0 {
					continue
				}
				var m rpcMsg
				if json.Unmarshal(item.line, &m) != nil {
					continue
				}
				resetIdle()
				if m.Method != "" {
					if m.Method == "session/update" {
						if act := handleSessionUpdate(m.Params, &msgText, h); act != "" {
							lastActivity = act
						}
					} else if id := bytes.TrimSpace(m.ID); len(id) > 0 && !bytes.Equal(id, []byte("null")) {
						resp, err := json.Marshal(map[string]any{
							"jsonrpc": "2.0",
							"id":      json.RawMessage(id),
							"error": map[string]any{
								"code":    -32601,
								"message": fmt.Sprintf("method %q not supported by tabby ACP client", m.Method),
							},
						})
						if err == nil {
							_, _ = stdin.Write(append(resp, '\n'))
						}
					}
					continue
				}
				if id, ok := parseRPCIntID(m.ID); ok && id == wantID {
					if m.Error != nil {
						return nil, fmt.Errorf("ACP error %d: %s", m.Error.Code, m.Error.Message)
					}
					return m.Result, nil
				}
			}
		}
	}

	if _, err := call("initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "tabby", "version": clientVersion},
	}); err != nil {
		return backend.StageVerdict{}, true, err
	}
	mcpServers := []any{}
	if spec.WorkerMCP != nil && strings.TrimSpace(spec.WorkerMCP.URL) != "" {
		srvName := strings.TrimSpace(spec.WorkerMCP.Name)
		if srvName == "" {
			srvName = "task"
		}
		entry := map[string]any{
			"type": "http",
			"name": srvName,
			"url":  spec.WorkerMCP.URL,
		}
		if tok := strings.TrimSpace(spec.WorkerMCP.BearerToken); tok != "" {
			entry["headers"] = []map[string]string{
				{"name": "Authorization", "value": "Bearer " + tok},
			}
		}
		mcpServers = append(mcpServers, entry)
	}
	rawNew, err := call("session/new", map[string]any{"cwd": workDir, "mcpServers": mcpServers})
	if err != nil {
		return backend.StageVerdict{}, true, err
	}
	var newRes struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(rawNew, &newRes) != nil || strings.TrimSpace(newRes.SessionID) == "" {
		return backend.StageVerdict{}, true, errors.New("ACP session/new returned no sessionId")
	}
	if m := strings.TrimSpace(spec.Model); m != "" {
		if _, err := call("session/set_config_option", map[string]any{
			"sessionId": newRes.SessionID, "configId": "model", "value": m,
		}); err != nil {
			return backend.StageVerdict{}, true, err
		}
	}
	if _, err := call("session/set_config_option", map[string]any{
		"sessionId": newRes.SessionID, "configId": "mode", "value": "auto",
	}); err != nil {
		return backend.StageVerdict{}, true, err
	}
	if _, err := call("session/prompt", map[string]any{
		"sessionId": newRes.SessionID,
		"prompt":    []map[string]any{{"type": "text", "text": spec.Prompt}},
	}); err != nil {
		return backend.StageVerdict{}, true, err
	}
	_, _ = send("session/close", map[string]any{"sessionId": newRes.SessionID})

	verdict, err := parseStageVerdict(msgText.String())
	if err != nil && spec.WorkerMCP != nil {
		// When the scoped worker MCP is attached, the runner submits its verdict
		// natively via task_finish instead of raw stdout JSON. Let the orchestrator
		// check the recorded tool verdict before treating absence as an error.
		return backend.StageVerdict{}, false, nil
	}
	return verdict, false, err
}

func handleSessionUpdate(raw json.RawMessage, msgText *strings.Builder, h *runHandle) string {
	var env struct {
		Update struct {
			SessionUpdate string          `json:"sessionUpdate"`
			Name          string          `json:"name"`
			Title         string          `json:"title"`
			Status        string          `json:"status"`
			RawInput      json.RawMessage `json:"rawInput"`
			Content       struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return ""
	}
	u := env.Update
	switch u.SessionUpdate {
	case "tool_call":
		msgText.Reset()
		act := "tool_call: " + u.Name
		if u.Title != "" {
			act = "tool_call: " + u.Title
		}
		detail := act
		if trimmed := bytes.TrimSpace(u.RawInput); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) && !bytes.Equal(trimmed, []byte("{}")) {
			if len(trimmed) > 600 {
				trimmed = append(trimmed[:597], '.', '.', '.')
			}
			detail = act + "\n" + string(trimmed)
		}
		h.emit("tool_call", detail)
		return act
	case "tool_call_update":
		act := fmt.Sprintf("tool_call_update: %s (%s)", u.Name, u.Status)
		if txt := strings.TrimSpace(u.Content.Text); txt != "" {
			if len(txt) > 800 {
				txt = txt[:797] + "..."
			}
			h.emit("tool_update", act+"\n"+txt)
		} else {
			h.emit("tool_update", act)
		}
		return act
	case "agent_thought_chunk":
		if u.Content.Text != "" {
			h.emit("thought", u.Content.Text)
		} else {
			h.emit("heartbeat", "thinking")
		}
		return "thinking"
	case "agent_message_chunk":
		msgText.WriteString(u.Content.Text)
		if u.Content.Text != "" {
			h.emit("message", u.Content.Text)
		} else {
			h.emit("heartbeat", "writing response")
		}
		return "writing response"
	case "usage_update":
		act := "usage_update"
		h.emit("heartbeat", act)
		return act
	}
	return ""
}

func parseStageVerdict(raw string) (backend.StageVerdict, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return backend.StageVerdict{}, errors.New("worker produced an empty response instead of a JSON stage verdict")
	}
	objs := extractJSONObjects(s)
	if len(objs) == 0 {
		return backend.StageVerdict{}, errors.New("worker response does not contain a valid StageVerdict JSON object")
	}
	var lastErr error
	for i := len(objs) - 1; i >= 0; i-- {
		var v backend.StageVerdict
		if err := json.Unmarshal([]byte(objs[i]), &v); err != nil {
			lastErr = fmt.Errorf("worker response is not valid StageVerdict JSON: %w", err)
			continue
		}
		valid, err := backend.ValidateVerdict(v)
		if err == nil {
			return valid, nil
		}
		lastErr = err
	}
	return backend.StageVerdict{}, lastErr
}

func extractJSONObjects(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(s[i:]))
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			continue
		}
		out = append(out, string(raw))
		if off := int(dec.InputOffset()); off > 1 {
			i += off - 1
		}
	}
	return out
}

func newRunID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("run-%d-%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(b))
}

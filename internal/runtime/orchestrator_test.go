// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/backend"
	localbe "github.com/danicat/tabby/internal/backend/local"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/runtime"
	localstore "github.com/danicat/tabby/internal/store/local"
)

type fakeHandle struct {
	id     string
	events chan backend.RunEvent
	done   chan struct{}
	res    backend.RunResult
	cancel context.CancelFunc
}

func (h *fakeHandle) ID() string                      { return h.id }
func (h *fakeHandle) Events() <-chan backend.RunEvent { return h.events }
func (h *fakeHandle) Wait() backend.RunResult         { <-h.done; return h.res }

type fakeBackend struct {
	mu          sync.Mutex
	seq         int
	handler     func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult
	handles     map[string]*fakeHandle
	canceled    []string
	started     []backend.RunSpec
	probed      []string
	probeResult map[string]bool
}

func newFakeBackend(fn func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult) *fakeBackend {
	return &fakeBackend{handler: fn, handles: make(map[string]*fakeHandle)}
}

func (f *fakeBackend) Name() string                              { return "fake-acp" }
func (f *fakeBackend) HealthCheck(context.Context, string) error { return nil }

func (f *fakeBackend) Start(ctx context.Context, spec backend.RunSpec) (backend.RunHandle, error) {
	f.mu.Lock()
	f.seq++
	id := fmt.Sprintf("fake-run-%d", f.seq)
	f.started = append(f.started, spec)
	runCtx, cancel := context.WithCancel(ctx)
	h := &fakeHandle{id: id, events: make(chan backend.RunEvent, 16), done: make(chan struct{}), cancel: cancel}
	f.handles[id] = h
	f.mu.Unlock()

	go func() {
		emit := func(kind, msg string) {
			h.events <- backend.RunEvent{RunID: id, Kind: kind, Message: msg, Timestamp: time.Now().UTC()}
		}
		emit("started", "starting "+spec.CardID)
		res := f.handler(runCtx, spec, emit)
		res.RunID = id
		h.res = res
		close(h.events)
		close(h.done)
	}()
	return h, nil
}

func (f *fakeBackend) Cancel(ctx context.Context, runID string) error {
	f.mu.Lock()
	f.canceled = append(f.canceled, runID)
	h := f.handles[runID]
	f.mu.Unlock()
	if h == nil {
		return nil
	}
	h.cancel()
	select {
	case <-h.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeBackend) Probe(_ context.Context, runID string) (bool, error) {
	f.mu.Lock()
	f.probed = append(f.probed, runID)
	if alive, ok := f.probeResult[runID]; ok {
		f.mu.Unlock()
		return alive, nil
	}
	h := f.handles[runID]
	f.mu.Unlock()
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

func initGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitTest(t, dir, "init", "-b", "main")
	runGitTest(t, dir, "config", "user.name", "Tabby Test")
	runGitTest(t, dir, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "base.txt")
	runGitTest(t, dir, "commit", "-m", "init")
	return dir
}

func runGitTest(t *testing.T, dir string, args ...string) {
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

func newTestStore(t *testing.T) *localstore.Store {
	t.Helper()
	st, err := localstore.New(t.TempDir(), filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("localstore.New: %v", err)
	}
	return st
}

func saveColumns(t *testing.T, ctx context.Context, st *localstore.Store, roots []string, cols []domain.Column) {
	t.Helper()
	b, err := st.GetBoard(ctx)
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	b.WorkspaceRoots = roots
	b.Columns = cols
	if _, err := st.SaveBoard(ctx, b); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
}

func testTimeout(d time.Duration) time.Duration {
	// Windows CI runners under go test -race contend on NTFS FlushFileBuffers
	// (f.Sync), LockFileEx, and git.exe subprocess spawns; scale poll budgets
	// cleanly so slow I/O never causes spurious timeouts.
	if goruntime.GOOS == "windows" {
		if scaled := d * 4; scaled > 20*time.Second {
			return scaled
		}
		return 20 * time.Second
	}
	return d
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	timeout = testTimeout(timeout)
	pollInterval := 20 * time.Millisecond
	if goruntime.GOOS == "windows" {
		pollInterval = 50 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(pollInterval)
	}
	t.Fatalf("timed out waiting for: %s (after %s)", desc, timeout)
}

func hasEventContaining(events []domain.Event, kind, substr string) bool {
	for _, ev := range events {
		if ev.Kind == kind && strings.Contains(ev.Body, substr) {
			return true
		}
	}
	return false
}

func TestDownstreamFirstSchedulingAndSkipWorkspaceLessCards(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "intake", Label: "Intake", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "verify", Label: "Verify", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	// Informational card with no workspace in an automatic column must be skipped cleanly.
	cNote, err := st.CreateCard(ctx, domain.CreateCard{Title: "shower-thought note", Column: "verify", Tags: []string{"shower-thought"}})
	if err != nil {
		t.Fatal(err)
	}
	cUpstream, err := st.CreateCard(ctx, domain.CreateCard{Title: "upstream build", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})
	if err != nil {
		t.Fatal(err)
	}
	cDownstream, err := st.CreateCard(ctx, domain.CreateCard{Title: "downstream verify", Column: "verify", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var order []string
	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		mu.Lock()
		order = append(order, spec.ColumnID+":"+spec.CardID)
		mu.Unlock()
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Stage passed."}}
	})

	var changeCount atomic.Int32
	orch, err := runtime.New(runtime.Config{
		Repo:         st,
		Backend:      fb,
		TickInterval: 40 * time.Millisecond,
		OnChange:     func() { changeCount.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 5*time.Second, func() bool {
		a, _ := st.GetCard(ctx, cUpstream.ID)
		b, _ := st.GetCard(ctx, cDownstream.ID)
		return a.Column == "shipped" && b.Column == "shipped"
	}, "workspace cards reach shipped")

	cancel()
	<-done

	mu.Lock()
	first := order[0]
	mu.Unlock()
	if first != "verify:"+cDownstream.ID {
		t.Fatalf("expected downstream verify:%s dispatched first, got order=%v", cDownstream.ID, order)
	}
	note, err := st.GetCard(context.Background(), cNote.ID)
	if err != nil {
		t.Fatalf("GetCard(%s): %v", cNote.ID, err)
	}
	if note.Column != "verify" || note.ActiveRun != nil || note.Escalated {
		t.Fatalf("expected workspace-less card untouched in verify, got col=%q lease=%+v escalated=%v", note.Column, note.ActiveRun, note.Escalated)
	}
	if changeCount.Load() == 0 {
		t.Fatal("expected OnChange callbacks on transitions")
	}
}

func TestWorkspaceConfinementEscalatesDisallowedCard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	allowedRepo := initGitRepo(t)
	outsideRepo := initGitRepo(t)

	// Create card under an initial root, then tighten workspace_roots so the card falls outside.
	saveColumns(t, ctx, st, []string{filepath.Dir(outsideRepo)}, []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})
	cOutside, err := st.CreateCard(ctx, domain.CreateCard{Title: "outside repo", Column: "build", Environment: &domain.Environment{Path: outsideRepo, Mode: domain.EnvModeWorktree}})
	if err != nil {
		t.Fatal(err)
	}
	// Restrict workspace_roots to only allowedRepo's parent directory.
	saveColumns(t, ctx, st, []string{allowedRepo}, []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	var starts atomic.Int32
	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		starts.Add(1)
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Built cleanly."}}
	})
	orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 3*time.Second, func() bool {
		c, _ := st.GetCard(ctx, cOutside.ID)
		return c.Escalated && hasEventContaining(c.Events, "escalated", "workspace_roots")
	}, "disallowed workspace escalated cleanly")

	time.Sleep(100 * time.Millisecond)
	if starts.Load() != 0 {
		t.Fatalf("backend must never start for disallowed workspace, got %d start(s)", starts.Load())
	}

	// Add the needed root and post a human comment to clear escalation and retry.
	b, _ := st.GetBoard(ctx)
	b.WorkspaceRoots = append(b.WorkspaceRoots, filepath.Dir(outsideRepo))
	if _, err := st.SaveBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent(ctx, cOutside.ID, domain.Event{
		Author: domain.AuthorHuman, Kind: "commented", Body: "Added workspace root, please retry.",
	}); err != nil {
		t.Fatal(err)
	}
	orch.Notify()

	waitFor(t, 3*time.Second, func() bool {
		c, _ := st.GetCard(ctx, cOutside.ID)
		return c.Column == "done"
	}, "card advances once workspace root is allowed")

	cancel()
	<-done
}

func TestQualityGatesCheckboxesCmdGitAndAutoMerge(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
	if err != nil {
		t.Fatal(err)
	}

	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "triage", Label: "Triage", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{
			ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay,
			RequireDiff: true, RequireCleanGit: true,
			Gates:      []domain.GateCmd{{Name: "check", Command: "test -f ok.flag", Timeout: 5 * time.Second}},
			MaxRetries: 5, RejectTo: "triage",
		},
		{
			ID: "release", Label: "Release", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay,
			AutoMerge: true, MaxRetries: 5, RejectTo: "triage",
		},
		{ID: "finished", Label: "Finished", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	cardGate, _ := st.CreateCard(ctx, domain.CreateCard{
		Title: "failing gate", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}, Description: "- [ ] unchecked boxes do not block black-box runners",
	})
	cardNoDiff, _ := st.CreateCard(ctx, domain.CreateCard{
		Title: "empty diff", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}, Description: "- [x] checked",
	})
	cardPass, _ := st.CreateCard(ctx, domain.CreateCard{
		Title: "real feature", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}, Description: "- [ ] unchecked criteria allowed",
	})

	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		workDir, _, err := wt.EnsureWorktree(ctx, spec.Environment.Path, spec.CardID)
		if err != nil {
			return backend.RunResult{EnvError: true, Err: err}
		}
		if spec.CardID == cardPass.ID && spec.ColumnID == "build" {
			if err := os.WriteFile(filepath.Join(workDir, "ok.flag"), []byte("1\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			if err := os.WriteFile(filepath.Join(workDir, "feature.go"), []byte("package demo\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			if err := os.WriteFile(filepath.Join(workDir, "report.md"), []byte("# Audit Report\n\nVerified.\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			runGitTest(t, workDir, "add", "ok.flag", "feature.go", "report.md")
			runGitTest(t, workDir, "commit", "-m", "implement feature")
			return backend.RunResult{Verdict: backend.StageVerdict{
				Outcome:     backend.VerdictAdvance,
				Summary:     "All checks passed.",
				Attachments: []string{"report.md", "../../../etc/passwd"},
			}}
		}
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Worker finished its checks."}}
	})

	orch, err := runtime.New(runtime.Config{
		Repo: st, Backend: fb, Workspace: wt, TickInterval: 30 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 5*time.Second, func() bool {
		c2, _ := st.GetCard(ctx, cardGate.ID)
		c4, _ := st.GetCard(ctx, cardPass.ID)
		return c2.Column == "triage" && c4.Column == "finished"
	}, "cards processed through quality gates")

	cGate, _ := st.GetCard(ctx, cardGate.ID)
	if cGate.FactStrip == nil || len(cGate.FactStrip.GateResults) != 1 || cGate.FactStrip.GateResults[0].Passed {
		t.Fatalf("expected failing GateResult in FactStrip, got %+v", cGate.FactStrip)
	}
	if !hasEventContaining(cGate.Events, "rejected", "Worker finished its checks.") {
		t.Fatalf("expected gate rejection to preserve worker summary, events=%+v", cGate.Events)
	}
	cPass, _ := st.GetCard(ctx, cardPass.ID)
	if cPass.FactStrip == nil || len(cPass.FactStrip.HeadSHA) < 7 || !strings.Contains(cPass.FactStrip.DiffStat, "feature.go") {
		t.Fatalf("expected real HeadSHA and DiffStat after AutoMerge, got %+v", cPass.FactStrip)
	}
	foundReport := false
	for _, ev := range cPass.Events {
		for _, m := range ev.Media {
			if m.FileName == "report.md" {
				foundReport = true
			}
		}
	}
	if !foundReport {
		t.Fatalf("expected runner attachment report.md ingested onto card events, events=%+v", cPass.Events)
	}
	if !hasEventContaining(cPass.Events, "moved", "outside the task workspace") {
		t.Fatalf("expected warning for path-traversal attachment, events=%+v", cPass.Events)
	}
	if _, err := os.Stat(filepath.Join(repo, "feature.go")); err != nil {
		t.Fatalf("expected feature.go merged to main repo: %v", err)
	}
	if _, err := os.Stat(wt.WorktreePath(cardPass.ID)); !os.IsNotExist(err) {
		t.Fatal("expected worktree cleaned up after AutoMerge/MarksDone")
	}

	// Verify RequireDiff + RequireCleanGit explicitly on a dedicated column without ok.flag gate.
	b, _ := st.GetBoard(ctx)
	b.Columns = append(b.Columns, domain.Column{
		ID: "diff_check", Label: "Diff Check", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay,
		RequireDiff: true, RequireCleanGit: true, MaxRetries: 5, RejectTo: "triage",
	})
	if _, err := st.SaveBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	_, _ = st.MoveCards(ctx, domain.MoveCards{CardIDs: []string{cardNoDiff.ID}, ToColumn: "diff_check", Author: domain.AuthorHuman})
	orch.Notify()
	waitFor(t, 5*time.Second, func() bool {
		c, _ := st.GetCard(ctx, cardNoDiff.ID)
		return c.Column == "triage" && hasEventContaining(c.Events, "rejected", "no code changes")
	}, "cardNoDiff rejected for empty diff")

	cancel()
	<-done
}

func TestMidRunHumanDragGuard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "triage", Label: "Triage", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})
	card, _ := st.CreateCard(ctx, domain.CreateCard{Title: "dragged mid-run", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})

	started := make(chan struct{})
	release := make(chan struct{})
	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		close(started)
		<-release
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Should be discarded."}}
	})
	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 50 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	<-started
	_, err := st.MoveCards(ctx, domain.MoveCards{
		CardIDs: []string{card.ID}, ToColumn: "triage", Author: domain.AuthorHuman, OverrideLease: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	time.Sleep(120 * time.Millisecond)

	fresh, _ := st.GetCard(ctx, card.ID)
	if fresh.Column != "triage" {
		t.Fatalf("expected human drag preserved in triage, got %q", fresh.Column)
	}
	cancel()
	<-done
}

func TestRejectBounceMaxRetriesAndBlockedEscalation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "triage", Label: "Triage", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "verify", Label: "Verify", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxRetries: 2, RejectTo: "triage"},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})
	cReject, _ := st.CreateCard(ctx, domain.CreateCard{Title: "flaky", Column: "verify", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})
	cBlocked, _ := st.CreateCard(ctx, domain.CreateCard{Title: "needs input", Column: "verify", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})

	var calls atomic.Int32
	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		calls.Add(1)
		if spec.CardID == cBlocked.ID {
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictBlocked, Summary: "Need API credentials."}}
		}
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictReject, Summary: "Tests still failing."}}
	})

	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 30 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	// Bounce 1 -> triage, move back -> Bounce 2 -> triage, move back -> Escalate!
	for i := 1; i <= 2; i++ {
		waitFor(t, 3*time.Second, func() bool {
			c, _ := st.GetCard(ctx, cReject.ID)
			return c.Column == "triage" && domain.ComputeBounceCounts(c.Events)["verify"] == i
		}, fmt.Sprintf("bounce %d to triage", i))
		_, err := st.MoveCards(ctx, domain.MoveCards{CardIDs: []string{cReject.ID}, ToColumn: "verify", Author: domain.AuthorHuman})
		if err != nil {
			t.Fatal(err)
		}
		orch.Notify()
	}

	waitFor(t, 3*time.Second, func() bool {
		c1, _ := st.GetCard(ctx, cReject.ID)
		c2, _ := st.GetCard(ctx, cBlocked.ID)
		return c1.Escalated && hasEventContaining(c1.Events, "escalated", "Retry limit") &&
			c2.Escalated && hasEventContaining(c2.Events, "escalated", "Blocked")
	}, "both cards escalated")

	// Ensure escalated cards do NOT loop on subsequent ticks.
	before := calls.Load()
	time.Sleep(120 * time.Millisecond)
	if calls.Load() != before {
		t.Fatalf("escalated cards re-dispatched in a loop: calls %d -> %d", before, calls.Load())
	}
	cancel()
	<-done
}

func TestEnvErrorTwoStrikeCircuitBreaker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "triage", Label: "Triage", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxRetries: 2, RejectTo: "triage"},
	})
	card, _ := st.CreateCard(ctx, domain.CreateCard{Title: "infra test", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})

	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		return backend.RunResult{EnvError: true, Err: fmt.Errorf("quota exceeded")}
	})
	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 30 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 3*time.Second, func() bool {
		b, err := st.GetBoard(ctx)
		if err != nil {
			return false
		}
		col := b.FindColumn("build")
		if col == nil || col.State != domain.ColumnStatePaused {
			return false
		}
		c, err := st.GetCard(ctx, card.ID)
		if err != nil {
			return false
		}
		return hasEventContaining(c.Events, "column_paused", "2 consecutive infrastructure errors")
	}, "column auto-paused and column_paused event recorded after 2 EnvErrors")

	fresh, _ := st.GetCard(ctx, card.ID)
	if domain.ComputeBounceCounts(fresh.Events)["build"] != 0 {
		t.Fatalf("EnvError must NOT increment card bounce count, got %v", domain.ComputeBounceCounts(fresh.Events))
	}
	if fresh.Column != "build" {
		t.Fatalf("EnvError must NOT bounce card out of column, got %q", fresh.Column)
	}
	if !hasEventContaining(fresh.Events, "column_paused", "2 consecutive infrastructure errors") {
		t.Fatalf("expected actionable column_paused event, got %+v", fresh.Events)
	}
	cancel()
	<-done
}

func TestColumnPausedSafeDrainVsStoppedEmergencyStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})
	c1, _ := st.CreateCard(ctx, domain.CreateCard{Title: "first", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})
	c2, _ := st.CreateCard(ctx, domain.CreateCard{Title: "second", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})

	started1 := make(chan struct{})
	release1 := make(chan struct{})
	started2 := make(chan struct{})

	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		if spec.CardID == c1.ID {
			close(started1)
			<-release1
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Drained cleanly."}}
		}
		close(started2)
		<-ctx.Done()
		return backend.RunResult{Err: ctx.Err()}
	})

	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 40 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	// Safe Drain: pause column while c1 is active -> c1 finishes and advances, c2 does NOT start.
	<-started1
	b, _ := st.GetBoard(ctx)
	b.FindColumn("build").State = domain.ColumnStatePaused
	_, _ = st.SaveBoard(ctx, b)
	orch.Notify()
	close(release1)

	waitFor(t, 3*time.Second, func() bool {
		x, _ := st.GetCard(ctx, c1.ID)
		return x.Column == "shipped"
	}, "c1 finishes during safe drain")
	time.Sleep(100 * time.Millisecond)
	if len(orch.LiveRuns()) != 0 {
		t.Fatalf("c2 must not start while column is paused, live=%+v", orch.LiveRuns())
	}

	// Emergency Stop: resume column so c2 starts, then stop column -> c2 canceled immediately!
	b, _ = st.GetBoard(ctx)
	b.FindColumn("build").State = domain.ColumnStatePlay
	_, _ = st.SaveBoard(ctx, b)
	orch.Notify()
	<-started2

	b, _ = st.GetBoard(ctx)
	b.FindColumn("build").State = domain.ColumnStateStopped
	_, _ = st.SaveBoard(ctx, b)
	orch.Notify()

	waitFor(t, 3*time.Second, func() bool {
		x, _ := st.GetCard(ctx, c2.ID)
		return len(orch.LiveRuns()) == 0 && x.ActiveRun == nil && x.Column == "build"
	}, "c2 canceled immediately on emergency stop")

	cancel()
	<-done
}

func TestLeaderLockContentionGracefulShutdownAndInspectors(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	repo := initGitRepo(t)
	lockPath := filepath.Join(t.TempDir(), "leader.lock")

	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})
	card, err := st.CreateCard(ctx, domain.CreateCard{Title: "shutdown test", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	fb1 := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		emit("heartbeat", "working hard")
		close(started)
		<-ctx.Done()
		return backend.RunResult{Err: ctx.Err()}
	})
	fb2 := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Completed by new leader."}}
	})

	orch1, err := runtime.New(runtime.Config{Repo: st, Backend: fb1, LeaderLockPath: lockPath, TickInterval: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	orch2, err := runtime.New(runtime.Config{Repo: st, Backend: fb2, LeaderLockPath: lockPath, TickInterval: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}

	ctx1, cancel1 := context.WithCancel(ctx)
	ctx2, cancel2 := context.WithCancel(ctx)
	defer cancel2()

	done1 := make(chan error, 1)
	go func() { done1 <- orch1.Run(ctx1) }()
	select {
	case <-started:
	case err := <-done1:
		t.Fatalf("orch1.Run exited before starting card run: %v", err)
	case <-time.After(testTimeout(5 * time.Second)):
		t.Fatal("timed out waiting for orch1 to start card run")
	}

	// Inspect live runs and log while active.
	var live []domain.LiveRun
	waitFor(t, 5*time.Second, func() bool {
		live = orch1.LiveRuns()
		return len(live) == 1 && live[0].CardID == card.ID
	}, "orch1 registers active live run")
	waitFor(t, 5*time.Second, func() bool {
		return strings.Contains(orch1.RunLog(live[0].RunID), "working hard")
	}, "RunLog contains formatted heartbeat message")

	// Start standby orchestrator 2; must NOT take leadership while orch1 holds lock.
	done2 := make(chan error, 1)
	go func() { done2 <- orch2.Run(ctx2) }()
	waitFor(t, 5*time.Second, func() bool {
		return orch2.LeaderLockContentionCount() >= 2
	}, "standby orchestrator contends on leader lock")
	if !orch1.IsLeader() || orch2.IsLeader() {
		t.Fatalf("expected orch1 leader=true, orch2 leader=false; got %v / %v", orch1.IsLeader(), orch2.IsLeader())
	}

	// Graceful shutdown of orch1: cancels run, calls Backend.Cancel, releases card lease, unlocks leader lock!
	cancel1()
	if err := <-done1; err != nil {
		t.Fatalf("orch1.Run returned error: %v", err)
	}
	if orch1.IsLeader() {
		t.Fatal("expected orch1 leader=false after graceful shutdown")
	}
	fb1.mu.Lock()
	canceledCount := len(fb1.canceled)
	fb1.mu.Unlock()
	if canceledCount == 0 {
		t.Fatal("expected graceful shutdown to call Backend.Cancel")
	}

	// Wake standby immediately so it acquires leadership and completes the released card cleanly!
	orch2.Notify()
	waitFor(t, 5*time.Second, func() bool {
		c, err := st.GetCard(ctx, card.ID)
		return err == nil && orch2.IsLeader() && c.Column == "shipped"
	}, "orch2 promotes to leader and advances card")

	cancel2()
	if err := <-done2; err != nil {
		t.Fatalf("orch2.Run returned error: %v", err)
	}
}

func TestCancelRunManual(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})
	card, _ := st.CreateCard(ctx, domain.CreateCard{Title: "cancel me", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})

	started := make(chan struct{})
	var once sync.Once
	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return backend.RunResult{Err: ctx.Err()}
	})
	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 5 * time.Second})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	<-started
	b, _ := st.GetBoard(ctx)
	b.FindColumn("build").State = domain.ColumnStatePaused
	_, _ = st.SaveBoard(ctx, b)

	if err := orch.CancelRun(ctx, card.ID); err != nil {
		t.Fatalf("CancelRun: %v", err)
	}
	fresh, _ := st.GetCard(ctx, card.ID)
	if fresh.ActiveRun != nil || !hasEventContaining(fresh.Events, "run_canceled", "canceled") {
		t.Fatalf("expected released claim and run_canceled event, got lease=%+v events=%+v", fresh.ActiveRun, fresh.Events)
	}
	cancel()
	<-done
}

func TestStartupLeaseRecoveryUsesBackendRunIDAndExpiresLeases(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePaused},
	})
	now := time.Now().UTC()
	cExpired, _ := st.CreateCard(ctx, domain.CreateCard{Title: "expired", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})
	cEmptyBackend, _ := st.CreateCard(ctx, domain.CreateCard{Title: "empty backend", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})
	cDead, _ := st.CreateCard(ctx, domain.CreateCard{Title: "dead run", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})
	cAlive, _ := st.CreateCard(ctx, domain.CreateCard{Title: "alive run", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})

	_, _ = st.ClaimCard(ctx, cExpired.ID, domain.RunLease{
		RunID: "lease-exp", BackendRunID: "be-exp:1", ColumnID: "build", Backend: "fake-acp",
		ClaimedAt: now.Add(-time.Hour), ExpiresAt: now.Add(-time.Minute),
	})
	_, _ = st.ClaimCard(ctx, cEmptyBackend.ID, domain.RunLease{
		RunID: "lease-empty", ColumnID: "build", Backend: "fake-acp",
		ClaimedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	_, _ = st.ClaimCard(ctx, cDead.ID, domain.RunLease{
		RunID: "lease-dead", BackendRunID: "prod/tabby-dead:1", ColumnID: "build", Backend: "fake-acp",
		ClaimedAt: now, ExpiresAt: now.Add(time.Hour),
	})
	_, _ = st.ClaimCard(ctx, cAlive.ID, domain.RunLease{
		RunID: "lease-alive", BackendRunID: "prod/tabby-alive:1", ColumnID: "build", Backend: "fake-acp",
		ClaimedAt: now, ExpiresAt: now.Add(time.Hour),
	})

	fb := newFakeBackend(func(context.Context, backend.RunSpec, func(string, string)) backend.RunResult {
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "ok"}}
	})
	fb.probeResult = map[string]bool{
		"prod/tabby-dead:1":  false,
		"prod/tabby-alive:1": true,
	}

	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: time.Hour})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 3*time.Second, func() bool {
		a, _ := st.GetCard(ctx, cExpired.ID)
		b, _ := st.GetCard(ctx, cEmptyBackend.ID)
		c, _ := st.GetCard(ctx, cDead.ID)
		return a.ActiveRun == nil && b.ActiveRun == nil && c.ActiveRun == nil
	}, "stale leases released on startup")

	aliveCard, _ := st.GetCard(ctx, cAlive.ID)
	if aliveCard.ActiveRun == nil || aliveCard.ActiveRun.BackendRunID != "prod/tabby-alive:1" {
		t.Fatalf("expected alive remote lease preserved, got %+v", aliveCard.ActiveRun)
	}
	fb.mu.Lock()
	probed := append([]string(nil), fb.probed...)
	fb.mu.Unlock()
	for _, id := range probed {
		if strings.HasPrefix(id, "lease-") {
			t.Fatalf("Probe must receive BackendRunID, not lease ID %q (all probed: %v)", id, probed)
		}
	}
	cancel()
	<-done
}

func TestRemoteBackendQualityGatesFailClosed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	sentinel := filepath.Join(t.TempDir(), "must-not-exist")
	ws := t.TempDir()
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "triage", Label: "Triage", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{
			ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay,
			RequireDiff: true,
			Gates:       []domain.GateCmd{{Name: "unit", Command: "touch " + sentinel}},
			MaxRetries:  5, RejectTo: "triage",
		},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	cMissingGate, _ := st.CreateCard(ctx, domain.CreateCard{Title: "missing gate", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})
	cFailedGate, _ := st.CreateCard(ctx, domain.CreateCard{Title: "failed gate", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})
	cNoDiff, _ := st.CreateCard(ctx, domain.CreateCard{Title: "no diff", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})
	cPass, _ := st.CreateCard(ctx, domain.CreateCard{Title: "passes all", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})

	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		switch spec.CardID {
		case cMissingGate.ID:
			return backend.RunResult{
				Verdict:  backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "done"},
				DiffStat: "1 file changed",
			}
		case cFailedGate.ID:
			return backend.RunResult{
				Verdict:     backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "done"},
				GateResults: []domain.GateResult{{Name: "unit", Passed: false, ExitCode: 1, OutputTail: "FAIL"}},
				DiffStat:    "1 file changed",
			}
		case cNoDiff.ID:
			return backend.RunResult{
				Verdict:     backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "done"},
				GateResults: []domain.GateResult{{Name: "unit", Passed: true, ExitCode: 0}},
			}
		default:
			return backend.RunResult{
				Verdict:     backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "all green"},
				GateResults: []domain.GateResult{{Name: "unit", Passed: true, ExitCode: 0}},
				HeadSHA:     "abc1234",
				DiffStat:    "2 files changed",
			}
		}
	})

	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 30 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 5*time.Second, func() bool {
		a, _ := st.GetCard(ctx, cMissingGate.ID)
		b, _ := st.GetCard(ctx, cFailedGate.ID)
		c, _ := st.GetCard(ctx, cNoDiff.ID)
		d, _ := st.GetCard(ctx, cPass.ID)
		return a.Column == "triage" && b.Column == "triage" && c.Column == "triage" && d.Column == "done"
	}, "remote quality gates enforced fail-closed")

	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("remote gate command must NEVER execute locally via sh -c")
	}
	a, _ := st.GetCard(ctx, cMissingGate.ID)
	if !hasEventContaining(a.Events, "rejected", "did not report result for required gate") {
		t.Fatalf("expected missing remote gate rejection, events=%+v", a.Events)
	}
	c, _ := st.GetCard(ctx, cNoDiff.ID)
	if !hasEventContaining(c.Events, "rejected", "reported no code diff") {
		t.Fatalf("expected missing remote diff rejection, events=%+v", c.Events)
	}
	cancel()
	<-done
}

func TestFinalAutomaticColumnHaltsAfterCompleted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
	})
	card, _ := st.CreateCard(ctx, domain.CreateCard{Title: "ship it", Column: "deploy", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})

	var calls atomic.Int32
	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		calls.Add(1)
		return backend.RunResult{
			Verdict:  backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Deployed to prod."},
			HeadSHA:  "deadbeef",
			DiffStat: "1 file changed",
		}
	})
	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 30 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 3*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		return hasEventContaining(c.Events, "completed", "Deployed to prod.")
	}, "final automatic column completes once")

	time.Sleep(150 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 run in final automatic column, got %d", got)
	}
	fresh, _ := st.GetCard(ctx, card.ID)
	if fresh.FactStrip == nil || fresh.FactStrip.HeadSHA != "deadbeef" {
		t.Fatalf("expected FactStrip persisted on completed card, got %+v", fresh.FactStrip)
	}

	// Human comment clears completed halt and triggers one more run.
	_, _ = st.AppendEvent(ctx, card.ID, domain.Event{
		Author: domain.AuthorHuman, Kind: "commented", Body: "Re-deploy please",
	})
	orch.Notify()
	waitFor(t, 3*time.Second, func() bool { return calls.Load() == 2 }, "re-dispatch after human comment")
	time.Sleep(120 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected halt after second completion, got %d runs", got)
	}

	cancel()
	<-done
}

func TestStagePromptInjectsWorkflowAndColumnInstructions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	if _, err := st.SaveWorkflow(ctx, domain.Workflow{
		Name:  "custom_qa",
		Title: "Custom QA",
		Body:  "Verify every interactive control in a real browser.",
	}); err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}

	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "wf_only", Label: "WF Only", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Workflow: "custom_qa"},
		{ID: "both", Label: "Both", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Workflow: "custom_qa", Prompt: "Also check mobile viewport."},
		{ID: "prompt_only", Label: "Prompt Only", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Prompt: "Run smoke checks."},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	card, err := st.CreateCard(ctx, domain.CreateCard{Title: "Prompt test", Column: "wf_only", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	taskSpecs := make(map[string]string)
	prompts := make(map[string]string)
	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		readJSON := callWorkerTaskRead(t, runCtx, spec)
		mu.Lock()
		prompts[spec.ColumnID] = spec.Prompt
		taskSpecs[spec.ColumnID] = readJSON
		mu.Unlock()
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "ok"}}
	})

	orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 25 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 5*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		return c.Column == "done"
	}, "card advances through wf_only, both, and prompt_only")

	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()

	if p := prompts["wf_only"]; !strings.Contains(p, "task_read") || strings.Contains(p, "card") {
		t.Fatalf("wf_only startup prompt mismatch:\n%s", p)
	}
	if s := taskSpecs["wf_only"]; !strings.Contains(s, "Verify every interactive control in a real browser.") {
		t.Fatalf("wf_only task_read mismatch:\n%s", s)
	}
	if s := taskSpecs["both"]; !strings.Contains(s, "Also check mobile viewport.") || strings.Contains(s, "Verify every interactive control") {
		t.Fatalf("both (override) task_read mismatch:\n%s", s)
	}
	if s := taskSpecs["prompt_only"]; !strings.Contains(s, "Run smoke checks.") {
		t.Fatalf("prompt_only task_read mismatch:\n%s", s)
	}
}

func TestStagePromptInjectsTagDescriptions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	spikePrompt := strings.Repeat("Spikes are exploratory tasks designed to reduce uncertainty. ", 8) + "\n\nPropose concrete tradeoffs and mockups before writing production code."
	if _, err := st.SaveTag(ctx, domain.TagDef{
		Name:        "spike",
		Description: spikePrompt,
	}); err != nil {
		t.Fatalf("SaveTag spike: %v", err)
	}
	if _, err := st.SaveTag(ctx, domain.TagDef{
		Name:        "unused-tag",
		Description: "This guidance belongs to an unrelated tag and must not appear.",
	}); err != nil {
		t.Fatalf("SaveTag unused: %v", err)
	}
	if _, err := st.SaveTag(ctx, domain.TagDef{
		Name: "blank-tag",
	}); err != nil {
		t.Fatalf("SaveTag blank: %v", err)
	}

	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "work", Label: "Work", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Prompt: "Complete the task."},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	card, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Investigate architecture",
		Column:      "work",
		Tags:        []string{"Spike", "blank-tag", "unregistered"},
		Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var gotRead string
	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		txt := callWorkerTaskRead(t, runCtx, spec)
		mu.Lock()
		gotRead = txt
		mu.Unlock()
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "ok"}}
	})

	orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 25 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	waitFor(t, 5*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		return c.Column == "done"
	}, "card advances through work")

	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()

	if !strings.Contains(gotRead, "Propose concrete tradeoffs and mockups before writing production code.") {
		t.Fatalf("expected full spike tag mini-prompt in task_read, got:\n%s", gotRead)
	}
	if strings.Contains(gotRead, "unused-tag") || strings.Contains(gotRead, "unrelated tag") {
		t.Fatalf("unrelated tag description leaked into task_read:\n%s", gotRead)
	}
	if strings.Contains(gotRead, `"name": "blank-tag"`) || strings.Contains(gotRead, `"name": "unregistered"`) {
		t.Fatalf("tags without descriptions should not emit empty label_guidance entries:\n%s", gotRead)
	}

	// Verify a fresh Orchestrator instance (simulating a Tabby restart) still returns
	// the persisted Prompt, Conversation, and Log for the completed card.
	freshOrch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 25 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	persisted, ok := freshOrch.RunDetail("", card.ID)
	if !ok {
		t.Fatalf("expected persisted RunDetail after orchestrator restart for %s", card.ID)
	}
	if !strings.Contains(persisted.Prompt, "task_read") {
		t.Fatalf("persisted startup prompt mismatch:\n%s", persisted.Prompt)
	}
}

func TestSkipGitGatesConfigurablePerTag(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	wt, err := localbe.NewWorktreeManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewWorktreeManager: %v", err)
	}

	// Configure a custom "research" tag with skip_git_gates=true.
	if _, err := st.SaveTag(ctx, domain.TagDef{
		Name:         "research",
		Description:  "Deliver written findings; no Git diff required.",
		SkipGitGates: true,
	}); err != nil {
		t.Fatalf("SaveTag research: %v", err)
	}

	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "triage", Label: "Triage", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{
			ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay,
			RequireDiff: true, RequireCleanGit: true, MaxRetries: 5, RejectTo: "triage",
			Gates: []domain.GateCmd{{Name: "report-exists", Command: "test -f report.md", Timeout: 10 * time.Second}},
		},
		{
			ID: "ship", Label: "Ship", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay,
			AutoMerge: true, MaxRetries: 5, RejectTo: "triage",
		},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	// Record initial main HEAD to verify AutoMerge is skipped for research cards.
	baseHeadOut, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").CombinedOutput()
	if err != nil {
		t.Fatalf("git rev-parse HEAD: %v (%s)", err, baseHeadOut)
	}
	baseHead := strings.TrimSpace(string(baseHeadOut))

	card, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Research caching options",
		Column:      "build",
		Tags:        []string{"Research"},
		Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
	})
	if err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		buildRun int
		gotRead  string
	)
	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		workDir, _, err := wt.EnsureWorktree(runCtx, spec.Environment.Path, spec.CardID)
		if err != nil {
			return backend.RunResult{Err: err, EnvError: true}
		}
		if spec.ColumnID == "build" {
			txt := callWorkerTaskRead(t, runCtx, spec)
			mu.Lock()
			buildRun++
			runNum := buildRun
			gotRead = txt
			mu.Unlock()
			if runNum == 1 {
				// First attempt: do NOT create report.md so column command gate must still fail.
				return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "forgot report"}}
			}
			// Second attempt: write an UNCOMMITTED report.md (no Git commit, dirty tree).
			// Column command gate passes; RequireDiff and RequireCleanGit must be skipped.
			if err := os.WriteFile(filepath.Join(workDir, "report.md"), []byte("# Findings\n"), 0o644); err != nil {
				return backend.RunResult{Err: err}
			}
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "wrote report"}}
		}
		// Ship stage: AutoMerge must be skipped.
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "shipped research"}}
	})

	orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wt, TickInterval: 25 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()

	// Attempt 1 must fail the column verification command and reject to triage.
	waitFor(t, 5*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		return c.Column == "triage" && hasEventContaining(c.Events, "rejected", "Deterministic gate failed")
	}, "column command gate still runs and rejects missing report.md")

	// Move back to build; attempt 2 creates uncommitted report.md and should advance all the way to done.
	if _, err := st.MoveCards(ctx, domain.MoveCards{CardIDs: []string{card.ID}, ToColumn: "build", Author: domain.AuthorHuman}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		return c.Column == "done"
	}, "research card skips RequireDiff, RequireCleanGit, and AutoMerge and reaches done")

	// Verify main branch HEAD did not change (AutoMerge was skipped).
	afterHeadOut, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").CombinedOutput()
	if err != nil {
		t.Fatalf("git rev-parse HEAD after: %v", err)
	}
	if strings.TrimSpace(string(afterHeadOut)) != baseHead {
		t.Fatalf("expected AutoMerge skipped (HEAD %s), got %s", baseHead, strings.TrimSpace(string(afterHeadOut)))
	}

	// Verify task_read automatic_checks omitted diff and clean-git prompts while keeping the command check.
	mu.Lock()
	readSnapshot := gotRead
	mu.Unlock()
	if strings.Contains(readSnapshot, "code changes relative to the base branch") {
		t.Fatalf("expected RequireDiff prompt omitted for skip_git_gates tag, got:\n%s", readSnapshot)
	}
	if strings.Contains(readSnapshot, "git status is clean") {
		t.Fatalf("expected RequireCleanGit prompt omitted for skip_git_gates tag, got:\n%s", readSnapshot)
	}
	if !strings.Contains(readSnapshot, "report-exists") {
		t.Fatalf("expected column command gate prompt preserved, got:\n%s", readSnapshot)
	}

	cancel()
	<-done
}

func TestMaxParallelDispatchAndRunDetail(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxParallel: 2, Prompt: "Run tests thoroughly."},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	c1, _ := st.CreateCard(ctx, domain.CreateCard{Title: "parallel one", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})
	c2, _ := st.CreateCard(ctx, domain.CreateCard{Title: "parallel two", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})
	c3, _ := st.CreateCard(ctx, domain.CreateCard{Title: "parallel three", Column: "build", Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree}})

	release := make(chan struct{})
	var mu sync.Mutex
	inFlight := 0
	maxSeen := 0
	fb := newFakeBackend(func(ctx context.Context, spec backend.RunSpec, emit func(string, string)) backend.RunResult {
		mu.Lock()
		inFlight++
		if inFlight > maxSeen {
			maxSeen = inFlight
		}
		mu.Unlock()
		emit("thought", "Analyzing ")
		emit("thought", "requirements")
		emit("tool_call", "tool_call: go test ./...")
		emit("message", "All checks passed.")
		select {
		case <-release:
		case <-ctx.Done():
			return backend.RunResult{Err: ctx.Err()}
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "done"}}
	})

	orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	released := false
	releaseOnce := func() {
		if !released {
			released = true
			close(release)
		}
	}
	defer func() {
		releaseOnce()
		cancel()
		<-done
	}()

	// Exactly 2 runs should be active simultaneously (DOP = 2), leaving card 3 queued.
	waitFor(t, 3*time.Second, func() bool {
		return len(orch.LiveRuns()) == 2
	}, "2 concurrent live runs active under MaxParallel=2")

	// Verify RunDetail returns full prompt + coalesced live conversation transcript.
	live := orch.LiveRuns()
	detail, ok := orch.RunDetail(live[0].RunID, "")
	if !ok {
		t.Fatal("expected RunDetail to find active run")
	}
	if !strings.Contains(detail.Prompt, "task_read") {
		t.Fatalf("expected startup prompt in RunDetail, got:\n%s", detail.Prompt)
	}
	waitFor(t, 2*time.Second, func() bool {
		d, ok := orch.RunDetail(live[0].RunID, "")
		if !ok {
			return false
		}
		var sawThought, sawTool, sawAssistant bool
		for _, e := range d.Conversation {
			switch e.Kind {
			case "thought":
				if e.Text == "Analyzing requirements" {
					sawThought = true
				}
			case "tool":
				if strings.Contains(e.Text, "go test ./...") {
					sawTool = true
				}
			case "assistant":
				if e.Text == "All checks passed." {
					sawAssistant = true
				}
			}
		}
		return sawThought && sawTool && sawAssistant
	}, "RunDetail exposes coalesced thought, tool, and assistant conversation stream")

	releaseOnce()
	waitFor(t, 5*time.Second, func() bool {
		g1, _ := st.GetCard(ctx, c1.ID)
		g2, _ := st.GetCard(ctx, c2.ID)
		g3, _ := st.GetCard(ctx, c3.ID)
		return g1.Column == "done" && g2.Column == "done" && g3.Column == "done"
	}, "all 3 cards advance to done")

	mu.Lock()
	peak := maxSeen
	mu.Unlock()
	if peak != 2 {
		t.Fatalf("expected peak concurrency 2 under MaxParallel=2, got %d", peak)
	}
}

func TestBlockedSummaryAvoidsDoublePrefix(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
	})
	c1, _ := st.CreateCard(ctx, domain.CreateCard{Title: "already prefixed", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})
	c2, _ := st.CreateCard(ctx, domain.CreateCard{Title: "plain summary", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeWorktree}})

	fb := newFakeBackend(func(_ context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		if spec.CardID == c1.ID {
			return backend.RunResult{Verdict: backend.StageVerdict{
				Outcome: backend.VerdictBlocked,
				Summary: "Blocked: missing MCP access.",
			}}
		}
		return backend.RunResult{Verdict: backend.StageVerdict{
			Outcome: backend.VerdictBlocked,
			Summary: "missing credentials.",
		}}
	})
	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 20 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	waitFor(t, 3*time.Second, func() bool {
		a, _ := st.GetCard(ctx, c1.ID)
		b, _ := st.GetCard(ctx, c2.ID)
		return a.Escalated && b.Escalated
	}, "both cards escalated")

	a, _ := st.GetCard(ctx, c1.ID)
	if hasEventContaining(a.Events, "escalated", "Blocked: Blocked:") {
		t.Fatalf("expected single Blocked prefix, got events=%+v", a.Events)
	}
	if !hasEventContaining(a.Events, "escalated", "Blocked: missing MCP access.") {
		t.Fatalf("expected preserved Blocked summary, got events=%+v", a.Events)
	}
	b, _ := st.GetCard(ctx, c2.ID)
	if !hasEventContaining(b.Events, "escalated", "Blocked: missing credentials.") {
		t.Fatalf("expected added Blocked prefix, got events=%+v", b.Events)
	}
}

func TestAttachmentDedupeAcrossStagesAndHumanMoveFeedback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	reportPath := filepath.Join(ws, "audit.md")
	if err := os.WriteFile(reportPath, []byte("# Version 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "exec", Label: "Execute", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "qa", Label: "QA", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "approval", Label: "Approval", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
	})
	card, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "audit task",
		Column:      "ready",
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Human moves card with explicit feedback note; Execute must receive it in Prior Feedback.
	if _, err := st.MoveCards(ctx, domain.MoveCards{
		CardIDs:  []string{card.ID},
		ToColumn: "exec",
		Author:   domain.AuthorHuman,
		Reason:   "Use plain English headings in audit.md.",
	}); err != nil {
		t.Fatal(err)
	}

	var execTaskRead string
	var mu sync.Mutex
	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		if spec.ColumnID == "exec" {
			txt := callWorkerTaskRead(t, runCtx, spec)
			mu.Lock()
			execTaskRead = txt
			mu.Unlock()
		}
		// Both Execute and QA emit the same unchanged audit.md; QA must not duplicate it.
		return backend.RunResult{
			Verdict: backend.StageVerdict{
				Outcome:     backend.VerdictAdvance,
				Summary:     "Stage " + spec.ColumnID + " passed.",
				Attachments: []string{"audit.md", "audit.md"},
			},
		}
	})

	wtMgr, err := localbe.NewWorktreeManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wtMgr, TickInterval: 20 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	waitFor(t, 4*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		return c.Column == "approval"
	}, "card advances through Execute and QA to Approval")

	mu.Lock()
	gotRead := execTaskRead
	mu.Unlock()
	if !strings.Contains(gotRead, "Use plain English headings in audit.md.") {
		t.Fatalf("expected human move note in task_read prior_feedback, got:\n%s", gotRead)
	}

	finalCard, _ := st.GetCard(ctx, card.ID)
	var attached int
	for _, ev := range finalCard.Events {
		attached += len(ev.Media)
	}
	if attached != 1 {
		t.Fatalf("expected unchanged audit.md attached once across Execute+QA, got %d media entries: %+v", attached, finalCard.Events)
	}
}

func TestColumnTimeoutsAndDependencyBlocking(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{
			ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay,
			IdleTimeoutSec: 180, HardTimeoutSec: 900, MaxParallel: 2,
		},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	c1, err := st.CreateCard(ctx, domain.CreateCard{
		Title: "First", Column: "build", Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := st.CreateCard(ctx, domain.CreateCard{
		Title: "Second", Column: "build", DependsOn: []string{c1.ID},
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var runOrder []string
	var gotIdle, gotHard time.Duration
	fb := newFakeBackend(func(_ context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		mu.Lock()
		runOrder = append(runOrder, spec.CardID)
		gotIdle, gotHard = spec.IdleTimeout, spec.HardTimeout
		mu.Unlock()
		if spec.CardID == c1.ID {
			time.Sleep(60 * time.Millisecond)
		}
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "done"}}
	})

	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 20 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	waitFor(t, 4*time.Second, func() bool {
		a, _ := st.GetCard(ctx, c1.ID)
		b, _ := st.GetCard(ctx, c2.ID)
		return a.Column == "done" && b.Column == "done"
	}, "c1 finishes then unblocks c2")

	mu.Lock()
	defer mu.Unlock()
	if len(runOrder) != 2 || runOrder[0] != c1.ID || runOrder[1] != c2.ID {
		t.Fatalf("expected strict dependency order [%s %s], got %v", c1.ID, c2.ID, runOrder)
	}
	if gotIdle != 180*time.Second || gotHard != 900*time.Second {
		t.Fatalf("expected column timeouts 180s/900s, got %v/%v", gotIdle, gotHard)
	}
}

func TestOrchestratorSkipsPairedCards(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	b, _ := st.GetBoard(ctx)
	b.WorkspaceRoots = []string{ws}
	b.Columns = []domain.Column{
		{ID: "build", Label: "Build", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, MarksDone: true},
	}
	if _, err := st.SaveBoard(ctx, b); err != nil {
		t.Fatal(err)
	}

	pairedCard, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Creative UX spike",
		Column:      "build",
		Paired:      true,
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}
	autoCard, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Automated bug fix",
		Column:      "build",
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var ran []string
	fb := newFakeBackend(func(_ context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		mu.Lock()
		ran = append(ran, spec.CardID)
		mu.Unlock()
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "done"}}
	})

	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 20 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	waitFor(t, 4*time.Second, func() bool {
		c, _ := st.GetCard(ctx, autoCard.ID)
		return c.Column == "done"
	}, "autoCard advances to done")

	// Give the orchestrator several ticks to ensure pairedCard is never claimed.
	time.Sleep(100 * time.Millisecond)

	gotPaired, _ := st.GetCard(ctx, pairedCard.ID)
	if gotPaired.Column != "build" {
		t.Fatalf("expected paired card to stay in build, moved to %q", gotPaired.Column)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ran) != 1 || ran[0] != autoCard.ID {
		t.Fatalf("expected only autoCard [%s] to run, got %v", autoCard.ID, ran)
	}
}

func TestOrchestratorStartupSweepsOrphanBlobs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dir := t.TempDir()
	st, err := localstore.New(dir, filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}

	keptRef, err := st.PutBlob(ctx, "kept.txt", strings.NewReader("kept attachment"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateCard(ctx, domain.CreateCard{Title: "Card with media", Media: []domain.MediaRef{keptRef}}); err != nil {
		t.Fatal(err)
	}

	agedOrphan, err := st.PutBlob(ctx, "old-orphan.txt", strings.NewReader("old orphan"))
	if err != nil {
		t.Fatal(err)
	}
	oldTS := time.Now().UTC().Add(-2 * time.Hour)
	for _, p := range []string{
		filepath.Join(dir, "blobs", agedOrphan.BlobID),
		filepath.Join(dir, "blobs", agedOrphan.BlobID+".json"),
	} {
		if err := os.Chtimes(p, oldTS, oldTS); err != nil {
			t.Fatal(err)
		}
	}

	freshOrphan, err := st.PutBlob(ctx, "fresh-orphan.txt", strings.NewReader("fresh in-flight upload"))
	if err != nil {
		t.Fatal(err)
	}

	fb := newFakeBackend(func(_ context.Context, _ backend.RunSpec, _ func(string, string)) backend.RunResult {
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance}}
	})
	orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	waitFor(t, 4*time.Second, func() bool {
		_, err := st.StatBlob(ctx, agedOrphan.BlobID)
		return err != nil
	}, "startup GC reclaims aged orphan blob")

	if _, err := st.StatBlob(ctx, keptRef.BlobID); err != nil {
		t.Fatalf("expected referenced blob preserved on startup: %v", err)
	}
	if _, err := st.StatBlob(ctx, freshOrphan.BlobID); err != nil {
		t.Fatalf("expected fresh in-flight blob preserved by grace window on startup: %v", err)
	}
}

func TestEscalatedQARetryRoutesToExecuteBeforeRerunningQA(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	repo := initGitRepo(t)
	saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
		{ID: "backlog", Label: "Backlog", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "execute", Label: "Execute", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxRetries: 3},
		{ID: "qa", Label: "QA", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, MaxRetries: 1, RejectTo: "execute"},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	card, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "fix qa retry routing",
		Column:      "qa",
		Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var postEscalationRuns []string
	var escalatedPhase atomic.Bool
	var fixedByExecute atomic.Bool

	fb := newFakeBackend(func(_ context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		if escalatedPhase.Load() {
			mu.Lock()
			postEscalationRuns = append(postEscalationRuns, spec.ColumnID)
			mu.Unlock()
		}
		if spec.ColumnID == "execute" {
			if escalatedPhase.Load() {
				fixedByExecute.Store(true)
			}
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Applied fixes."}}
		}
		// QA rejects until execute runs after the retry-limit escalation.
		if fixedByExecute.Load() {
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "All checks pass."}}
		}
		return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictReject, Summary: "Lint error remains."}}
	})

	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 20 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	// QA rejects -> bounces to execute (bounce 1) -> execute advances -> QA rejects again -> hits max_retries=1 and escalates.
	waitFor(t, 4*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		b, _ := st.GetBoard(ctx)
		target := domain.EscalatedRetryTarget(b, c)
		return c.Column == "qa" && target != nil && target.ID == "execute"
	}, "card escalates in QA at retry limit")

	// Simulate clicking "Send back to Execute" (MoveCards to reject_to with ResetBounces: true).
	escalatedPhase.Store(true)
	if _, err := st.MoveCards(ctx, domain.MoveCards{
		CardIDs:       []string{card.ID},
		ToColumn:      "execute",
		Author:        domain.AuthorHuman,
		Reason:        "Sent back to Execute to apply fixes and reset retries.",
		Approved:      true,
		OverrideLease: true,
		ResetBounces:  true,
	}); err != nil {
		t.Fatal(err)
	}
	orch.Notify()

	waitFor(t, 4*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		return c.Column == "done" && !c.Escalated && c.Bounces == 0
	}, "card fixed in execute, verified in qa, and advanced to done")

	mu.Lock()
	defer mu.Unlock()
	if len(postEscalationRuns) != 2 || postEscalationRuns[0] != "execute" || postEscalationRuns[1] != "qa" {
		t.Fatalf("expected post-escalation run order [execute qa], got %v", postEscalationRuns)
	}
}

func TestLocalOnlyWorktreeAutoMergeOnMarksDone(t *testing.T) {
	t.Run("local_only_merges_on_done_when_auto_merge_false", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		st := newTestStore(t)
		repo := initGitRepo(t)
		wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
		if err != nil {
			t.Fatal(err)
		}

		saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
			{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "execute", Label: "Execute", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, AutoMerge: false, MaxRetries: 5, RejectTo: "ready"},
			{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, AutoMerge: false, MaxRetries: 5, RejectTo: "ready"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		})

		card1, err := st.CreateCard(ctx, domain.CreateCard{
			Title:       "sprint 1 local worktree",
			Column:      "execute",
			Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}

		var sawPrematureMerge atomic.Bool
		fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
			workDir, _, err := wt.EnsureWorktree(runCtx, spec.Environment.Path, spec.CardID)
			if err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			switch spec.ColumnID {
			case "execute":
				if spec.CardID == card1.ID {
					if err := os.WriteFile(filepath.Join(workDir, "sprint1.txt"), []byte("sprint 1\n"), 0o644); err != nil {
						return backend.RunResult{EnvError: true, Err: err}
					}
					runGitTest(t, workDir, "add", "sprint1.txt")
					runGitTest(t, workDir, "commit", "-m", "add sprint 1")
				} else {
					if _, err := os.Stat(filepath.Join(workDir, "sprint1.txt")); err != nil {
						return backend.RunResult{Verdict: backend.StageVerdict{
							Outcome: backend.VerdictReject,
							Summary: fmt.Sprintf("missing sprint1.txt in second worktree: %v", err),
						}}
					}
					if err := os.WriteFile(filepath.Join(workDir, "sprint2.txt"), []byte("sprint 2\n"), 0o644); err != nil {
						return backend.RunResult{EnvError: true, Err: err}
					}
					runGitTest(t, workDir, "add", "sprint2.txt")
					runGitTest(t, workDir, "commit", "-m", "add sprint 2")
				}
			case "deploy":
				// Advancing into a non-MarksDone column (execute -> deploy) must not auto-merge yet.
				if spec.CardID == card1.ID {
					if _, err := os.Stat(filepath.Join(repo, "sprint1.txt")); err == nil {
						sawPrematureMerge.Store(true)
					}
				}
			}
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Stage passed."}}
		})

		orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wt, TickInterval: 25 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- orch.Run(ctx) }()
		defer func() {
			cancel()
			<-done
		}()

		waitFor(t, 5*time.Second, func() bool {
			c, _ := st.GetCard(ctx, card1.ID)
			return c.Column == "done" && len(orch.LiveRuns()) == 0
		}, "card1 advances to done")

		if sawPrematureMerge.Load() {
			t.Fatal("expected execute -> deploy (non-MarksDone) not to merge before Deploy -> Done")
		}
		if _, err := os.Stat(filepath.Join(repo, "sprint1.txt")); err != nil {
			t.Fatalf("expected sprint1.txt merged into primary checkout default branch: %v", err)
		}
		if _, err := os.Stat(wt.WorktreePath(card1.ID)); !os.IsNotExist(err) {
			t.Fatalf("expected worktree %q removed after local-only auto-merge", wt.WorktreePath(card1.ID))
		}
		branchRef := exec.Command("git", "-C", repo, "show-ref", "--verify", "--quiet", "refs/heads/tabby/"+card1.ID)
		if branchRef.Run() == nil {
			t.Fatalf("expected branch tabby/%s deleted after merge", card1.ID)
		}
		c1, _ := st.GetCard(ctx, card1.ID)
		if c1.FactStrip == nil || len(c1.FactStrip.HeadSHA) < 7 || !strings.Contains(c1.FactStrip.DiffStat, "sprint1.txt") {
			t.Fatalf("expected merge HeadSHA and DiffStat recorded on card1, got %+v", c1.FactStrip)
		}

		// Subsequent worktree card must branch from updated main containing sprint1.txt.
		card2, err := st.CreateCard(ctx, domain.CreateCard{
			Title:       "sprint 2 builds on sprint 1",
			Column:      "execute",
			Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}
		orch.Notify()

		waitFor(t, 5*time.Second, func() bool {
			c, _ := st.GetCard(ctx, card2.ID)
			return c.Column == "done" && len(orch.LiveRuns()) == 0
		}, "card2 branches from merged main and advances to done")

		if _, err := os.Stat(filepath.Join(repo, "sprint2.txt")); err != nil {
			t.Fatalf("expected sprint2.txt merged into primary checkout default branch: %v", err)
		}
	})

	t.Run("dirty_primary_checkout_fails_closed_to_reject_to", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		st := newTestStore(t)
		repo := initGitRepo(t)
		wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
		if err != nil {
			t.Fatal(err)
		}

		saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
			{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, AutoMerge: false, MaxRetries: 5, RejectTo: "ready"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		})

		card, err := st.CreateCard(ctx, domain.CreateCard{
			Title:       "dirty primary checkout",
			Column:      "deploy",
			Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}

		fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
			workDir, _, err := wt.EnsureWorktree(runCtx, spec.Environment.Path, spec.CardID)
			if err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			if err := os.WriteFile(filepath.Join(workDir, "dirty_feat.txt"), []byte("committed\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			runGitTest(t, workDir, "add", "dirty_feat.txt")
			runGitTest(t, workDir, "commit", "-m", "commit feature")
			if err := os.WriteFile(filepath.Join(repo, "uncommitted.txt"), []byte("wip\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Verified in worktree."}}
		})

		orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wt, TickInterval: 25 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- orch.Run(ctx) }()
		defer func() {
			cancel()
			<-done
		}()

		waitFor(t, 5*time.Second, func() bool {
			c, _ := st.GetCard(ctx, card.ID)
			return c.Column == "ready" && hasEventContaining(c.Events, "rejected", "Auto-merge failed") && len(orch.LiveRuns()) == 0
		}, "dirty primary checkout rejects back to ready")

		c, _ := st.GetCard(ctx, card.ID)
		if !hasEventContaining(c.Events, "rejected", "uncommitted changes") {
			t.Fatalf("expected uncommitted changes error in rejection event, events=%+v", c.Events)
		}
		if _, err := os.Stat(filepath.Join(repo, "dirty_feat.txt")); !os.IsNotExist(err) {
			t.Fatal("expected dirty_feat.txt not merged into dirty primary checkout")
		}
		if _, err := os.Stat(filepath.Join(repo, "uncommitted.txt")); err != nil {
			t.Fatalf("expected uncommitted.txt preserved in primary checkout: %v", err)
		}
		if _, err := os.Stat(filepath.Join(wt.WorktreePath(card.ID), "dirty_feat.txt")); err != nil {
			t.Fatalf("expected worktree and committed changes preserved on reject: %v", err)
		}
	})

	t.Run("merge_conflict_fails_closed_to_reject_to", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		st := newTestStore(t)
		repo := initGitRepo(t)
		wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
		if err != nil {
			t.Fatal(err)
		}

		saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
			{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, AutoMerge: false, MaxRetries: 5, RejectTo: "ready"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		})

		card, err := st.CreateCard(ctx, domain.CreateCard{
			Title:       "conflicting local branch",
			Column:      "deploy",
			Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}

		fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
			workDir, _, err := wt.EnsureWorktree(runCtx, spec.Environment.Path, spec.CardID)
			if err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			if err := os.WriteFile(filepath.Join(workDir, "base.txt"), []byte("branch version\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			runGitTest(t, workDir, "add", "base.txt")
			runGitTest(t, workDir, "commit", "-m", "branch edit")

			if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("main version\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			runGitTest(t, repo, "add", "base.txt")
			runGitTest(t, repo, "commit", "-m", "conflicting main edit")

			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Verified in worktree."}}
		})

		orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wt, TickInterval: 25 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- orch.Run(ctx) }()
		defer func() {
			cancel()
			<-done
		}()

		waitFor(t, 5*time.Second, func() bool {
			c, _ := st.GetCard(ctx, card.ID)
			return c.Column == "ready" && hasEventContaining(c.Events, "rejected", "Auto-merge failed") && len(orch.LiveRuns()) == 0
		}, "merge conflict rejects back to ready")

		c, _ := st.GetCard(ctx, card.ID)
		if !hasEventContaining(c.Events, "rejected", "aborted cleanly") {
			t.Fatalf("expected merge abort error in rejection event, events=%+v", c.Events)
		}
		clean, statusOut, err := wt.CheckCleanGit(ctx, repo)
		if err != nil || !clean {
			t.Fatalf("expected primary repo clean after merge abort, got clean=%v out=%q err=%v", clean, statusOut, err)
		}
		gotBase, err := os.ReadFile(filepath.Join(repo, "base.txt"))
		if err != nil || strings.ReplaceAll(string(gotBase), "\r\n", "\n") != "main version\n" {
			t.Fatalf("expected primary base.txt unchanged, got %q err=%v", string(gotBase), err)
		}
		if _, err := os.Stat(wt.WorktreePath(card.ID)); err != nil {
			t.Fatalf("expected worktree preserved after conflict reject: %v", err)
		}
	})

	t.Run("has_remote_error_fails_closed_to_reject_to", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		st := newTestStore(t)
		repo := initGitRepo(t)
		baseWT, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
		if err != nil {
			t.Fatal(err)
		}
		wt := &failingHasRemoteWorkspace{
			WorkspaceOps: baseWT,
			hasRemoteErr: errors.New("git remote check failed"),
		}

		saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
			{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, AutoMerge: false, MaxRetries: 5, RejectTo: "ready"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		})

		card, err := st.CreateCard(ctx, domain.CreateCard{
			Title:       "has remote error",
			Column:      "deploy",
			Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}

		fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
			workDir, _, err := baseWT.EnsureWorktree(runCtx, spec.Environment.Path, spec.CardID)
			if err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			if err := os.WriteFile(filepath.Join(workDir, "work.txt"), []byte("work\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			runGitTest(t, workDir, "add", "work.txt")
			runGitTest(t, workDir, "commit", "-m", "add work")
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Done."}}
		})

		orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wt, TickInterval: 25 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- orch.Run(ctx) }()
		defer func() {
			cancel()
			<-done
		}()

		waitFor(t, 5*time.Second, func() bool {
			c, _ := st.GetCard(ctx, card.ID)
			return c.Column == "ready" && hasEventContaining(c.Events, "rejected", "git remote check failed") && len(orch.LiveRuns()) == 0
		}, "HasRemote failure rejects back to ready")

		if _, err := os.Stat(baseWT.WorktreePath(card.ID)); err != nil {
			t.Fatalf("expected worktree preserved when HasRemote fails: %v", err)
		}
	})

	t.Run("remote_configured_keeps_auto_merge_false_behavior", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		st := newTestStore(t)
		repo := initGitRepo(t)
		bare := t.TempDir()
		runGitTest(t, bare, "init", "--bare")
		runGitTest(t, repo, "remote", "add", "origin", bare)

		baseHeadOut, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").CombinedOutput()
		if err != nil {
			t.Fatalf("git rev-parse HEAD: %v (%s)", err, baseHeadOut)
		}
		baseHead := strings.TrimSpace(string(baseHeadOut))

		wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
		if err != nil {
			t.Fatal(err)
		}

		saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
			{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, AutoMerge: false, MaxRetries: 5, RejectTo: "ready"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		})

		card, err := st.CreateCard(ctx, domain.CreateCard{
			Title:       "remote repo auto_merge false",
			Column:      "deploy",
			Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}

		fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
			workDir, _, err := wt.EnsureWorktree(runCtx, spec.Environment.Path, spec.CardID)
			if err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			if err := os.WriteFile(filepath.Join(workDir, "remote_feat.txt"), []byte("remote\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			runGitTest(t, workDir, "add", "remote_feat.txt")
			runGitTest(t, workDir, "commit", "-m", "remote commit")
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Pushed to remote."}}
		})

		orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wt, TickInterval: 25 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- orch.Run(ctx) }()
		defer func() {
			cancel()
			<-done
		}()

		waitFor(t, 5*time.Second, func() bool {
			c, _ := st.GetCard(ctx, card.ID)
			return c.Column == "done" && len(orch.LiveRuns()) == 0
		}, "remote-backed card advances to done without auto-merge")

		afterHeadOut, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").CombinedOutput()
		if err != nil {
			t.Fatalf("git rev-parse HEAD after: %v (%s)", err, afterHeadOut)
		}
		if strings.TrimSpace(string(afterHeadOut)) != baseHead {
			t.Fatalf("expected primary HEAD unchanged (%s) when remote exists and AutoMerge=false, got %s", baseHead, strings.TrimSpace(string(afterHeadOut)))
		}
		if _, err := os.Stat(filepath.Join(repo, "remote_feat.txt")); !os.IsNotExist(err) {
			t.Fatal("expected remote_feat.txt not auto-merged when remote exists and AutoMerge=false")
		}
		if _, err := os.Stat(wt.WorktreePath(card.ID)); !os.IsNotExist(err) {
			t.Fatalf("expected worktree cleaned up after advancing to MarksDone")
		}
	})

	t.Run("remote_configured_with_auto_merge_true_still_merges", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		st := newTestStore(t)
		repo := initGitRepo(t)
		bare := t.TempDir()
		runGitTest(t, bare, "init", "--bare")
		runGitTest(t, repo, "remote", "add", "origin", bare)

		wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
		if err != nil {
			t.Fatal(err)
		}

		saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
			{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, AutoMerge: true, MaxRetries: 5, RejectTo: "ready"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		})

		card, err := st.CreateCard(ctx, domain.CreateCard{
			Title:       "remote repo auto_merge true",
			Column:      "deploy",
			Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}

		fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
			workDir, _, err := wt.EnsureWorktree(runCtx, spec.Environment.Path, spec.CardID)
			if err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			if err := os.WriteFile(filepath.Join(workDir, "explicit_merge.txt"), []byte("merged\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			runGitTest(t, workDir, "add", "explicit_merge.txt")
			runGitTest(t, workDir, "commit", "-m", "explicit merge commit")
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Shipped."}}
		})

		orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wt, TickInterval: 25 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- orch.Run(ctx) }()
		defer func() {
			cancel()
			<-done
		}()

		waitFor(t, 5*time.Second, func() bool {
			c, _ := st.GetCard(ctx, card.ID)
			return c.Column == "done" && len(orch.LiveRuns()) == 0
		}, "remote-backed card with AutoMerge=true merges and advances to done")

		if _, err := os.Stat(filepath.Join(repo, "explicit_merge.txt")); err != nil {
			t.Fatalf("expected explicit_merge.txt merged when AutoMerge=true: %v", err)
		}
	})

	t.Run("skip_git_gates_skips_local_only_auto_merge", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		st := newTestStore(t)
		repo := initGitRepo(t)
		baseHeadOut, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").CombinedOutput()
		if err != nil {
			t.Fatalf("git rev-parse HEAD: %v (%s)", err, baseHeadOut)
		}
		baseHead := strings.TrimSpace(string(baseHeadOut))

		if _, err := st.SaveTag(ctx, domain.TagDef{
			Name:         "research",
			Description:  "Research only; skip Git gates.",
			SkipGitGates: true,
		}); err != nil {
			t.Fatal(err)
		}

		wt, err := localbe.NewWorktreeManager(filepath.Join(t.TempDir(), "wt"))
		if err != nil {
			t.Fatal(err)
		}

		saveColumns(t, ctx, st, []string{filepath.Dir(repo)}, []domain.Column{
			{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
			{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, AutoMerge: false, MaxRetries: 5, RejectTo: "ready"},
			{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
		})

		card, err := st.CreateCard(ctx, domain.CreateCard{
			Title:       "local research card",
			Column:      "deploy",
			Tags:        []string{"research"},
			Environment: &domain.Environment{Path: repo, Mode: domain.EnvModeWorktree},
		})
		if err != nil {
			t.Fatal(err)
		}

		fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
			workDir, _, err := wt.EnsureWorktree(runCtx, spec.Environment.Path, spec.CardID)
			if err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			if err := os.WriteFile(filepath.Join(workDir, "notes.txt"), []byte("notes\n"), 0o644); err != nil {
				return backend.RunResult{EnvError: true, Err: err}
			}
			runGitTest(t, workDir, "add", "notes.txt")
			runGitTest(t, workDir, "commit", "-m", "add notes")
			return backend.RunResult{Verdict: backend.StageVerdict{Outcome: backend.VerdictAdvance, Summary: "Research complete."}}
		})

		orch, err := runtime.New(runtime.Config{Repo: st, Backend: fb, Workspace: wt, TickInterval: 25 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- orch.Run(ctx) }()
		defer func() {
			cancel()
			<-done
		}()

		waitFor(t, 5*time.Second, func() bool {
			c, _ := st.GetCard(ctx, card.ID)
			return c.Column == "done" && len(orch.LiveRuns()) == 0
		}, "skip_git_gates card advances to done without local-only auto-merge")

		afterHeadOut, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").CombinedOutput()
		if err != nil {
			t.Fatalf("git rev-parse HEAD after: %v (%s)", err, afterHeadOut)
		}
		if strings.TrimSpace(string(afterHeadOut)) != baseHead {
			t.Fatalf("expected primary HEAD unchanged (%s) for skip_git_gates tag, got %s", baseHead, strings.TrimSpace(string(afterHeadOut)))
		}
	})
}

type failingHasRemoteWorkspace struct {
	runtime.WorkspaceOps
	hasRemoteErr error
}

func (f *failingHasRemoteWorkspace) HasRemote(context.Context, string) (bool, error) {
	return false, f.hasRemoteErr
}

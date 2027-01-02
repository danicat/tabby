// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/backend"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
)

const (
	defaultTickInterval   = 10 * time.Second
	defaultIdleTimeout    = 20 * time.Minute
	defaultHardTimeout    = 60 * time.Minute
	defaultLeaseTTL       = 25 * time.Minute
	defaultBlobGCInterval = 1 * time.Hour
	shutdownTimeout       = 10 * time.Second
	maxRunEvents          = 300
	maxRunHistory         = 100
	maxConversationSize   = 512 << 10 // 512 KiB per run conversation cap
)

// WorkspaceOps defines local git worktree and merge operations used by deterministic
// column quality gates. Implemented by *local.WorktreeManager.
type WorkspaceOps interface {
	WorktreePath(cardID string) string
	ValidateGitRepo(ctx context.Context, repoDir string) (string, error)
	IsGitRepo(ctx context.Context, dir string) bool
	HasCommits(ctx context.Context, dir string) bool
	HasRemote(ctx context.Context, repoDir string) (bool, error)
	CheckDiff(ctx context.Context, workDir string) (hasDiff bool, diffStat, headSHA string, err error)
	CheckCleanGit(ctx context.Context, workDir string) (clean bool, statusOut string, err error)
	AutoMerge(ctx context.Context, repoDir, cardID string) (headSHA, diffStat string, err error)
	CleanupWorktree(ctx context.Context, repoDir, cardID string) error
	SweepOrphans(ctx context.Context, isActive func(cardID string) bool) error
}

// Config configures an embedded Tabby Orchestrator.
type Config struct {
	Repo              store.Repository
	Backend           backend.Backend
	Workspace         WorkspaceOps
	LeaderLockPath    string
	TickInterval      time.Duration
	IdleTimeout       time.Duration
	HardTimeout       time.Duration
	LeaseTTL          time.Duration
	BlobGCInterval    time.Duration
	BlobGCGraceWindow time.Duration
	OnChange          func()
}

type activeRun struct {
	leaseRunID, backendRunID string
	cardID, columnID         string
	prompt                   string
	cancel                   context.CancelFunc
	done                     chan struct{}

	mu                sync.Mutex
	canceled          bool
	info              domain.LiveRun
	log               []backend.RunEvent
	conversation      []domain.ConversationEntry
	conversationBytes int
}

// Orchestrator runs inside the MCP server process as a single embedded goroutine,
// draining automatic columns downstream-first with fail-closed deterministic gates.
type Orchestrator struct {
	cfg           Config
	notifyCh      chan struct{}
	leader        atomic.Bool
	shuttingDown  atomic.Bool
	lockContended atomic.Int64
	wg            sync.WaitGroup

	mu           sync.RWMutex
	active       map[string]*activeRun
	history      map[string]*activeRun
	historyOrder []string
	envStrikes   map[string]int
	workerHub    *workerMCPHub
}

// New creates a new embedded Orchestrator.
func New(cfg Config) (*Orchestrator, error) {
	if cfg.Repo == nil {
		return nil, errors.New("orchestrator requires a repository")
	}
	if cfg.Backend == nil {
		return nil, errors.New("orchestrator requires a backend")
	}
	if cfg.TickInterval <= 0 {
		cfg.TickInterval = defaultTickInterval
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = defaultIdleTimeout
	}
	if cfg.HardTimeout <= 0 {
		cfg.HardTimeout = defaultHardTimeout
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = defaultLeaseTTL
	}
	if cfg.BlobGCInterval <= 0 {
		cfg.BlobGCInterval = defaultBlobGCInterval
	}
	if cfg.BlobGCGraceWindow <= 0 {
		cfg.BlobGCGraceWindow = store.DefaultBlobGCGraceWindow
	}
	return &Orchestrator{
		cfg: cfg, notifyCh: make(chan struct{}, 1),
		active: make(map[string]*activeRun), history: make(map[string]*activeRun),
		envStrikes: make(map[string]int),
	}, nil
}

// Notify wakes the orchestrator immediately after an MCP mutation.
func (o *Orchestrator) Notify() {
	select {
	case o.notifyCh <- struct{}{}:
	default:
	}
}

// IsLeader reports whether this process currently holds the orchestrator leader lock.
func (o *Orchestrator) IsLeader() bool { return o.leader.Load() }

// Run acquires the optional leader lock, runs the event-driven + safety-tick loop,
// and performs full graceful shutdown when ctx is canceled.
func (o *Orchestrator) Run(ctx context.Context) error {
	if path := strings.TrimSpace(o.cfg.LeaderLockPath); path != "" {
		ticker := time.NewTicker(o.cfg.TickInterval)
		var lock *leaderLock
		for {
			l, ok, err := acquireLeaderLock(path)
			if err != nil {
				ticker.Stop()
				return err
			}
			if ok {
				lock = l
				break
			}
			o.lockContended.Add(1)
			select {
			case <-ctx.Done():
				ticker.Stop()
				return nil
			case <-o.notifyCh:
			case <-ticker.C:
			}
		}
		ticker.Stop()
		defer func() {
			o.leader.Store(false)
			_ = lock.release()
		}()
	}
	o.leader.Store(true)
	defer o.leader.Store(false)

	if hub, err := startWorkerMCPHub(o); err == nil {
		o.mu.Lock()
		o.workerHub = hub
		o.mu.Unlock()
		defer func() {
			o.mu.Lock()
			o.workerHub = nil
			o.mu.Unlock()
			hub.close()
		}()
	}

	o.reconcileStartup(ctx)
	lastBlobSweep := time.Now()
	o.tick(ctx)

	ticker := time.NewTicker(o.cfg.TickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			o.shutdown()
			return nil
		case <-o.notifyCh:
			o.tick(ctx)
		case <-ticker.C:
			o.tick(ctx)
			if time.Since(lastBlobSweep) >= o.cfg.BlobGCInterval && !o.hasActiveRuns() {
				_, _ = o.cfg.Repo.SweepOrphanBlobs(ctx, o.cfg.BlobGCGraceWindow)
				lastBlobSweep = time.Now()
			}
		}
	}
}

func (o *Orchestrator) hasActiveRuns() bool {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return len(o.active) > 0
}

func (o *Orchestrator) shutdown() {
	o.shuttingDown.Store(true)
	sCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	o.mu.RLock()
	runs := make([]*activeRun, 0, len(o.active))
	for _, r := range o.active {
		runs = append(runs, r)
	}
	hub := o.workerHub
	o.mu.RUnlock()

	for _, r := range runs {
		r.cancel()
	}
	for _, r := range runs {
		if r.backendRunID != "" {
			_ = o.cfg.Backend.Cancel(sCtx, r.backendRunID)
		}
	}
	o.wg.Wait()
	if hub != nil {
		hub.close()
	}
	for _, r := range runs {
		_, _ = o.cfg.Repo.ReleaseClaim(sCtx, r.cardID, r.leaseRunID)
	}
}

// LiveRuns returns currently active runs ordered by start time.
func (o *Orchestrator) LiveRuns() []domain.LiveRun {
	o.mu.RLock()
	defer o.mu.RUnlock()
	out := make([]domain.LiveRun, 0, len(o.active))
	for _, r := range o.active {
		r.mu.Lock()
		out = append(out, r.info)
		r.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

func (o *Orchestrator) findRunLocked(runID string, includeHistory bool) *activeRun {
	for _, m := range []map[string]*activeRun{o.active, o.history} {
		if r := m[runID]; r != nil {
			return r
		}
		for _, r := range m {
			if r.backendRunID == runID {
				return r
			}
		}
		if !includeHistory {
			break
		}
	}
	return nil
}

func (o *Orchestrator) findLatestCardRunLocked(cardID string) *activeRun {
	var best *activeRun
	for _, r := range o.active {
		if r.cardID == cardID {
			if best == nil || r.info.StartedAt.After(best.info.StartedAt) {
				best = r
			}
		}
	}
	if best != nil {
		return best
	}
	for _, id := range slices.Backward(o.historyOrder) {
		if r := o.history[id]; r != nil && r.cardID == cardID {
			return r
		}
	}
	return nil
}

// RunLog returns the formatted event log for a lease or backend runID.
func (o *Orchestrator) RunLog(runID string) string {
	detail, ok := o.RunDetail(runID, "")
	if !ok {
		return ""
	}
	return detail.Log
}

func (ar *activeRun) snapshotDetail() domain.RunDetail {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	var sb strings.Builder
	for _, ev := range ar.log {
		fmt.Fprintf(&sb, "%s [%s] %s\n", ev.Timestamp.UTC().Format(time.RFC3339), ev.Kind, ev.Message)
	}
	conv := make([]domain.ConversationEntry, len(ar.conversation))
	copy(conv, ar.conversation)
	return domain.RunDetail{
		RunID:        ar.leaseRunID,
		CardID:       ar.cardID,
		ColumnID:     ar.columnID,
		Prompt:       ar.prompt,
		Log:          sb.String(),
		Conversation: conv,
	}
}

// RunDetail returns the full prompt, operational log, and live conversation stream
// for a lease/backend runID, or the most recent active/historical/persisted run for cardID.
func (o *Orchestrator) RunDetail(runID, cardID string) (domain.RunDetail, bool) {
	id := strings.TrimSpace(runID)
	cid := strings.TrimSpace(cardID)
	o.mu.RLock()
	var r *activeRun
	if id != "" {
		r = o.findRunLocked(id, true)
	}
	if r == nil && cid != "" {
		r = o.findLatestCardRunLocked(cid)
	}
	o.mu.RUnlock()
	if r != nil {
		return r.snapshotDetail(), true
	}
	if cid != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if persisted, err := o.cfg.Repo.GetRunDetail(ctx, cid); err == nil {
			if id == "" || persisted.RunID == id {
				return persisted, true
			}
		}
	}
	return domain.RunDetail{}, false
}

// CancelRun cancels any active run on cardID and releases its lease.
func (o *Orchestrator) CancelRun(ctx context.Context, cardID string) error {
	var target *activeRun
	o.mu.RLock()
	for _, r := range o.active {
		if r.cardID == cardID {
			target = r
			break
		}
	}
	o.mu.RUnlock()
	if target != nil {
		return o.cancelActiveRun(ctx, target)
	}
	card, err := o.cfg.Repo.GetCard(ctx, cardID)
	if err != nil {
		return err
	}
	if card.ActiveRun != nil {
		_, err = o.cfg.Repo.ReleaseClaim(ctx, cardID, card.ActiveRun.RunID)
		o.emitChange()
		return err
	}
	return nil
}

func (o *Orchestrator) cancelActiveRun(ctx context.Context, r *activeRun) error {
	r.mu.Lock()
	r.canceled = true
	r.mu.Unlock()
	r.cancel()
	if r.backendRunID != "" {
		_ = o.cfg.Backend.Cancel(ctx, r.backendRunID)
	}
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (o *Orchestrator) reconcileStartup(ctx context.Context) {
	board, err := o.cfg.Repo.GetBoard(ctx)
	if err != nil {
		return
	}
	cards, err := o.cfg.Repo.ListCards(ctx, domain.CardFilter{})
	if err != nil {
		return
	}
	now := time.Now().UTC()
	doneCols := board.MarksDoneSet()
	activeWorktrees := make(map[string]bool)
	for _, c := range cards {
		if lease := c.ActiveRun; lease != nil {
			shouldRelease := !lease.IsActive(now) || strings.TrimSpace(lease.BackendRunID) == ""
			if !shouldRelease {
				if alive, err := o.cfg.Backend.Probe(ctx, lease.BackendRunID); err == nil && !alive {
					shouldRelease = true
				}
			}
			if shouldRelease {
				_, _ = o.cfg.Repo.ReleaseClaim(ctx, c.ID, lease.RunID)
			}
		}
		if !doneCols[c.Column] {
			activeWorktrees[c.ID] = true
		}
	}
	if o.cfg.Workspace != nil {
		_ = o.cfg.Workspace.SweepOrphans(ctx, func(cardID string) bool {
			return activeWorktrees[cardID]
		})
	}
	_, _ = o.cfg.Repo.SweepOrphanBlobs(ctx, o.cfg.BlobGCGraceWindow)
}

func (o *Orchestrator) tick(ctx context.Context) {
	if ctx.Err() != nil || o.shuttingDown.Load() {
		return
	}
	board, err := o.cfg.Repo.GetBoard(ctx)
	if err != nil {
		return
	}
	for _, col := range board.Columns {
		if col.State == domain.ColumnStateStopped {
			o.stopColumnRuns(ctx, col.ID)
		}
	}
	cards, err := o.cfg.Repo.ListCards(ctx, domain.CardFilter{})
	if err != nil {
		return
	}
	byID := make(map[string]domain.CardSummary, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
	}
	now := time.Now().UTC()
	// Downstream-first scheduling strictly from len(Columns)-1 down to 0.
	for _, col := range slices.Backward(board.Columns) {

		if col.Mode != domain.ColumnModeAutomatic || col.State != domain.ColumnStatePlay {
			continue
		}
		limit := col.EffectiveMaxParallel()
		tried := make(map[string]bool)
		for o.activeCount(col.ID) < limit {
			card, ok := o.pickTopCard(board, col, byID, now, tried)
			if !ok {
				break
			}
			tried[card.ID] = true
			o.dispatchCard(ctx, board, col, card)
		}
	}
}

func (o *Orchestrator) activeCount(colID string) int {
	o.mu.RLock()
	defer o.mu.RUnlock()
	n := 0
	for _, r := range o.active {
		if r.columnID == colID {
			n++
		}
	}
	return n
}

func (o *Orchestrator) stopColumnRuns(ctx context.Context, colID string) {
	var toStop []*activeRun
	o.mu.RLock()
	for _, r := range o.active {
		if r.columnID == colID {
			toStop = append(toStop, r)
		}
	}
	o.mu.RUnlock()
	for _, r := range toStop {
		_ = o.cancelActiveRun(ctx, r)
	}
}

func (o *Orchestrator) isBusy(colID, cardID string) bool {
	o.mu.RLock()
	defer o.mu.RUnlock()
	for _, r := range o.active {
		if (colID != "" && r.columnID == colID) || (cardID != "" && r.cardID == cardID) {
			return true
		}
	}
	return false
}

func (o *Orchestrator) pickTopCard(board domain.Board, col domain.Column, byID map[string]domain.CardSummary, now time.Time, tried map[string]bool) (domain.CardSummary, bool) {
	seen := make(map[string]bool)
	candidates := make([]domain.CardSummary, 0, len(byID))
	for _, id := range board.ColumnOrder[col.ID] {
		if c, ok := byID[id]; ok && c.Column == col.ID {
			seen[id] = true
			candidates = append(candidates, c)
		}
	}
	var rest []domain.CardSummary
	for _, c := range byID {
		if c.Column == col.ID && !seen[c.ID] {
			rest = append(rest, c)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].ID < rest[j].ID })
	candidates = append(candidates, rest...)

	for _, c := range candidates {
		if tried[c.ID] || c.Paired || c.EnvPath() == "" || len(c.BlockedBy) > 0 {
			continue
		}
		if !c.ActiveRun.IsActive(now) && !o.isBusy("", c.ID) && c.StageStatus == "" {
			return c, true
		}
	}
	return domain.CardSummary{}, false
}

func (o *Orchestrator) dispatchCard(ctx context.Context, board domain.Board, col domain.Column, card domain.CardSummary) {
	ws := card.EnvPath()
	if ws == "" {
		return
	}
	env := domain.Environment{Path: ws, Mode: card.EnvMode()}
	if !domain.IsWorkspaceAllowed(env.Path, board.WorkspaceRoots) {
		o.escalateUnclaimed(ctx, col, card.ID, formatWorkspaceDisallowedReason(env.Path, board.WorkspaceRoots))
		return
	}

	idleTimeout := col.EffectiveIdleTimeout(o.cfg.IdleTimeout)
	hardTimeout := col.EffectiveHardTimeout(o.cfg.HardTimeout)
	if hardTimeout < idleTimeout {
		hardTimeout = idleTimeout
	}
	leaseTTL := max(o.cfg.LeaseTTL, hardTimeout+5*time.Minute)

	now := time.Now().UTC()
	leaseRunID := newLeaseID()
	lease := domain.RunLease{
		RunID: leaseRunID, ColumnID: col.ID, Backend: o.cfg.Backend.Name(),
		ClaimedAt: now, ExpiresAt: now.Add(leaseTTL),
	}
	claimed, err := o.cfg.Repo.ClaimCard(ctx, card.ID, lease)
	if err != nil {
		return
	}
	o.emitChange()

	var workflowBody string
	if wfName := strings.TrimSpace(col.Workflow); wfName != "" {
		workflows, wfErr := o.cfg.Repo.ListWorkflows(ctx)
		if wfErr != nil {
			o.handleEnvError(ctx, col, card.ID, leaseRunID, fmt.Sprintf("Failed to load workflow %q: %v", wfName, wfErr))
			return
		}
		for _, w := range workflows {
			if strings.EqualFold(strings.TrimSpace(w.Name), wfName) {
				workflowBody = w.Body
				break
			}
		}
	}

	var tagDefs []domain.TagDef
	if len(claimed.Tags) > 0 {
		var tagErr error
		tagDefs, tagErr = o.cfg.Repo.ListTags(ctx)
		if tagErr != nil {
			o.handleEnvError(ctx, col, card.ID, leaseRunID, fmt.Sprintf("Failed to load tag definitions: %v", tagErr))
			return
		}
	}

	worktreeBranch := ""
	if env.Mode == domain.EnvModeWorktree {
		worktreeBranch = "tabby/" + card.ID
	}

	o.mu.RLock()
	hub := o.workerHub
	o.mu.RUnlock()

	var (
		wSession  *workerSession
		workerCfg *backend.WorkerMCPConfig
		prompt    string
	)
	if hub != nil {
		workDir := o.resolveWorkDir(env, card.ID)
		wSession, workerCfg = hub.register(card.ID, col, workDir, worktreeBranch, workflowBody, tagDefs)
		prompt = buildWorkerStartupPrompt(claimed, worktreeBranch)
	} else {
		prompt = buildStagePrompt(col, claimed, workflowBody, worktreeBranch, tagDefs)
	}

	// Detach runCtx from root ctx cancellation so shutdown() always snapshots
	// active runs and invokes Backend.Cancel before their contexts are canceled.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	handle, err := o.cfg.Backend.Start(runCtx, backend.RunSpec{
		CardID: card.ID, ColumnID: col.ID, Environment: env,
		BranchName: worktreeBranch, Model: board.EffectiveModel(col.ID),
		Prompt: prompt, Gates: col.Gates,
		IdleTimeout: idleTimeout, HardTimeout: hardTimeout,
		WorkerMCP: workerCfg,
	})
	if err != nil {
		cancel()
		hub.unregister(wSession)
		o.handleEnvError(ctx, col, card.ID, leaseRunID, fmt.Sprintf("Failed to start %s run: %v", o.cfg.Backend.Name(), err))
		return
	}

	ar := &activeRun{
		leaseRunID: leaseRunID, backendRunID: handle.ID(),
		cardID: card.ID, columnID: col.ID, prompt: prompt,
		cancel: cancel, done: make(chan struct{}),
		info: domain.LiveRun{
			RunID: leaseRunID, CardID: card.ID, ColumnID: col.ID,
			StartedAt: now, LastActivityAt: now,
		},
	}
	o.mu.Lock()
	o.active[leaseRunID] = ar
	o.mu.Unlock()

	_ = o.cfg.Repo.SetLeaseBackendRunID(ctx, card.ID, leaseRunID, handle.ID())

	o.wg.Add(1)
	go o.monitorRun(ctx, runCtx, ar, handle, env, hub, wSession)
}

func (ar *activeRun) recordEventLocked(ev backend.RunEvent) {
	ar.info.LastActivityAt = ev.Timestamp

	switch ev.Kind {
	case "thought":
		ar.info.LastMessage = "thinking"
		ar.appendConversationLocked("thought", ev.Message, ev.Timestamp, true)
		return
	case "message":
		ar.info.LastMessage = "writing response"
		ar.appendConversationLocked("assistant", ev.Message, ev.Timestamp, true)
		return
	case "tool_call", "tool_update":
		firstLine := ev.Message
		if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
			firstLine = firstLine[:idx]
		}
		if firstLine != "" {
			ar.info.LastMessage = firstLine
		}
		ar.appendConversationLocked("tool", ev.Message, ev.Timestamp, false)
	case "started", "finished", "gate", "log":
		if ev.Message != "" {
			ar.info.LastMessage = ev.Message
			ar.appendConversationLocked("system", ev.Message, ev.Timestamp, false)
		}
	default:
		if ev.Message != "" {
			ar.info.LastMessage = ev.Message
		}
	}

	logEv := ev
	if idx := strings.IndexByte(logEv.Message, '\n'); idx >= 0 && (ev.Kind == "tool_call" || ev.Kind == "tool_update") {
		logEv.Message = logEv.Message[:idx]
	}
	if len(ar.log) >= maxRunEvents {
		ar.log = append(ar.log[1:], logEv)
	} else {
		ar.log = append(ar.log, logEv)
	}
}

func truncateTailUTF8Slice(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 0 {
		return ""
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

func truncateTailUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return strings.Clone(truncateTailUTF8Slice(s, maxBytes))
}

func (ar *activeRun) appendConversationLocked(kind, text string, ts time.Time, coalesce bool) {
	if text == "" {
		return
	}
	if len(text) > maxConversationSize {
		text = truncateTailUTF8(text, maxConversationSize)
		if text == "" {
			return
		}
	}
	if coalesce && len(ar.conversation) > 0 && ar.conversation[len(ar.conversation)-1].Kind == kind {
		last := &ar.conversation[len(ar.conversation)-1]
		oldLen := len(last.Text)
		if oldLen+len(text) > maxConversationSize {
			keep := maxConversationSize - len(text)
			if keep <= 0 {
				last.Text = text
			} else {
				last.Text = truncateTailUTF8Slice(last.Text, keep) + text
			}
		} else {
			last.Text += text
		}
		last.Timestamp = ts
		ar.conversationBytes += len(last.Text) - oldLen
	} else {
		ar.conversation = append(ar.conversation, domain.ConversationEntry{
			Kind:      kind,
			Text:      text,
			Timestamp: ts,
		})
		ar.conversationBytes += len(text)
	}
	for ar.conversationBytes > maxConversationSize && len(ar.conversation) > 1 {
		ar.conversationBytes -= len(ar.conversation[0].Text)
		ar.conversation[0] = domain.ConversationEntry{}
		ar.conversation = ar.conversation[1:]
	}
	if ar.conversationBytes > maxConversationSize && len(ar.conversation) == 1 {
		ar.conversation[0].Text = truncateTailUTF8(ar.conversation[0].Text, maxConversationSize)
		ar.conversationBytes = len(ar.conversation[0].Text)
	}
}

func (o *Orchestrator) recordHistoryLocked(ar *activeRun) {
	o.history[ar.leaseRunID] = ar
	o.historyOrder = append(o.historyOrder, ar.leaseRunID)
	for len(o.historyOrder) > maxRunHistory {
		oldest := o.historyOrder[0]
		o.historyOrder = o.historyOrder[1:]
		if _, stillActive := o.active[oldest]; !stillActive {
			delete(o.history, oldest)
		}
	}
}

func (o *Orchestrator) monitorRun(rootCtx, runCtx context.Context, ar *activeRun, handle backend.RunHandle, env domain.Environment, hub *workerMCPHub, wSession *workerSession) {
	defer o.wg.Done()
	defer close(ar.done)
	defer ar.cancel()
	defer hub.unregister(wSession)
	defer func() {
		o.mu.Lock()
		delete(o.active, ar.leaseRunID)
		o.recordHistoryLocked(ar)
		o.mu.Unlock()
		persistCtx, persistCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = o.cfg.Repo.SaveRunDetail(persistCtx, ar.snapshotDetail())
		persistCancel()
		o.Notify()
	}()

	evDone := make(chan struct{})
	go func() {
		defer close(evDone)
		if ch := handle.Events(); ch != nil {
			for ev := range ch {
				ar.mu.Lock()
				ar.recordEventLocked(ev)
				ar.mu.Unlock()
			}
		}
	}()

	res := handle.Wait()
	<-evDone

	ar.mu.Lock()
	wasCanceled := ar.canceled
	ar.mu.Unlock()

	if o.shuttingDown.Load() || rootCtx.Err() != nil {
		sCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		_, _ = o.cfg.Repo.ReleaseClaim(sCtx, ar.cardID, ar.leaseRunID)
		cancel()
		return
	}
	if wasCanceled {
		if _, _, ok := o.verifyOwnership(rootCtx, ar.cardID, ar.columnID, ar.leaseRunID); ok {
			_, _ = o.cfg.Repo.ReleaseClaim(rootCtx, ar.cardID, ar.leaseRunID)
			_, _ = o.cfg.Repo.AppendEvent(rootCtx, ar.cardID, domain.Event{
				Author: domain.AuthorAgent, Kind: "run_canceled",
				FromCol: ar.columnID, Body: "Run canceled before completion.",
			})
			o.emitChange()
		}
		return
	}

	// Mid-run human drag/lease guard: discard verdict cleanly if lease or column changed.
	freshCard, freshBoard, ok := o.verifyOwnership(rootCtx, ar.cardID, ar.columnID, ar.leaseRunID)
	if !ok {
		return
	}
	liveCol := freshBoard.FindColumn(ar.columnID)
	if liveCol == nil {
		return
	}
	if res.EnvError {
		msg := "Infrastructure error during automated run."
		if res.Err != nil {
			msg = res.Err.Error()
		}
		o.handleEnvError(rootCtx, *liveCol, ar.cardID, ar.leaseRunID, msg)
		return
	}
	o.mu.Lock()
	delete(o.envStrikes, ar.columnID)
	o.mu.Unlock()

	var (
		outcome         backend.VerdictOutcome
		summary         string
		attachmentPaths []string
	)
	if res.Err != nil {
		outcome, summary = backend.VerdictReject, fmt.Sprintf("Automated stage failed: %v", res.Err)
	} else if wSession != nil {
		if v, ok := wSession.Verdict(); ok {
			outcome, summary, attachmentPaths = v.Outcome, v.Summary, v.Attachments
		} else if v, err := backend.ValidateVerdict(res.Verdict); err == nil {
			outcome, summary, attachmentPaths = v.Outcome, v.Summary, v.Attachments
		} else {
			outcome, summary = backend.VerdictReject, "Worker finished without submitting a verdict via task_finish."
		}
	} else if v, err := backend.ValidateVerdict(res.Verdict); err != nil {
		outcome, summary = backend.VerdictReject, fmt.Sprintf("Worker returned an invalid stage verdict: %v", err)
	} else {
		outcome, summary, attachmentPaths = v.Outcome, v.Summary, v.Attachments
	}

	var ingestedMedia []domain.MediaRef
	if wSession != nil {
		ingestedMedia = append(ingestedMedia, wSession.Attachments()...)
	}
	if len(attachmentPaths) > 0 && o.workspaceReady(env.Path) {
		workDir := o.resolveWorkDir(env, freshCard.ID)
		var attachWarnings []string
		fromPaths, attachWarnings := o.ingestRunAttachments(runCtx, workDir, attachmentPaths, freshCard)
		seenIngested := make(map[string]bool, len(ingestedMedia))
		for _, m := range ingestedMedia {
			seenIngested[m.BlobID] = true
		}
		for _, m := range fromPaths {
			if !seenIngested[m.BlobID] {
				seenIngested[m.BlobID] = true
				ingestedMedia = append(ingestedMedia, m)
			}
		}
		if len(attachWarnings) > 0 {
			summary = strings.TrimSpace(summary) + "\n\nAttachment notes:\n- " + strings.Join(attachWarnings, "\n- ")
		}
	}

	facts := &domain.FactStrip{
		HeadSHA: res.HeadSHA, DiffStat: res.DiffStat, GateResults: res.GateResults, RecordedAt: time.Now().UTC(),
	}
	if outcome == backend.VerdictAdvance {
		outcome, summary = o.runQualityGates(runCtx, *liveCol, freshCard, env, summary, facts)
	}

	ar.mu.Lock()
	wasCanceled = ar.canceled
	ar.mu.Unlock()
	if o.shuttingDown.Load() || rootCtx.Err() != nil {
		sCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		_, _ = o.cfg.Repo.ReleaseClaim(sCtx, ar.cardID, ar.leaseRunID)
		cancel()
		return
	}
	if wasCanceled || runCtx.Err() != nil {
		if _, _, ok := o.verifyOwnership(rootCtx, ar.cardID, ar.columnID, ar.leaseRunID); ok {
			_, _ = o.cfg.Repo.ReleaseClaim(rootCtx, ar.cardID, ar.leaseRunID)
			_, _ = o.cfg.Repo.AppendEvent(rootCtx, ar.cardID, domain.Event{
				Author: domain.AuthorAgent, Kind: "run_canceled",
				FromCol: ar.columnID, Body: "Run canceled during quality checks.",
			})
			o.emitChange()
		}
		return
	}

	// Re-verify lease after external gates before mutating board state or merging.
	freshCard, freshBoard, ok = o.verifyOwnership(rootCtx, ar.cardID, ar.columnID, ar.leaseRunID)
	if !ok {
		return
	}
	if liveCol = freshBoard.FindColumn(ar.columnID); liveCol == nil {
		return
	}

	switch outcome {
	case backend.VerdictAdvance:
		o.applyAdvance(rootCtx, runCtx, freshBoard, *liveCol, freshCard, ar.leaseRunID, env, summary, facts, ingestedMedia)
	case backend.VerdictBlocked:
		o.escalate(rootCtx, *liveCol, freshCard, ar.leaseRunID, formatBlockedSummary(summary), facts, ingestedMedia)
	default:
		o.applyReject(rootCtx, freshBoard, *liveCol, freshCard, ar.leaseRunID, summary, facts, ingestedMedia)
	}
}

func formatBlockedSummary(summary string) string {
	trimmed := strings.TrimSpace(summary)
	if trimmed == "" {
		return "Blocked."
	}
	if len(trimmed) >= len("blocked:") && strings.EqualFold(trimmed[:len("blocked:")], "blocked:") {
		return trimmed
	}
	return "Blocked: " + trimmed
}

func withWorkerSummary(gateErr, workerSummary string) string {
	ws := strings.TrimSpace(workerSummary)
	if ws == "" {
		return gateErr
	}
	return gateErr + "\n\nWorker summary:\n" + ws
}

func existingCardMedia(card domain.Card) []domain.MediaRef {
	seen := make(map[string]bool)
	var out []domain.MediaRef
	add := func(list []domain.MediaRef) {
		for _, r := range list {
			if r.BlobID != "" && !seen[r.BlobID] {
				seen[r.BlobID] = true
				out = append(out, r)
			}
		}
	}
	add(card.Media)
	for _, ev := range card.Events {
		add(ev.Media)
	}
	return out
}

func (o *Orchestrator) blobMatchesSHA256(ctx context.Context, blobID string, want [32]byte) bool {
	rc, _, err := o.cfg.Repo.OpenBlob(ctx, blobID)
	if err != nil {
		return false
	}
	defer func() { _ = rc.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		return false
	}
	var got [32]byte
	copy(got[:], h.Sum(nil))
	return got == want
}

func (o *Orchestrator) ingestRunAttachments(ctx context.Context, workDir string, rawPaths []string, card domain.Card) ([]domain.MediaRef, []string) {
	absRoot, err := filepath.Abs(workDir)
	if err != nil {
		return nil, []string{fmt.Sprintf("Could not resolve workspace root for attachments: %v", err)}
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, []string{fmt.Sprintf("Could not resolve workspace symlinks for attachments: %v", err)}
	}

	existing := existingCardMedia(card)
	existingBlobIDs := make(map[string]bool, len(existing))
	existingByKey := make(map[string][]domain.MediaRef, len(existing))
	for _, r := range existing {
		existingBlobIDs[r.BlobID] = true
		key := domain.CanonicalAttachmentKey(r.FileName)
		if key != "" {
			existingByKey[key] = append(existingByKey[key], r)
		}
	}

	seenPaths := make(map[string]bool, len(rawPaths))
	seenBlobs := make(map[string]bool, len(rawPaths))
	var (
		refs     []domain.MediaRef
		warnings []string
	)
	for _, raw := range rawPaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		candidate := p
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(realRoot, candidate)
		}
		candidate = filepath.Clean(candidate)
		if err := pathguard.EnsureConfined([]string{realRoot}, candidate); err != nil {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: path is outside the task workspace.", p))
			continue
		}
		realPath, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: file not found.", p))
			continue
		}
		if err := pathguard.EnsureConfined([]string{realRoot}, realPath); err != nil {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: symlink resolves outside the task workspace.", p))
			continue
		}
		if seenPaths[realPath] {
			continue
		}
		seenPaths[realPath] = true
		info, err := os.Stat(realPath)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: %v.", p, err))
			continue
		}
		if !info.Mode().IsRegular() {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: not a regular file.", p))
			continue
		}
		if info.Size() == 0 {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: file is empty.", p))
			continue
		}
		sum, err := hashFileSHA256(realPath)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: %v.", p, err))
			continue
		}
		fileName, _ := domain.ResolveCanonicalAttachmentName(filepath.Base(realPath), existing)
		nameKey := domain.CanonicalAttachmentKey(fileName)
		alreadyAttached := false
		for _, prev := range existingByKey[nameKey] {
			if prev.SizeBytes == info.Size() && o.blobMatchesSHA256(ctx, prev.BlobID, sum) {
				alreadyAttached = true
				break
			}
		}
		if alreadyAttached {
			continue
		}

		f, err := os.Open(realPath)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: %v.", p, err))
			continue
		}
		ref, putErr := o.cfg.Repo.PutBlob(ctx, fileName, f)
		_ = f.Close()
		if putErr != nil {
			warnings = append(warnings, fmt.Sprintf("Skipped attachment %q: %v.", p, putErr))
			continue
		}
		if seenBlobs[ref.BlobID] || existingBlobIDs[ref.BlobID] {
			continue
		}
		seenBlobs[ref.BlobID] = true
		existingBlobIDs[ref.BlobID] = true
		existing = append([]domain.MediaRef{ref}, existing...)
		if nameKey != "" {
			existingByKey[nameKey] = append(existingByKey[nameKey], ref)
		}
		refs = append(refs, ref)
	}
	return refs, warnings
}

func (o *Orchestrator) cardSkipsGitGates(ctx context.Context, card domain.Card) bool {
	if len(card.Tags) == 0 {
		return false
	}
	tagDefs, err := o.cfg.Repo.ListTags(ctx)
	if err != nil {
		return false
	}
	return domain.CardSkipsGitGates(card.Tags, tagDefs)
}

func (o *Orchestrator) runQualityGates(
	ctx context.Context, col domain.Column, card domain.Card,
	env domain.Environment, summary string, facts *domain.FactStrip,
) (backend.VerdictOutcome, string) {
	usesGit := env.Mode == domain.EnvModeGit || env.Mode == domain.EnvModeWorktree
	skipGitGates := usesGit && o.cardSkipsGitGates(ctx, card)

	if !o.workspaceReady(env.Path) {
		if len(col.Gates) > 0 {
			byName := make(map[string]domain.GateResult, len(facts.GateResults))
			for _, gr := range facts.GateResults {
				byName[gr.Name] = gr
			}
			for _, g := range col.Gates {
				gr, ok := byName[g.Name]
				if !ok {
					return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Cannot advance: remote backend did not report result for required gate %q.", g.Name), summary)
				}
				if !gr.Passed {
					if tail := strings.TrimSpace(gr.OutputTail); tail != "" {
						return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Remote deterministic gate %q failed (exit %d):\n%s", g.Name, gr.ExitCode, tail), summary)
					}
					return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Remote deterministic gate %q failed (exit %d).", g.Name, gr.ExitCode), summary)
				}
			}
		}
		if col.RequireDiff && usesGit && !skipGitGates && strings.TrimSpace(facts.DiffStat) == "" {
			return backend.VerdictReject, withWorkerSummary("Cannot advance: remote backend reported no code diff. Commit your changes or switch the card environment mode to Folder.", summary)
		}
		return backend.VerdictAdvance, summary
	}

	workDir := o.resolveWorkDir(env, card.ID)
	if len(col.Gates) > 0 {
		results, err := RunGates(ctx, workDir, col.Gates)
		facts.GateResults = results
		if err != nil {
			if len(results) > 0 && results[len(results)-1].OutputTail != "" {
				return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Deterministic gate failed: %v\n%s", err, results[len(results)-1].OutputTail), summary)
			}
			return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Deterministic gate failed: %v", err), summary)
		}
	}

	if !usesGit || skipGitGates {
		return backend.VerdictAdvance, summary
	}

	if _, err := o.cfg.Workspace.ValidateGitRepo(ctx, workDir); err != nil {
		return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Cannot run Git checks: %v", err), summary)
	}

	if col.RequireDiff {
		hasDiff, diffStat, headSHA, err := o.cfg.Workspace.CheckDiff(ctx, workDir)
		if headSHA != "" {
			facts.HeadSHA = headSHA
		}
		if diffStat != "" {
			facts.DiffStat = diffStat
		}
		if err != nil {
			return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Cannot verify code diff: %v", err), summary)
		}
		if !hasDiff {
			return backend.VerdictReject, withWorkerSummary("Cannot advance: no code changes were found relative to the base branch. Commit your changes or switch the card environment mode to Folder.", summary)
		}
	}
	if col.RequireCleanGit {
		clean, statusOut, err := o.cfg.Workspace.CheckCleanGit(ctx, workDir)
		if err != nil {
			return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Cannot verify git cleanliness: %v", err), summary)
		}
		if !clean {
			return backend.VerdictReject, withWorkerSummary(fmt.Sprintf("Cannot advance: uncommitted changes remain in the workspace. Commit or remove them before advancing.\n%s", statusOut), summary)
		}
	}
	if facts.HeadSHA == "" {
		if _, diffStat, headSHA, err := o.cfg.Workspace.CheckDiff(ctx, workDir); err == nil {
			facts.HeadSHA = headSHA
			if facts.DiffStat == "" {
				facts.DiffStat = diffStat
			}
		}
	}
	return backend.VerdictAdvance, summary
}

func (o *Orchestrator) applyAdvance(ctx, runCtx context.Context, board domain.Board, col domain.Column, card domain.Card, leaseRunID string, env domain.Environment, summary string, facts *domain.FactStrip, media []domain.MediaRef) {
	nextCol := board.NextColumn(col.ID)
	// Never run AutoMerge if the next column requires explicit human sign-off.
	if nextCol != nil && nextCol.RequiresApproval {
		o.escalate(ctx, col, card, leaseRunID, fmt.Sprintf("Stage passed; explicit sign-off required to enter %q: %s", nextCol.Label, summary), facts, media)
		return
	}
	if env.Mode == domain.EnvModeWorktree && !o.cardSkipsGitGates(ctx, card) && o.workspaceReady(env.Path) {
		shouldMerge := col.AutoMerge
		if !shouldMerge && nextCol != nil && nextCol.MarksDone {
			hasRemote, err := o.cfg.Workspace.HasRemote(runCtx, env.Path)
			if err != nil {
				o.applyReject(ctx, board, col, card, leaseRunID, withWorkerSummary(fmt.Sprintf("Auto-merge failed: %v", err), summary), facts, media)
				return
			}
			shouldMerge = !hasRemote
		}
		if shouldMerge {
			if _, err := o.cfg.Workspace.ValidateGitRepo(runCtx, env.Path); err != nil {
				o.applyReject(ctx, board, col, card, leaseRunID, withWorkerSummary(fmt.Sprintf("Auto-merge failed: %v", err), summary), facts, media)
				return
			}
			headSHA, diffStat, err := o.cfg.Workspace.AutoMerge(runCtx, env.Path, card.ID)
			if err != nil {
				o.applyReject(ctx, board, col, card, leaseRunID, withWorkerSummary(fmt.Sprintf("Auto-merge failed: %v", err), summary), facts, media)
				return
			}
			if headSHA != "" {
				facts.HeadSHA = headSHA
			}
			if diffStat != "" {
				facts.DiffStat = diffStat
			}
		}
	}
	if nextCol == nil {
		_, _ = o.cfg.Repo.ReleaseClaim(ctx, card.ID, leaseRunID)
		_, _ = o.cfg.Repo.UpdateCard(ctx, domain.UpdateCard{
			ID: card.ID, Author: domain.AuthorAgent,
			OverrideLease: true, FactStrip: facts,
		})
		_, _ = o.cfg.Repo.AppendEvent(ctx, card.ID, domain.Event{
			Author: domain.AuthorAgent, Kind: "completed",
			FromCol: col.ID, Body: summary, Media: media, RunURI: leaseRunID, FactStrip: facts,
		})
		o.emitChange()
		return
	}
	_, err := o.cfg.Repo.MoveCards(ctx, domain.MoveCards{
		CardIDs: []string{card.ID}, ToColumn: nextCol.ID, Author: domain.AuthorAgent,
		Reason: summary, OverrideLease: true, RunURI: leaseRunID, FactStrip: facts, Media: media,
	})
	if errors.Is(err, store.ErrApprovalRequired) {
		o.escalate(ctx, col, card, leaseRunID, fmt.Sprintf("Stage passed; explicit sign-off required to enter %q: %s", nextCol.Label, summary), facts, media)
		return
	}
	if err != nil {
		_, _ = o.cfg.Repo.ReleaseClaim(ctx, card.ID, leaseRunID)
		return
	}
	if nextCol.MarksDone && env.Mode == domain.EnvModeWorktree && o.workspaceReady(env.Path) {
		_ = o.cfg.Workspace.CleanupWorktree(ctx, env.Path, card.ID)
	}
	o.emitChange()
}

func (o *Orchestrator) applyReject(ctx context.Context, board domain.Board, col domain.Column, card domain.Card, leaseRunID, summary string, facts *domain.FactStrip, media []domain.MediaRef) {
	_, _ = o.cfg.Repo.AppendEvent(ctx, card.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "rejected",
		FromCol: col.ID, Body: summary, Media: media, RunURI: leaseRunID, FactStrip: facts,
	})
	if domain.ShouldEscalate(col, card.Events) {
		o.escalate(ctx, col, card, leaseRunID, fmt.Sprintf("Retry limit (%d) reached on %q: %s", col.MaxRetries, col.Label, summary), facts, nil)
		return
	}
	bounceTo := strings.TrimSpace(col.RejectTo)
	if bounceTo == "" {
		for i := board.ColumnIndex(col.ID) - 1; i >= 0; i-- {
			if board.Columns[i].Mode == domain.ColumnModeManual {
				bounceTo = board.Columns[i].ID
				break
			}
		}
	}
	if bounceTo == "" {
		o.escalate(ctx, col, card, leaseRunID, summary, facts, nil)
		return
	}
	if _, err := o.cfg.Repo.MoveCards(ctx, domain.MoveCards{
		CardIDs: []string{card.ID}, ToColumn: bounceTo, Author: domain.AuthorAgent,
		Reason: summary, Approved: true, OverrideLease: true, RunURI: leaseRunID, FactStrip: facts,
	}); err != nil {
		o.escalate(ctx, col, card, leaseRunID, fmt.Sprintf("Could not bounce card to %q (%v): %s", bounceTo, err, summary), facts, nil)
		return
	}
	o.emitChange()
}

func (o *Orchestrator) escalate(ctx context.Context, col domain.Column, card domain.Card, leaseRunID, reason string, facts *domain.FactStrip, media []domain.MediaRef) {
	if leaseRunID != "" {
		_, _ = o.cfg.Repo.ReleaseClaim(ctx, card.ID, leaseRunID)
	}
	if facts != nil {
		_, _ = o.cfg.Repo.UpdateCard(ctx, domain.UpdateCard{
			ID: card.ID, Author: domain.AuthorAgent,
			OverrideLease: true, FactStrip: facts,
		})
	}
	_, _ = o.cfg.Repo.AppendEvent(ctx, card.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "escalated",
		FromCol: col.ID, Body: reason, Media: media, FactStrip: facts,
	})
	o.emitChange()
}

func (o *Orchestrator) escalateUnclaimed(ctx context.Context, col domain.Column, cardID, reason string) {
	_, err := o.cfg.Repo.AppendEvent(ctx, cardID, domain.Event{
		Author: domain.AuthorAgent, Kind: "escalated",
		FromCol: col.ID, Body: reason,
	})
	o.emitChange()
	if err == nil {
		o.Notify()
	}
}

func (o *Orchestrator) handleEnvError(ctx context.Context, col domain.Column, cardID, leaseRunID, reason string) {
	if leaseRunID != "" {
		_, _ = o.cfg.Repo.ReleaseClaim(ctx, cardID, leaseRunID)
	}
	_, _ = o.cfg.Repo.AppendEvent(ctx, cardID, domain.Event{
		Author: domain.AuthorAgent, Kind: "env_error",
		FromCol: col.ID, Body: reason,
	})
	o.mu.Lock()
	o.envStrikes[col.ID]++
	strikes := o.envStrikes[col.ID]
	if strikes >= 2 {
		o.envStrikes[col.ID] = 0
	}
	o.mu.Unlock()

	if strikes >= 2 && o.pauseColumn(ctx, col.ID) == nil {
		_, _ = o.cfg.Repo.AppendEvent(ctx, cardID, domain.Event{
			Author: domain.AuthorAgent, Kind: "column_paused", FromCol: col.ID,
			Body: fmt.Sprintf("Paused column %q after 2 consecutive infrastructure errors. Fix the environment issue and resume the column. Last error: %s", col.Label, reason),
		})
	}
	o.emitChange()
}

func (o *Orchestrator) pauseColumn(ctx context.Context, colID string) error {
	for range 2 {
		b, err := o.cfg.Repo.GetBoard(ctx)
		if err != nil {
			return err
		}
		c := b.FindColumn(colID)
		if c == nil || c.State == domain.ColumnStatePaused {
			return nil
		}
		c.State = domain.ColumnStatePaused
		if _, err = o.cfg.Repo.SaveBoard(ctx, b); !errors.Is(err, store.ErrRevisionConflict) {
			return err
		}
	}
	return store.ErrRevisionConflict
}

func (o *Orchestrator) verifyOwnership(ctx context.Context, cardID, colID, leaseRunID string) (domain.Card, domain.Board, bool) {
	card, err := o.cfg.Repo.GetCard(ctx, cardID)
	if err != nil || card.Paired || card.Column != colID || card.ActiveRun == nil || card.ActiveRun.RunID != leaseRunID {
		return domain.Card{}, domain.Board{}, false
	}
	board, err := o.cfg.Repo.GetBoard(ctx)
	if err != nil {
		return domain.Card{}, domain.Board{}, false
	}
	return card, board, true
}

func (o *Orchestrator) workspaceReady(workspace string) bool {
	return o.cfg.Workspace != nil && strings.TrimSpace(workspace) != ""
}

func (o *Orchestrator) resolveWorkDir(env domain.Environment, cardID string) string {
	if env.Mode == domain.EnvModeWorktree && o.cfg.Workspace != nil {
		wt := o.cfg.Workspace.WorktreePath(cardID)
		if _, err := os.Stat(filepath.Join(wt, ".git")); err == nil {
			return wt
		}
	}
	if expanded, err := domain.ExpandHomePath(env.Path); err == nil {
		return expanded
	}
	return strings.TrimSpace(env.Path)
}

func formatWorkspaceDisallowedReason(workspace string, roots []string) string {
	parent := filepath.Dir(filepath.Clean(workspace))
	if len(roots) == 0 {
		return fmt.Sprintf("Workspace %q is not allowed. Add %q to workspace_roots in Settings and retry.", workspace, parent)
	}
	return fmt.Sprintf("Workspace %q is outside configured workspace roots (%s). Add %q to workspace_roots in Settings, then comment or move the card to retry.", workspace, strings.Join(roots, ", "), parent)
}

func (o *Orchestrator) emitChange() {
	if o.cfg.OnChange != nil {
		o.cfg.OnChange()
	}
}

func newLeaseID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("lease-%d-%s", time.Now().UTC().UnixMilli(), hex.EncodeToString(b))
}

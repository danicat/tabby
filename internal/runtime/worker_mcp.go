// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/danicat/tabby/internal/backend"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxInlineReadTextBytes  = 512 << 10 // 512 KiB returned directly as MCP text
	maxInlineReadImageBytes = 10 << 20  // 10 MiB returned directly as MCP ImageContent
	maxBacklogCardsPerRun   = 20        // per-run cap on follow-up backlog cards created by one worker
)

// workerMCPHub hosts the in-process Streamable HTTP MCP endpoint on 127.0.0.1:0
// so local automated runners communicate with Tabby directly in memory using a
// per-run 256-bit Bearer token (zero filesystem IPC, zero board-wide access).
type workerMCPHub struct {
	orch *Orchestrator
	ln   net.Listener
	srv  *http.Server
	url  string

	mu       sync.RWMutex
	sessions map[string]*workerSession
}

type workerSession struct {
	token          string
	cardID         string
	col            domain.Column
	workDir        string
	worktreeBranch string
	workflowBody   string
	tagDefs        []domain.TagDef
	orch           *Orchestrator
	server         *sdkmcp.Server

	mu           sync.Mutex
	verdict      *backend.StageVerdict
	attachments  []domain.MediaRef
	stageDir     string
	createdCards int
}

func startWorkerMCPHub(orch *Orchestrator) (*workerMCPHub, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen worker MCP loopback: %w", err)
	}
	hub := &workerMCPHub{
		orch:     orch,
		ln:       ln,
		url:      fmt.Sprintf("http://%s/worker", ln.Addr().String()),
		sessions: make(map[string]*workerSession),
	}

	mcpHandler := sdkmcp.NewStreamableHTTPHandler(func(r *http.Request) *sdkmcp.Server {
		if s := hub.lookupRequest(r); s != nil {
			return s.server
		}
		return nil
	}, &sdkmcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/worker", func(w http.ResponseWriter, r *http.Request) {
		if hub.lookupRequest(r) == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})

	hub.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = hub.srv.Serve(ln)
	}()
	return hub, nil
}

func (h *workerMCPHub) close() {
	if h == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = h.srv.Shutdown(ctx)

	h.mu.Lock()
	sessions := make([]*workerSession, 0, len(h.sessions))
	for k, s := range h.sessions {
		sessions = append(sessions, s)
		delete(h.sessions, k)
	}
	h.mu.Unlock()
	for _, s := range sessions {
		s.cleanup()
	}
}

func (h *workerMCPHub) register(
	cardID string, col domain.Column, workDir, worktreeBranch, workflowBody string, tagDefs []domain.TagDef,
) (*workerSession, *backend.WorkerMCPConfig) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)

	s := &workerSession{
		token:          token,
		cardID:         cardID,
		col:            col,
		workDir:        workDir,
		worktreeBranch: worktreeBranch,
		workflowBody:   workflowBody,
		tagDefs:        tagDefs,
		orch:           h.orch,
	}
	s.server = s.buildMCPServer()

	h.mu.Lock()
	h.sessions[token] = s
	h.mu.Unlock()

	return s, &backend.WorkerMCPConfig{
		Name:        "task",
		URL:         h.url,
		BearerToken: token,
	}
}

func (h *workerMCPHub) unregister(s *workerSession) {
	if h == nil || s == nil {
		return
	}
	h.mu.Lock()
	delete(h.sessions, s.token)
	h.mu.Unlock()
	s.cleanup()
}

func (h *workerMCPHub) lookupRequest(r *http.Request) *workerSession {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return nil
	}
	got := strings.TrimSpace(auth[len(prefix):])
	if got == "" {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	s := h.sessions[got]
	if s == nil {
		return nil
	}
	if subtle.ConstantTimeCompare([]byte(s.token), []byte(got)) != 1 {
		return nil
	}
	return s
}

func (s *workerSession) cleanup() {
	s.mu.Lock()
	dir := s.stageDir
	s.stageDir = ""
	s.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func (s *workerSession) Verdict() (backend.StageVerdict, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.verdict == nil {
		return backend.StageVerdict{}, false
	}
	return *s.verdict, true
}

func (s *workerSession) Attachments() []domain.MediaRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.attachments) == 0 {
		return nil
	}
	return append([]domain.MediaRef(nil), s.attachments...)
}

func (s *workerSession) ensureStageDir() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stageDir != "" {
		return s.stageDir, nil
	}
	dir, err := os.MkdirTemp("", "tabby-worker-att-*")
	if err != nil {
		return "", err
	}
	s.stageDir = dir
	return dir, nil
}

type taskReadInput struct{}

type taskReadOutput struct {
	TaskID          string               `json:"task_id"`
	Title           string               `json:"title"`
	Description     string               `json:"description,omitempty"`
	Workspace       string               `json:"workspace,omitempty"`
	GitBranch       string               `json:"git_branch,omitempty"`
	Labels          []string             `json:"labels,omitempty"`
	LabelGuidance   []labelGuidanceEntry `json:"label_guidance,omitempty"`
	DependsOn       []string             `json:"depends_on,omitempty"`
	PriorFeedback   []string             `json:"prior_feedback,omitempty"`
	AutomaticChecks []string             `json:"automatic_checks,omitempty"`
	Instructions    string               `json:"instructions,omitempty"`
	Attachments     []domain.MediaRef    `json:"attachments,omitempty"`
}

type taskAttachmentInput struct {
	Action   string `json:"action" jsonschema:"Action to perform: read (inspect an existing attachment on this task) or attach (attach a local file created or updated during this run)."`
	BlobID   string `json:"blob_id,omitempty" jsonschema:"Existing attachment blob_id from task_read when action is read."`
	FileName string `json:"file_name,omitempty" jsonschema:"Attachment file name (lookup key for read when blob_id is omitted, or display name override for attach). Reuse the exact existing filename when updating a showcase, report, or screenshot (use showcase.mp4 for showcase videos; never add _v2, _qa, _final, _verified, or _fixed suffixes)."`
	Path     string `json:"path,omitempty" jsonschema:"Workspace-relative or absolute path to a local file to stream and attach when action is attach."`
}

type taskCommentInput struct {
	Body string `json:"body" jsonschema:"Concise plain-English progress note to record on this task."`
}

type taskCreateBacklogInput struct {
	Title              string   `json:"title" jsonschema:"Short outcome-focused title for the new follow-up task."`
	Description        string   `json:"description" jsonschema:"Self-contained Markdown specification and acceptance criteria for the new task."`
	Tags               []string `json:"tags,omitempty" jsonschema:"Optional tags for the new task (for example feature, bug, or spike). Parent project:* tags are inherited automatically unless already present."`
	DependsOn          []string `json:"depends_on,omitempty" jsonschema:"Optional prerequisite task IDs (for example earlier follow-up tasks just created during this run)."`
	Paired             bool     `json:"paired,omitempty" jsonschema:"Set true to flag the follow-up task for interactive human-agent pairing (automatic stages will skip it)."`
	InheritEnvironment *bool    `json:"inherit_environment,omitempty" jsonschema:"Copy this task's execution environment onto the new task (defaults to true when this task has an environment; set false for no-code tasks)."`
}

type taskCreateBacklogOutput struct {
	TaskID    string   `json:"task_id"`
	Title     string   `json:"title"`
	Column    string   `json:"column"`
	Tags      []string `json:"tags,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	Paired    bool     `json:"paired,omitempty"`
}

type taskFinishInput struct {
	Outcome   string   `json:"outcome" jsonschema:"Final verdict: advance (task passed), reject (rework needed), or blocked (external blocker or environment failure)."`
	Summary   string   `json:"summary" jsonschema:"Concise plain-English verdict-first summary (2 to 4 lines)."`
	ChecksRun []string `json:"checks_run,omitempty" jsonschema:"Exact commands or verification checks executed during this run."`
}

func (s *workerSession) buildMCPServer() *sdkmcp.Server {
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "tabby-task",
		Version: "1.0.0",
	}, nil)

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "task_read",
		Description: "Read the complete assigned task specification, metadata, labels and label guidance, prior feedback, automatic checks, stage instructions, and existing attachments.",
	}, s.handleTaskRead)

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "task_attachment",
		Description: "Inspect an existing file attached to this task (action: read) or attach a deliverable file created or updated during this run (action: attach). Streams directly from disk with no arbitrary size cap. For showcase videos, use the canonical filename showcase.mp4. When updating an existing showcase, report, or screenshot, always reuse the exact existing filename (never add _v2, _qa, _final, _verified, or _fixed suffixes) so revisions stack cleanly into version lineage.",
	}, s.handleTaskAttachment)

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "task_comment",
		Description: "Post an optional concise plain-English progress note on this task while working.",
	}, s.handleTaskComment)

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "task_create_backlog",
		Description: "Create a follow-up task in Backlog (the first manual intake stage) when your task or workflow recommends filing follow-up work. Supports depends_on chaining, tags, and paired mode.",
	}, s.handleTaskCreateBacklog)

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "task_finish",
		Description: "Submit the final structured verdict (advance, reject, or blocked) when your work on this task is complete.",
	}, s.handleTaskFinish)

	return srv
}

// collectCardAttachments returns all distinct card attachments ordered newest-first:
// current-run attachments (newest to oldest), then card.Events (which stores events
// chronologically oldest to newest, walked in reverse), then initial card.Media.
func (s *workerSession) collectCardAttachments(card domain.Card) []domain.MediaRef {
	seen := make(map[string]bool)
	var out []domain.MediaRef
	add := func(list []domain.MediaRef) {
		for i := len(list) - 1; i >= 0; i-- {
			r := list[i]
			if r.BlobID != "" && !seen[r.BlobID] {
				seen[r.BlobID] = true
				out = append(out, r)
			}
		}
	}
	s.mu.Lock()
	runAtts := append([]domain.MediaRef(nil), s.attachments...)
	s.mu.Unlock()
	add(runAtts)
	for i := len(card.Events) - 1; i >= 0; i-- {
		add(card.Events[i].Media)
	}
	add(card.Media)
	return out
}

func (s *workerSession) handleTaskRead(ctx context.Context, _ *sdkmcp.CallToolRequest, _ taskReadInput) (*sdkmcp.CallToolResult, taskReadOutput, error) {
	card, err := s.orch.cfg.Repo.GetCard(ctx, s.cardID)
	if err != nil {
		return workerErrResult("Failed to load task %s: %v", s.cardID, err), taskReadOutput{}, nil
	}
	out := taskReadOutput{
		TaskID:          card.ID,
		Title:           card.Title,
		Description:     card.Description,
		Workspace:       card.EnvPath(),
		GitBranch:       strings.TrimSpace(s.worktreeBranch),
		Labels:          card.Tags,
		LabelGuidance:   collectLabelGuidance(card, s.tagDefs),
		DependsOn:       card.DependsOn,
		PriorFeedback:   collectPriorFeedback(card),
		AutomaticChecks: collectAutomaticChecks(s.col, card, s.tagDefs),
		Instructions:    resolveStageInstructions(s.col, s.workflowBody),
		Attachments:     s.collectCardAttachments(card),
	}
	raw, _ := json.MarshalIndent(out, "", "  ")
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(raw)}},
	}, out, nil
}

func (s *workerSession) handleTaskAttachment(ctx context.Context, _ *sdkmcp.CallToolRequest, in taskAttachmentInput) (*sdkmcp.CallToolResult, any, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch action {
	case "read":
		return s.handleReadAttachment(ctx, in)
	case "attach":
		return s.handleAttachFile(ctx, in)
	default:
		return workerErrResult("Invalid action %q: use read or attach.", in.Action), nil, nil
	}
}

// resolveAttachmentTarget picks the target attachment from a newest-first slice.
// Explicit blob_id lookups always match any exact revision; file_name lookups return
// the newest matching revision (resolving canonical showcase names across legacy
// suffixed revisions in the same lineage).
func resolveAttachmentTarget(atts []domain.MediaRef, wantBlob, rawFileName string) *domain.MediaRef {
	if wantBlob != "" {
		for i := range atts {
			if atts[i].BlobID == wantBlob {
				return &atts[i]
			}
		}
		return nil
	}
	wantName := strings.ToLower(strings.TrimSpace(rawFileName))
	if wantName == "" {
		return nil
	}
	wantKey := domain.CanonicalAttachmentKey(rawFileName)
	if wantKey != "" && wantName == wantKey {
		for i := range atts {
			if strings.ToLower(strings.TrimSpace(atts[i].FileName)) == wantName ||
				domain.CanonicalAttachmentKey(atts[i].FileName) == wantKey {
				return &atts[i]
			}
		}
		return nil
	}
	for i := range atts {
		if strings.ToLower(strings.TrimSpace(atts[i].FileName)) == wantName {
			return &atts[i]
		}
	}
	if wantKey != "" {
		for i := range atts {
			if domain.CanonicalAttachmentKey(atts[i].FileName) == wantKey {
				return &atts[i]
			}
		}
	}
	return nil
}

func (s *workerSession) handleReadAttachment(ctx context.Context, in taskAttachmentInput) (*sdkmcp.CallToolResult, any, error) {
	card, err := s.orch.cfg.Repo.GetCard(ctx, s.cardID)
	if err != nil {
		return workerErrResult("Failed to load task %s: %v", s.cardID, err), nil, nil
	}
	atts := s.collectCardAttachments(card)
	wantBlob := strings.TrimSpace(in.BlobID)
	wantName := strings.ToLower(strings.TrimSpace(in.FileName))
	if wantBlob == "" && wantName == "" {
		return workerErrResult("Provide blob_id or file_name to read an attachment."), nil, nil
	}
	target := resolveAttachmentTarget(atts, wantBlob, in.FileName)
	if target == nil {
		return workerErrResult("Attachment not found on task %s.", s.cardID), nil, nil
	}

	rc, mimeType, err := s.orch.cfg.Repo.OpenBlob(ctx, target.BlobID)
	if err != nil {
		return workerErrResult("Failed to open attachment %s: %v", target.FileName, err), nil, nil
	}
	defer func() { _ = rc.Close() }()

	if mimeType == "" {
		mimeType = target.MimeType
	}

	// Native image content block for screenshots/mockups up to 10 MiB.
	if (mimeType == "image/png" || mimeType == "image/jpeg" || mimeType == "image/gif" || mimeType == "image/webp") && target.SizeBytes <= maxInlineReadImageBytes {
		data, err := io.ReadAll(rc)
		if err != nil {
			return workerErrResult("Failed reading image %s: %v", target.FileName, err), nil, nil
		}
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: fmt.Sprintf("Image attachment %s (%s, %d bytes).", target.FileName, mimeType, len(data))},
				&sdkmcp.ImageContent{Data: data, MIMEType: mimeType},
			},
		}, nil, nil
	}

	// Inline UTF-8 text for Markdown/code/JSON/CSV files up to 512 KiB.
	if target.SizeBytes <= maxInlineReadTextBytes {
		data, err := io.ReadAll(rc)
		if err != nil {
			return workerErrResult("Failed reading attachment %s: %v", target.FileName, err), nil, nil
		}
		if isLikelyUTF8Text(data) {
			return &sdkmcp.CallToolResult{
				Content: []sdkmcp.Content{
					&sdkmcp.TextContent{Text: fmt.Sprintf("Attachment %s (%d bytes):\n\n%s", target.FileName, len(data), string(data))},
				},
			}, nil, nil
		}
		if _, err := rc.Seek(0, io.SeekStart); err != nil {
			return workerErrResult("Failed rewinding attachment %s: %v", target.FileName, err), nil, nil
		}
	}

	// Stream larger or binary files into a per-run temp folder and return the local path.
	stageDir, err := s.ensureStageDir()
	if err != nil {
		return workerErrResult("Failed preparing attachment staging directory: %v", err), nil, nil
	}
	safeName := filepath.Base(strings.TrimSpace(target.FileName))
	if safeName == "" || safeName == "." || safeName == ".." {
		safeName = target.BlobID
	}
	stagedPath := filepath.Join(stageDir, target.BlobID+"-"+safeName)
	outFile, err := os.OpenFile(stagedPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return workerErrResult("Failed creating staged attachment file: %v", err), nil, nil
	}
	written, copyErr := io.Copy(outFile, rc)
	closeErr := outFile.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(stagedPath)
		if copyErr != nil {
			return workerErrResult("Failed staging attachment %s: %v", target.FileName, copyErr), nil, nil
		}
		return workerErrResult("Failed closing staged attachment %s: %v", target.FileName, closeErr), nil, nil
	}
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: fmt.Sprintf("Staged attachment %s (%s, %d bytes) at local path: %s", target.FileName, mimeType, written, stagedPath)},
		},
	}, nil, nil
}

func (s *workerSession) handleAttachFile(ctx context.Context, in taskAttachmentInput) (*sdkmcp.CallToolResult, any, error) {
	rawPath := strings.TrimSpace(in.Path)
	if rawPath == "" {
		return workerErrResult("path is required when action is attach."), nil, nil
	}
	candidate := rawPath
	if !filepath.IsAbs(candidate) && !strings.HasPrefix(candidate, "~") {
		candidate = filepath.Join(s.workDir, candidate)
	}
	expanded, err := domain.ExpandAbsPath(candidate)
	if err != nil {
		return workerErrResult("Cannot resolve path %q: %v", rawPath, err), nil, nil
	}
	realPath, err := filepath.EvalSymlinks(expanded)
	if err != nil {
		return workerErrResult("File %q not found: %v", rawPath, err), nil, nil
	}
	if domain.IsProtectedPath(realPath) {
		return workerErrResult("Path %q is inside a protected credential directory and cannot be attached.", rawPath), nil, nil
	}
	info, err := os.Stat(realPath)
	if err != nil {
		return workerErrResult("Cannot inspect %q: %v", rawPath, err), nil, nil
	}
	if !info.Mode().IsRegular() {
		return workerErrResult("Path %q is not a regular file.", rawPath), nil, nil
	}
	if info.Size() == 0 {
		return workerErrResult("File %q is empty (0 bytes).", rawPath), nil, nil
	}

	// Stream SHA-256 directly from disk (constant ~32 KB RAM) to deduplicate against existing card attachments.
	sum, err := hashFileSHA256(realPath)
	if err != nil {
		return workerErrResult("Cannot read %q: %v", rawPath, err), nil, nil
	}
	displayName := strings.TrimSpace(in.FileName)
	if displayName == "" {
		displayName = filepath.Base(realPath)
	}

	card, err := s.orch.cfg.Repo.GetCard(ctx, s.cardID)
	if err != nil {
		return workerErrResult("Failed loading task %s: %v", s.cardID, err), nil, nil
	}
	existing := s.collectCardAttachments(card)
	displayName, normNote := domain.ResolveCanonicalAttachmentName(displayName, existing)
	nameKey := strings.ToLower(displayName)
	canonKey := domain.CanonicalAttachmentKey(displayName)
	for _, prev := range existing {
		prevName := strings.ToLower(strings.TrimSpace(prev.FileName))
		if prevName != nameKey && (canonKey == "" || domain.CanonicalAttachmentKey(prev.FileName) != canonKey) {
			continue
		}
		if prevName == nameKey && prev.SizeBytes == info.Size() && s.orch.blobMatchesSHA256(ctx, prev.BlobID, sum) {
			msg := fmt.Sprintf("Attachment %s (%d bytes) is already attached to %s with identical content (blob_id: %s).", prev.FileName, prev.SizeBytes, s.cardID, prev.BlobID)
			if normNote != "" {
				msg += " " + normNote
			}
			return &sdkmcp.CallToolResult{
				Content: []sdkmcp.Content{
					&sdkmcp.TextContent{Text: msg},
				},
			}, nil, nil
		}
		// Only deduplicate against the latest revision in this lineage so reverting
		// to an earlier revision's bytes still records it as the new latest attachment.
		break
	}

	f, err := os.Open(realPath)
	if err != nil {
		return workerErrResult("Cannot open %q: %v", rawPath, err), nil, nil
	}
	ref, putErr := s.orch.cfg.Repo.PutBlob(ctx, displayName, f)
	_ = f.Close()
	if putErr != nil {
		return workerErrResult("Failed storing attachment %q: %v", displayName, putErr), nil, nil
	}

	s.mu.Lock()
	for i, prev := range s.attachments {
		if prev.BlobID == ref.BlobID && strings.EqualFold(strings.TrimSpace(prev.FileName), strings.TrimSpace(ref.FileName)) {
			s.attachments = append(s.attachments[:i], s.attachments[i+1:]...)
			break
		}
	}
	s.attachments = append(s.attachments, ref)
	s.mu.Unlock()

	msg := fmt.Sprintf("Attached %s (%s, %d bytes, blob_id: %s) to %s.", ref.FileName, ref.MimeType, ref.SizeBytes, ref.BlobID, s.cardID)
	if normNote != "" {
		msg += " " + normNote
	}
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: msg},
		},
	}, nil, nil
}

func (s *workerSession) handleTaskComment(ctx context.Context, _ *sdkmcp.CallToolRequest, in taskCommentInput) (*sdkmcp.CallToolResult, any, error) {
	body := strings.TrimSpace(in.Body)
	if body == "" {
		return workerErrResult("body is required for task_comment."), nil, nil
	}
	if _, err := s.orch.cfg.Repo.AppendEvent(ctx, s.cardID, domain.Event{
		Author: domain.AuthorAgent,
		Kind:   "commented",
		Body:   body,
	}); err != nil {
		return workerErrResult("Failed recording comment on %s: %v", s.cardID, err), nil, nil
	}
	s.orch.emitChange()
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: fmt.Sprintf("Recorded comment on %s.", s.cardID)}},
	}, nil, nil
}

func findBacklogIntakeColumn(board domain.Board) (domain.Column, bool) {
	for _, col := range board.Columns {
		if col.Mode == domain.ColumnModeManual && !col.RequiresApproval && !col.MarksDone {
			return col, true
		}
	}
	return domain.Column{}, false
}

func (s *workerSession) handleTaskCreateBacklog(ctx context.Context, _ *sdkmcp.CallToolRequest, in taskCreateBacklogInput) (*sdkmcp.CallToolResult, taskCreateBacklogOutput, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return workerErrResult("title is required for task_create_backlog."), taskCreateBacklogOutput{}, nil
	}
	desc := strings.TrimSpace(in.Description)
	if desc == "" {
		return workerErrResult("description is required for task_create_backlog."), taskCreateBacklogOutput{}, nil
	}

	s.mu.Lock()
	if s.createdCards >= maxBacklogCardsPerRun {
		s.mu.Unlock()
		return workerErrResult("Per-run limit reached: a worker may create at most %d follow-up backlog tasks per run.", maxBacklogCardsPerRun), taskCreateBacklogOutput{}, nil
	}
	s.createdCards++
	s.mu.Unlock()

	createdOK := false
	defer func() {
		if !createdOK {
			s.mu.Lock()
			s.createdCards--
			s.mu.Unlock()
		}
	}()

	board, err := s.orch.cfg.Repo.GetBoard(ctx)
	if err != nil {
		return workerErrResult("Failed to load board: %v", err), taskCreateBacklogOutput{}, nil
	}
	intakeCol, ok := findBacklogIntakeColumn(board)
	if !ok {
		return workerErrResult("Cannot create backlog task: board has no manual intake column without approval gates."), taskCreateBacklogOutput{}, nil
	}

	parentCard, err := s.orch.cfg.Repo.GetCard(ctx, s.cardID)
	if err != nil {
		return workerErrResult("Failed to load parent task %s: %v", s.cardID, err), taskCreateBacklogOutput{}, nil
	}

	var env *domain.Environment
	inheritEnv := in.InheritEnvironment == nil || *in.InheritEnvironment
	if inheritEnv && parentCard.Environment != nil && strings.TrimSpace(parentCard.Environment.Path) != "" {
		cp := *parentCard.Environment
		env = &cp
	}

	tags := domain.DedupeStrings(in.Tags)
	hasProjectTag := false
	for _, t := range tags {
		if strings.HasPrefix(strings.ToLower(t), "project:") {
			hasProjectTag = true
			break
		}
	}
	if !hasProjectTag {
		for _, t := range parentCard.Tags {
			if strings.HasPrefix(strings.ToLower(t), "project:") {
				tags = append([]string{t}, tags...)
			}
		}
		tags = domain.DedupeStrings(tags)
	}

	created, err := s.orch.cfg.Repo.CreateCard(ctx, domain.CreateCard{
		Title:       title,
		Description: desc,
		Column:      intakeCol.ID,
		Environment: env,
		Tags:        tags,
		DependsOn:   in.DependsOn,
		Paired:      in.Paired,
		Author:      domain.AuthorAgent,
	})
	if err != nil {
		return workerErrResult("Failed creating backlog task: %v", err), taskCreateBacklogOutput{}, nil
	}

	createdOK = true
	s.orch.emitChange()

	out := taskCreateBacklogOutput{
		TaskID:    created.ID,
		Title:     created.Title,
		Column:    created.Column,
		Tags:      created.Tags,
		DependsOn: created.DependsOn,
		Paired:    created.Paired,
	}
	raw, _ := json.MarshalIndent(out, "", "  ")
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{
				Text: fmt.Sprintf("Created backlog task %s (%s) in %q.\n%s", created.ID, created.Title, intakeCol.Label, string(raw)),
			},
		},
	}, out, nil
}

func (s *workerSession) handleTaskFinish(_ context.Context, _ *sdkmcp.CallToolRequest, in taskFinishInput) (*sdkmcp.CallToolResult, any, error) {
	v, err := backend.ValidateVerdict(backend.StageVerdict{
		Outcome:   backend.VerdictOutcome(strings.ToLower(strings.TrimSpace(in.Outcome))),
		Summary:   in.Summary,
		ChecksRun: in.ChecksRun,
	})
	if err != nil {
		return workerErrResult("Invalid verdict: %v", err), nil, nil
	}
	s.mu.Lock()
	s.verdict = &v
	s.mu.Unlock()
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: fmt.Sprintf("Recorded final verdict (%s) for %s. You may now conclude your turn.", v.Outcome, s.cardID)}},
	}, nil, nil
}

func workerErrResult(format string, args ...any) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{
		IsError: true,
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: fmt.Sprintf(format, args...)}},
	}
}

func hashFileSHA256(path string) ([32]byte, error) {
	var out [32]byte
	f, err := os.Open(path)
	if err != nil {
		return out, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return out, err
	}
	copy(out[:], h.Sum(nil))
	return out, nil
}

func isLikelyUTF8Text(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	probe := min(len(data), 8192)
	for i := range probe {
		if data[i] == 0 {
			return false
		}
	}
	return true
}

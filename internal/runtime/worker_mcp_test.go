// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/backend"
	localbe "github.com/danicat/tabby/internal/backend/local"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/runtime"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func callWorkerTaskRead(t *testing.T, ctx context.Context, spec backend.RunSpec) string {
	t.Helper()
	if spec.WorkerMCP == nil || spec.WorkerMCP.URL == "" {
		t.Fatalf("expected WorkerMCP attached to RunSpec")
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-worker", Version: "1.0.0"}, nil)
	sess, err := client.Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint: spec.WorkerMCP.URL,
		HTTPClient: &http.Client{
			Transport: bearerRoundTripper{token: spec.WorkerMCP.BearerToken, base: http.DefaultTransport},
		},
	}, nil)
	if err != nil {
		t.Fatalf("connect worker MCP: %v", err)
	}
	defer func() { _ = sess.Close() }()
	res, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{Name: "task_read", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("task_read failed: res=%+v err=%v", res, err)
	}
	return res.Content[0].(*sdkmcp.TextContent).Text
}

func TestWorkerMCPFullLifecycleAndScoping(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()

	// Seed a tag mini-prompt and two cards: target card + unrelated card with a private attachment.
	if _, err := st.SaveTag(ctx, domain.TagDef{
		Name:        "spike",
		Description: "Write a concise verdict-first report.",
	}); err != nil {
		t.Fatal(err)
	}
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "exec", Label: "Execute", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Prompt: "Run the spike cleanly."},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	otherCard, _ := st.CreateCard(ctx, domain.CreateCard{Title: "Other secret card", Column: "ready"})
	secretBlob, err := st.PutBlob(ctx, "secret.txt", strings.NewReader("top-secret-other-card"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendEvent(ctx, otherCard.ID, domain.Event{
		Author: domain.AuthorHuman, Kind: "commented", Body: "secret", Media: []domain.MediaRef{secretBlob},
	})

	card, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Design new API",
		Description: "Inspect the attached spec and deliver report.md.",
		Column:      "ready",
		Tags:        []string{"spike"},
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}
	inputBlob, err := st.PutBlob(ctx, "spec.md", strings.NewReader("# Input Spec\nKeep it minimal.\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.AppendEvent(ctx, card.ID, domain.Event{
		Author: domain.AuthorHuman, Kind: "commented", Body: "Attached initial spec.", Media: []domain.MediaRef{inputBlob},
	})
	if _, err := st.MoveCards(ctx, domain.MoveCards{
		CardIDs: []string{card.ID}, ToColumn: "exec", Author: domain.AuthorHuman,
		Reason: "Focus on local ergonomics first.",
	}); err != nil {
		t.Fatal(err)
	}

	deliverablePath := filepath.Join(ws, "report.md")
	if err := os.WriteFile(deliverablePath, []byte("# Spike Report\nAll clear.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var capturedURL, capturedToken string
	var workerErr error

	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		if spec.WorkerMCP == nil || spec.WorkerMCP.URL == "" || spec.WorkerMCP.BearerToken == "" {
			mu.Lock()
			workerErr = os.ErrInvalid
			mu.Unlock()
			return backend.RunResult{Err: os.ErrInvalid}
		}
		mu.Lock()
		capturedURL, capturedToken = spec.WorkerMCP.URL, spec.WorkerMCP.BearerToken
		mu.Unlock()

		// 1. Unauthenticated request must fail with 401.
		resp, err := http.Post(spec.WorkerMCP.URL, "application/json", bytes.NewReader([]byte(`{}`)))
		if err != nil {
			return backend.RunResult{Err: err}
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("expected 401 without bearer token, got %d", resp.StatusCode)
		}

		// 2. Connect official MCP Streamable HTTP client with the per-run bearer token.
		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-worker", Version: "1.0.0"}, nil)
		sess, err := client.Connect(runCtx, &sdkmcp.StreamableClientTransport{
			Endpoint: spec.WorkerMCP.URL,
			HTTPClient: &http.Client{
				Transport: bearerRoundTripper{token: spec.WorkerMCP.BearerToken, base: http.DefaultTransport},
			},
		}, nil)
		if err != nil {
			return backend.RunResult{Err: err}
		}
		defer func() { _ = sess.Close() }()

		// 3. Call task_read and verify full story, label guidance, prior human move note, and attachments.
		readRes, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{Name: "task_read", Arguments: map[string]any{}})
		if err != nil || readRes.IsError {
			t.Errorf("task_read failed: res=%+v err=%v", readRes, err)
			return backend.RunResult{Err: err}
		}
		readText := readRes.Content[0].(*sdkmcp.TextContent).Text
		for _, want := range []string{card.ID, "Design new API", "Write a concise verdict-first report.", "Focus on local ergonomics first.", "spec.md"} {
			if !strings.Contains(readText, want) {
				t.Errorf("task_read missing %q in:\n%s", want, readText)
			}
		}

		// 4. Read this card's attachment (allowed) and another card's blob (must be blocked).
		attRes, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "read", "file_name": "spec.md"},
		})
		if err != nil || attRes.IsError || !strings.Contains(attRes.Content[0].(*sdkmcp.TextContent).Text, "Keep it minimal.") {
			t.Errorf("task_attachment read spec.md failed: res=%+v err=%v", attRes, err)
		}
		crossRes, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "read", "blob_id": secretBlob.BlobID},
		})
		if err != nil || !crossRes.IsError {
			t.Errorf("expected cross-card attachment read rejected, got res=%+v err=%v", crossRes, err)
		}

		// 5. Attach deliverable twice (second call deduplicates cleanly).
		for range 2 {
			upRes, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
				Name:      "task_attachment",
				Arguments: map[string]any{"action": "attach", "path": "report.md"},
			})
			if err != nil || upRes.IsError {
				t.Errorf("task_attachment attach failed: res=%+v err=%v", upRes, err)
			}
		}

		// 6. Post a live progress comment.
		cRes, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_comment",
			Arguments: map[string]any{"body": "Halfway through verifying spec."},
		})
		if err != nil || cRes.IsError {
			t.Errorf("task_comment failed: res=%+v err=%v", cRes, err)
		}

		// 7. Submit final verdict natively via task_finish (returning empty stdout Verdict!).
		fRes, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name: "task_finish",
			Arguments: map[string]any{
				"outcome":    "advance",
				"summary":    "Pass: Completed API design report and attached report.md.",
				"checks_run": []string{"manual review"},
			},
		})
		if err != nil || fRes.IsError {
			t.Errorf("task_finish failed: res=%+v err=%v", fRes, err)
		}

		// Return empty RunResult.Verdict to prove task_finish drove the transition.
		return backend.RunResult{}
	})

	orch, _ := runtime.New(runtime.Config{Repo: st, Backend: fb, TickInterval: 20 * time.Millisecond})
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	waitFor(t, 5*time.Second, func() bool {
		c, _ := st.GetCard(ctx, card.ID)
		return c.Column == "done"
	}, "card advances to done via task_finish")

	mu.Lock()
	gotURL, gotTok, gotErr := capturedURL, capturedToken, workerErr
	mu.Unlock()
	if gotErr != nil {
		t.Fatalf("worker error: %v", gotErr)
	}

	// Verify live progress comment and deduplicated report.md attachment landed on the card.
	finalCard, _ := st.GetCard(ctx, card.ID)
	if !hasEventContaining(finalCard.Events, "commented", "Halfway through verifying spec.") {
		t.Fatalf("expected live task_comment on card, events=%+v", finalCard.Events)
	}
	var reportCount int
	for _, ev := range finalCard.Events {
		for _, m := range ev.Media {
			if m.FileName == "report.md" {
				reportCount++
			}
		}
	}
	if reportCount != 1 {
		t.Fatalf("expected report.md attached exactly once, got %d", reportCount)
	}

	// Token must be revoked immediately after the run finishes.
	waitFor(t, 2*time.Second, func() bool {
		req, _ := http.NewRequest(http.MethodPost, gotURL, bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+gotTok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusUnauthorized
	}, "per-run bearer token revoked after run completion")

	_ = json.Valid(nil)
}

func TestWorkerMCPCreateBacklogCard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "backlog", Label: "Backlog", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "ready", Label: "Ready", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, RequiresApproval: true},
		{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Prompt: "File follow-up cards."},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	parent, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Architecture spike",
		Description: "Create sequenced implementation cards.",
		Column:      "deploy",
		Tags:        []string{"project:demo", "spike"},
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}

	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "spike-worker", Version: "1.0.0"}, nil)
		sess, err := client.Connect(runCtx, &sdkmcp.StreamableClientTransport{
			Endpoint: spec.WorkerMCP.URL,
			HTTPClient: &http.Client{
				Transport: bearerRoundTripper{token: spec.WorkerMCP.BearerToken, base: http.DefaultTransport},
			},
		}, nil)
		if err != nil {
			return backend.RunResult{Err: err}
		}
		defer func() { _ = sess.Close() }()

		// Create card 1 inheriting workspace + project:demo tag.
		res1, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name: "task_create_backlog",
			Arguments: map[string]any{
				"title":       "Phase 1: Core schema",
				"description": "- [ ] Define schema",
				"tags":        []string{"feature"},
			},
		})
		if err != nil || res1.IsError {
			t.Errorf("create backlog task 1 failed: res=%+v err=%v", res1, err)
		}
		var out1 struct {
			TaskID string `json:"task_id"`
		}
		raw1, _ := json.Marshal(res1.StructuredContent)
		_ = json.Unmarshal(raw1, &out1)
		if out1.TaskID == "" {
			t.Errorf("expected task_id from task 1, got %s", raw1)
		}

		// Create card 2 depending on card 1, paired, without workspace environment.
		res2, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name: "task_create_backlog",
			Arguments: map[string]any{
				"title":               "Phase 2: UX review",
				"description":         "- [ ] Review mockups",
				"depends_on":          []string{out1.TaskID},
				"paired":              true,
				"inherit_environment": false,
			},
		})
		if err != nil || res2.IsError {
			t.Errorf("create backlog task 2 failed: res=%+v err=%v", res2, err)
		}

		// Empty title must fail fast.
		badRes, _ := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name: "task_create_backlog",
			Arguments: map[string]any{
				"title":       "",
				"description": "missing title",
			},
		})
		if !badRes.IsError {
			t.Errorf("expected empty title to fail")
		}

		_, _ = sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name: "task_finish",
			Arguments: map[string]any{
				"outcome": "advance",
				"summary": "Created 2 follow-up cards in Backlog.",
			},
		})
		return backend.RunResult{}
	})

	wtMgr, err := localbe.NewWorktreeManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	orch, err := runtime.New(runtime.Config{
		Repo: st, Backend: fb, Workspace: wtMgr,
		LeaderLockPath: filepath.Join(t.TempDir(), "leader.lock"),
		TickInterval:   20 * time.Millisecond,
	})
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
		c, err := st.GetCard(ctx, parent.ID)
		return err == nil && c.Column == "done"
	}, "parent card advances to done")

	all, err := st.ListFullCards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var c1, c2 *domain.Card
	for i := range all {
		switch all[i].Title {
		case "Phase 1: Core schema":
			c1 = &all[i]
		case "Phase 2: UX review":
			c2 = &all[i]
		}
	}
	if c1 == nil || c2 == nil {
		t.Fatalf("expected both follow-up cards created, got %d total cards", len(all))
	}
	if c1.Column != "backlog" || c2.Column != "backlog" {
		t.Fatalf("expected both cards in backlog, got %q and %q", c1.Column, c2.Column)
	}
	if c1.EnvPath() != ws || c2.EnvPath() != "" {
		t.Fatalf("unexpected environments: c1=%q c2=%q", c1.EnvPath(), c2.EnvPath())
	}
	if !domain.HasTag(c1.Tags, "project:demo") || !domain.HasTag(c1.Tags, "feature") {
		t.Fatalf("c1 should inherit project:demo and keep feature, got %v", c1.Tags)
	}
	if !c2.Paired || len(c2.DependsOn) != 1 || c2.DependsOn[0] != c1.ID {
		t.Fatalf("c2 paired/depends_on mismatch: paired=%v depends_on=%v", c2.Paired, c2.DependsOn)
	}
}

func TestWorkerMCPTaskCreateBacklogConcurrentCap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "backlog", Label: "Backlog", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "deploy", Label: "Deploy", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Prompt: "File follow-up cards."},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	parent, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Concurrent spike",
		Description: "Burst backlog creation.",
		Column:      "deploy",
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
	})
	if err != nil {
		t.Fatal(err)
	}

	const attempts = 25
	var succeeded atomic.Int32
	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "burst-worker", Version: "1.0.0"}, nil)
		sess, err := client.Connect(runCtx, &sdkmcp.StreamableClientTransport{
			Endpoint: spec.WorkerMCP.URL,
			HTTPClient: &http.Client{
				Transport: bearerRoundTripper{token: spec.WorkerMCP.BearerToken, base: http.DefaultTransport},
			},
		}, nil)
		if err != nil {
			return backend.RunResult{Err: err}
		}
		defer func() { _ = sess.Close() }()

		var wg sync.WaitGroup
		for i := range attempts {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				res, callErr := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
					Name: "task_create_backlog",
					Arguments: map[string]any{
						"title":       fmt.Sprintf("Follow-up %d", idx),
						"description": "Concurrent cap test.",
					},
				})
				if callErr == nil && res != nil && !res.IsError {
					succeeded.Add(1)
				}
			}(i)
		}
		wg.Wait()

		_, _ = sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_finish",
			Arguments: map[string]any{"outcome": "advance", "summary": "Burst finished."},
		})
		return backend.RunResult{}
	})

	wtMgr, err := localbe.NewWorktreeManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	orch, err := runtime.New(runtime.Config{
		Repo: st, Backend: fb, Workspace: wtMgr,
		LeaderLockPath: filepath.Join(t.TempDir(), "leader.lock"),
		TickInterval:   20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	defer func() {
		cancel()
		<-done
	}()

	waitFor(t, 10*time.Second, func() bool {
		c, err := st.GetCard(ctx, parent.ID)
		return err == nil && c.Column == "done"
	}, "parent card advances to done")

	if got := succeeded.Load(); got != 20 {
		t.Fatalf("concurrent task_create_backlog succeeded=%d, want strictly 20", got)
	}
}

func TestWorkerMCPAttachmentLineageNormalization(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "in_progress", Label: "Execute", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Prompt: "Verify showcase lineage."},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})
	if err := os.WriteFile(filepath.Join(ws, "showcase_v2.mp4"), []byte("qa-showcase-bytes-v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "T-0411_art_bible_qa_showcase.mp4"), []byte("qa-legacy-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "design_review.md"), []byte("# Design Review\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "showcase_final.mp4"), []byte("auto-attached-showcase-v3"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "bug_fixed.png"), []byte("png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pre-populate card with an Execute showcase, a legacy showcase, and a non-showcase base file.
	execShowcase, err := st.PutBlob(ctx, "showcase.mp4", bytes.NewReader([]byte("exec-showcase-bytes-v1")))
	if err != nil {
		t.Fatal(err)
	}
	legacyShowcase, err := st.PutBlob(ctx, "T-0411_art_bible_showcase.mp4", bytes.NewReader([]byte("exec-legacy-bytes")))
	if err != nil {
		t.Fatal(err)
	}
	legacyOnlyShowcase, err := st.PutBlob(ctx, "legacy_qa_showcase.txt", bytes.NewReader([]byte("legacy-showcase-notes")))
	if err != nil {
		t.Fatal(err)
	}
	baseDesign, err := st.PutBlob(ctx, "design.md", bytes.NewReader([]byte("# Design\n")))
	if err != nil {
		t.Fatal(err)
	}

	card, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Verify showcase lineage",
		Description: "Ensure re-recorded showcases reuse canonical filenames.",
		Column:      "in_progress",
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
		Media:       []domain.MediaRef{execShowcase, legacyShowcase, legacyOnlyShowcase, baseDesign},
	})
	if err != nil {
		t.Fatal(err)
	}

	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "qa-worker", Version: "1.0.0"}, nil)
		sess, err := client.Connect(runCtx, &sdkmcp.StreamableClientTransport{
			Endpoint: spec.WorkerMCP.URL,
			HTTPClient: &http.Client{
				Transport: bearerRoundTripper{token: spec.WorkerMCP.BearerToken, base: http.DefaultTransport},
			},
		}, nil)
		if err != nil {
			return backend.RunResult{Err: err}
		}
		defer func() { _ = sess.Close() }()

		// Verify task_attachment tool description documents canonical showcase naming.
		listed, err := sess.ListTools(runCtx, nil)
		if err != nil {
			t.Errorf("ListTools: %v", err)
			return backend.RunResult{Err: err}
		}
		var attTool *sdkmcp.Tool
		for _, tool := range listed.Tools {
			if tool.Name == "task_attachment" {
				attTool = tool
				break
			}
		}
		if attTool == nil || !strings.Contains(attTool.Description, "showcase.mp4") {
			t.Errorf("task_attachment description missing showcase.mp4: %+v", attTool)
		}

		// Attaching showcase_v2.mp4 must normalize to existing showcase.mp4.
		res1, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "attach", "path": "showcase_v2.mp4"},
		})
		if err != nil || res1.IsError {
			t.Errorf("attach showcase_v2.mp4 failed: res=%+v err=%v", res1, err)
		} else if txt := res1.Content[0].(*sdkmcp.TextContent).Text; !strings.Contains(txt, "Attached showcase.mp4") || !strings.Contains(txt, "Normalized") {
			t.Errorf("expected normalization to showcase.mp4, got: %s", txt)
		}

		// Reading by canonical name falls back to legacy suffixed showcase, and reading by suffixed name falls back to canonical.
		readLegacy, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "read", "file_name": "legacy_showcase.txt"},
		})
		if err != nil || readLegacy.IsError || !strings.Contains(readLegacy.Content[0].(*sdkmcp.TextContent).Text, "legacy-showcase-notes") {
			t.Errorf("canonical fallback read legacy_showcase.txt failed: res=%+v err=%v", readLegacy, err)
		}
		readSuffixed, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "read", "file_name": "showcase_qa.mp4"},
		})
		if err != nil || readSuffixed.IsError || !strings.Contains(readSuffixed.Content[0].(*sdkmcp.TextContent).Text, "showcase.mp4") {
			t.Errorf("canonical fallback read showcase_qa.mp4 failed: res=%+v err=%v", readSuffixed, err)
		}

		// Attaching T-0411_art_bible_qa_showcase.mp4 must normalize to existing T-0411_art_bible_showcase.mp4.
		res2, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "attach", "path": "T-0411_art_bible_qa_showcase.mp4"},
		})
		if err != nil || res2.IsError {
			t.Errorf("attach T-0411_art_bible_qa_showcase.mp4 failed: res=%+v err=%v", res2, err)
		} else if txt := res2.Content[0].(*sdkmcp.TextContent).Text; !strings.Contains(txt, "Attached T-0411_art_bible_showcase.mp4") {
			t.Errorf("expected normalization to T-0411_art_bible_showcase.mp4, got: %s", txt)
		}

		// Non-showcase deliverable design_review.md must NOT be renamed to design.md.
		res3, err := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "attach", "path": "design_review.md"},
		})
		if err != nil || res3.IsError {
			t.Errorf("attach design_review.md failed: res=%+v err=%v", res3, err)
		} else if txt := res3.Content[0].(*sdkmcp.TextContent).Text; !strings.Contains(txt, "Attached design_review.md") || strings.Contains(txt, "Normalized") {
			t.Errorf("design_review.md must not be normalized, got: %s", txt)
		}

		// Return verdict with auto-attached artifacts so orchestrator ingestRunAttachments is also verified.
		return backend.RunResult{
			Verdict: backend.StageVerdict{
				Outcome:     backend.VerdictAdvance,
				Summary:     "QA showcases stacked cleanly.",
				Attachments: []string{"showcase_final.mp4", "bug_fixed.png"},
			},
		}
	})

	wtMgr, err := localbe.NewWorktreeManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	orch, err := runtime.New(runtime.Config{
		Repo: st, Backend: fb, Workspace: wtMgr,
		LeaderLockPath: filepath.Join(t.TempDir(), "leader.lock"),
		TickInterval:   20 * time.Millisecond,
	})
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
		c, err := st.GetCard(ctx, card.ID)
		return err == nil && c.Column != "in_progress"
	}, "card advances after QA attachment normalization")

	updated, err := st.GetCard(ctx, card.ID)
	if err != nil {
		t.Fatal(err)
	}
	var attachedNames []string
	for _, ev := range updated.Events {
		for _, m := range ev.Media {
			attachedNames = append(attachedNames, m.FileName)
		}
	}
	wantNames := []string{"showcase.mp4", "T-0411_art_bible_showcase.mp4", "design_review.md", "showcase.mp4", "bug_fixed.png"}
	if len(attachedNames) != len(wantNames) {
		t.Fatalf("attached event media names=%v, want %v", attachedNames, wantNames)
	}
	for i, want := range wantNames {
		if attachedNames[i] != want {
			t.Errorf("attachedNames[%d]=%q, want %q", i, attachedNames[i], want)
		}
	}
}

func fakeMP4Bytes(tag string) []byte {
	// Include a valid ISO BMFF ftyp header with NUL bytes so PutBlob detects video/mp4
	// and handleReadAttachment stages it as binary instead of inline UTF-8 text.
	header := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'}
	return append(header, []byte(tag)...)
}

func TestWorkerMCPReadAttachmentReturnsLatestRevision(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	st := newTestStore(t)
	ws := t.TempDir()
	saveColumns(t, ctx, st, []string{filepath.Dir(ws)}, []domain.Column{
		{ID: "qa", Label: "QA", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, Prompt: "Verify latest attachment lookup."},
		{ID: "done", Label: "Done", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	})

	// Seed three binary showcase.mp4 revisions across card.Media and two rework events
	// (including mixed casing on the newest revision).
	mp4V1 := fakeMP4Bytes("showcase-revision-1")
	mp4V2 := fakeMP4Bytes("showcase-revision-2-rework")
	mp4V3 := fakeMP4Bytes("showcase-revision-3-latest-rework")
	showcaseV1, err := st.PutBlob(ctx, "showcase.mp4", bytes.NewReader(mp4V1))
	if err != nil {
		t.Fatal(err)
	}
	showcaseV2, err := st.PutBlob(ctx, "showcase.mp4", bytes.NewReader(mp4V2))
	if err != nil {
		t.Fatal(err)
	}
	showcaseV3, err := st.PutBlob(ctx, "Showcase.MP4", bytes.NewReader(mp4V3))
	if err != nil {
		t.Fatal(err)
	}

	// Seed a canonical showcase followed by a newer legacy-suffixed showcase revision
	// in the same canonical lineage.
	chibiV1Bytes := fakeMP4Bytes("chibiten-v1-stale")
	chibiV2Bytes := fakeMP4Bytes("chibiten-v2-latest")
	chibiV1, err := st.PutBlob(ctx, "chibiten-v0.4.0-showcase.mp4", bytes.NewReader(chibiV1Bytes))
	if err != nil {
		t.Fatal(err)
	}
	chibiV2, err := st.PutBlob(ctx, "chibiten-v0.4.0-showcase_v2.mp4", bytes.NewReader(chibiV2Bytes))
	if err != nil {
		t.Fatal(err)
	}

	// Seed two revisions of a UTF-8 text deliverable across rework events.
	reportV1, err := st.PutBlob(ctx, "report.md", strings.NewReader("# Report\nRevision 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	reportV2, err := st.PutBlob(ctx, "report.md", strings.NewReader("# Report\nRevision 2\n"))
	if err != nil {
		t.Fatal(err)
	}

	// Prepare a local file matching reportV1 bytes to test reverting to an earlier revision.
	if err := os.WriteFile(filepath.Join(ws, "report.md"), []byte("# Report\nRevision 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	card, err := st.CreateCard(ctx, domain.CreateCard{
		Title:       "Duplicate attachment revision lookup",
		Description: "Verify task_attachment read returns newest revision by file_name.",
		Column:      "qa",
		Environment: &domain.Environment{Path: ws, Mode: domain.EnvModeFolder},
		Media:       []domain.MediaRef{showcaseV1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent(ctx, card.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "moved", Body: "Execute pass 1",
		Media: []domain.MediaRef{showcaseV2, chibiV1, reportV1},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent(ctx, card.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "rejected", Body: "QA pass 1 requested rework",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent(ctx, card.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "moved", Body: "Execute pass 2",
		Media: []domain.MediaRef{showcaseV3, chibiV2, reportV2},
	}); err != nil {
		t.Fatal(err)
	}

	readStagedFile := func(t *testing.T, text string) []byte {
		t.Helper()
		const marker = "at local path: "
		idx := strings.Index(text, marker)
		if idx < 0 {
			t.Fatalf("expected staged path in response, got: %s", text)
		}
		stagedPath := strings.TrimSpace(text[idx+len(marker):])
		data, err := os.ReadFile(stagedPath)
		if err != nil {
			t.Fatalf("read staged file %q: %v", stagedPath, err)
		}
		return data
	}

	fb := newFakeBackend(func(runCtx context.Context, spec backend.RunSpec, _ func(string, string)) backend.RunResult {
		client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "qa-worker", Version: "1.0.0"}, nil)
		sess, err := client.Connect(runCtx, &sdkmcp.StreamableClientTransport{
			Endpoint: spec.WorkerMCP.URL,
			HTTPClient: &http.Client{
				Transport: bearerRoundTripper{token: spec.WorkerMCP.BearerToken, base: http.DefaultTransport},
			},
		}, nil)
		if err != nil {
			return backend.RunResult{Err: err}
		}
		defer func() { _ = sess.Close() }()

		callRead := func(args map[string]any) string {
			args["action"] = "read"
			res, callErr := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
				Name:      "task_attachment",
				Arguments: args,
			})
			if callErr != nil || res.IsError {
				t.Errorf("task_attachment read %v failed: res=%+v err=%v", args, res, callErr)
				return ""
			}
			return res.Content[0].(*sdkmcp.TextContent).Text
		}

		// 0. task_read lists attachments newest-first so cold workers see latest revisions first.
		trRes, trErr := sess.CallTool(runCtx, &sdkmcp.CallToolParams{Name: "task_read", Arguments: map[string]any{}})
		if trErr != nil || trRes.IsError {
			t.Errorf("task_read failed: res=%+v err=%v", trRes, trErr)
		} else {
			var parsed struct {
				Attachments []domain.MediaRef `json:"attachments"`
			}
			if uErr := json.Unmarshal([]byte(trRes.Content[0].(*sdkmcp.TextContent).Text), &parsed); uErr != nil {
				t.Errorf("unmarshal task_read output: %v", uErr)
			} else {
				var showcaseOrder []string
				for _, a := range parsed.Attachments {
					if strings.EqualFold(a.FileName, "showcase.mp4") {
						showcaseOrder = append(showcaseOrder, a.BlobID)
					}
				}
				wantOrder := []string{showcaseV3.BlobID, showcaseV2.BlobID, showcaseV1.BlobID}
				if strings.Join(showcaseOrder, ",") != strings.Join(wantOrder, ",") {
					t.Errorf("task_read showcase attachment order = %v, want newest-first %v", showcaseOrder, wantOrder)
				}
			}
		}

		// 1. Lookup by file_name (case-insensitive) returns latest showcase.mp4 revision (v3).
		for _, queryName := range []string{"showcase.mp4", "SHOWCASE.MP4", "  showcase.mp4  "} {
			txt := callRead(map[string]any{"file_name": queryName})
			if !strings.Contains(txt, showcaseV3.BlobID) {
				t.Errorf("read(%q) = %q, want latest blob_id %s", queryName, txt, showcaseV3.BlobID)
			} else if got := readStagedFile(t, txt); !bytes.Equal(got, mp4V3) {
				t.Errorf("read(%q) bytes mismatch: got %q, want %q", queryName, got, mp4V3)
			}
		}

		// 2. Explicit blob_id lookup retrieves older revisions cleanly (and overrides file_name).
		txtV1 := callRead(map[string]any{"blob_id": showcaseV1.BlobID})
		if !strings.Contains(txtV1, showcaseV1.BlobID) {
			t.Errorf("read(blob_id=%s) = %q, want v1 blob_id", showcaseV1.BlobID, txtV1)
		} else if got := readStagedFile(t, txtV1); !bytes.Equal(got, mp4V1) {
			t.Errorf("read(blob_id=%s) bytes mismatch: got %q, want %q", showcaseV1.BlobID, got, mp4V1)
		}

		txtV2 := callRead(map[string]any{"blob_id": showcaseV2.BlobID, "file_name": "showcase.mp4"})
		if !strings.Contains(txtV2, showcaseV2.BlobID) {
			t.Errorf("read(blob_id=%s, file_name=showcase.mp4) = %q, want v2 blob_id", showcaseV2.BlobID, txtV2)
		} else if got := readStagedFile(t, txtV2); !bytes.Equal(got, mp4V2) {
			t.Errorf("read(blob_id=%s) bytes mismatch: got %q, want %q", showcaseV2.BlobID, got, mp4V2)
		}

		// Unknown explicit blob_id must fail closed instead of falling back to file_name.
		missRes, missErr := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "read", "blob_id": "nonexistent.mp4", "file_name": "showcase.mp4"},
		})
		if missErr != nil || !missRes.IsError {
			t.Errorf("expected error for unknown explicit blob_id, got res=%+v err=%v", missRes, missErr)
		}

		// 3. Canonical showcase lookup returns newer suffixed revision in the same lineage,
		// while explicit blob_id still fetches the older canonical blob.
		txtChibiLatest := callRead(map[string]any{"file_name": "chibiten-v0.4.0-showcase.mp4"})
		if !strings.Contains(txtChibiLatest, chibiV2.BlobID) {
			t.Errorf("read(chibiten-v0.4.0-showcase.mp4) = %q, want latest lineage blob_id %s", txtChibiLatest, chibiV2.BlobID)
		} else if got := readStagedFile(t, txtChibiLatest); !bytes.Equal(got, chibiV2Bytes) {
			t.Errorf("read(chibiten-v0.4.0-showcase.mp4) bytes mismatch: got %q, want %q", got, chibiV2Bytes)
		}
		txtChibiOld := callRead(map[string]any{"blob_id": chibiV1.BlobID})
		if !strings.Contains(txtChibiOld, chibiV1.BlobID) {
			t.Errorf("read(blob_id=%s) = %q, want older chibiV1 blob_id", chibiV1.BlobID, txtChibiOld)
		}

		// 4. Inline text deliverable returns newest revision (v2), explicit blob_id returns v1,
		// and re-attaching v1 bytes promotes v1 back to the latest revision (and deduplicates repeat attach).
		if txt := callRead(map[string]any{"file_name": "report.md"}); !strings.Contains(txt, "Revision 2") {
			t.Errorf("read(report.md) = %q, want Revision 2", txt)
		}
		if txt := callRead(map[string]any{"blob_id": reportV1.BlobID}); !strings.Contains(txt, "Revision 1") {
			t.Errorf("read(blob_id=%s) = %q, want Revision 1", reportV1.BlobID, txt)
		}
		attRes, attErr := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "attach", "path": "report.md"},
		})
		if attErr != nil || attRes.IsError {
			t.Errorf("re-attach reverted report.md failed: res=%+v err=%v", attRes, attErr)
		}
		dupRes, dupErr := sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_attachment",
			Arguments: map[string]any{"action": "attach", "path": "report.md"},
		})
		if dupErr != nil || dupRes.IsError || !strings.Contains(dupRes.Content[0].(*sdkmcp.TextContent).Text, "already attached") {
			t.Errorf("expected repeat attach of reverted report.md to deduplicate, got res=%+v err=%v", dupRes, dupErr)
		}
		if txt := callRead(map[string]any{"file_name": "report.md"}); !strings.Contains(txt, "Revision 1") {
			t.Errorf("read(report.md) after revert attach = %q, want Revision 1", txt)
		}
		if txt := callRead(map[string]any{"blob_id": reportV2.BlobID}); !strings.Contains(txt, "Revision 2") {
			t.Errorf("read(blob_id=%s) after revert attach = %q, want Revision 2", reportV2.BlobID, txt)
		}

		_, _ = sess.CallTool(runCtx, &sdkmcp.CallToolParams{
			Name:      "task_finish",
			Arguments: map[string]any{"outcome": "advance", "summary": "Verified latest attachment revision resolution."},
		})
		return backend.RunResult{}
	})

	wtMgr, err := localbe.NewWorktreeManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	orch, err := runtime.New(runtime.Config{
		Repo: st, Backend: fb, Workspace: wtMgr,
		LeaderLockPath: filepath.Join(t.TempDir(), "leader.lock"),
		TickInterval:   20 * time.Millisecond,
	})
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
		c, err := st.GetCard(ctx, card.ID)
		return err == nil && c.Column == "done"
	}, "card advances after verifying attachment revision lookup")
}

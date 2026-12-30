// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/backend"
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

// SPDX-License-Identifier: Apache-2.0

package local_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	"github.com/danicat/tabby/internal/store/local"
)

func customColumns() []domain.Column {
	return []domain.Column{
		{ID: "intake", Label: "Intake", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "queued", Label: "Queued", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, RequiresApproval: true},
		{ID: "forge", Label: "Forge", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, RequireDiff: true, MaxRetries: 2, RejectTo: "queued"},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	}
}

func newTestStore(t *testing.T) (*local.Store, string, string) {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "tabby-data")
	settingsPath := filepath.Join(root, "plugin-data", "settings.json")
	s, err := local.New(dataDir, settingsPath)
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	return s, dataDir, settingsPath
}

func TestFlatLayoutDefaultBoardAndSettings(t *testing.T) {
	s, dataDir, settingsPath := newTestStore(t)
	ctx := context.Background()

	// Default board auto-initialized flat under dataDir/board.yaml.
	b, err := s.GetBoard(ctx)
	if err != nil || b.Revision != 1 || len(b.Columns) != len(domain.DefaultColumns()) {
		t.Fatalf("default board mismatch: %+v err=%v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "board.yaml")); err != nil {
		t.Fatalf("expected flat board.yaml: %v", err)
	}

	// Host-local settings stored separately from board dataDir.
	got, err := s.GetSettings(ctx)
	if err != nil || got.Theme != "system" {
		t.Fatalf("default settings: %+v err=%v", got, err)
	}
	if err := s.SaveSettings(ctx, domain.Settings{Theme: "dark"}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if _, err := os.Stat(settingsPath); err != nil {
		t.Fatalf("expected settings at %s: %v", settingsPath, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("settings leaked into dataDir")
	}
	if got, err = s.GetSettings(ctx); err != nil || got.Theme != "dark" {
		t.Fatalf("loaded settings mismatch: %+v err=%v", got, err)
	}
	if !got.IsMiniAppsEnabled() || !got.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatalf("expected mini-apps enabled by default on upgraded settings, got %+v", got.MiniApps)
	}

	// Legacy settings.json without mini_apps field upgrades cleanly with defaults enabled.
	if err := os.WriteFile(settingsPath, []byte(`{"theme":"light"}`+"\n"), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}
	upgraded, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings legacy: %v", err)
	}
	if upgraded.Theme != "light" || !upgraded.IsMiniAppsEnabled() || !upgraded.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatalf("legacy settings did not default mini_apps to enabled: %+v", upgraded)
	}

	// Persisting explicit mini_apps toggles round-trips cleanly.
	disabled := false
	if err := s.SaveSettings(ctx, domain.Settings{
		Theme: "dark",
		MiniApps: &domain.MiniAppsSettings{
			Enabled: &disabled,
			Apps:    map[string]bool{domain.MiniAppPlan: false},
		},
	}); err != nil {
		t.Fatalf("SaveSettings mini_apps: %v", err)
	}
	reloaded, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings reloaded: %v", err)
	}
	if reloaded.IsMiniAppsEnabled() || reloaded.IsMiniAppEnabled(domain.MiniAppPlan) {
		t.Fatalf("expected persisted disabled mini_apps, got %+v", reloaded.MiniApps)
	}
}

func TestBoardRevisionConflictAndNonEmptyColumnGuard(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()

	b, err := s.SaveBoard(ctx, domain.Board{
		Columns:      customColumns(),
		DefaultModel: "gemini-4-neon",
	})
	if err != nil || b.Revision != 2 || b.DefaultModel != "gemini-4-neon" {
		t.Fatalf("SaveBoard: %+v err=%v", b, err)
	}

	// Optimistic concurrency conflict on stale revision.
	stale := b
	stale.DefaultModel = "other"
	if _, err := s.SaveBoard(ctx, stale); err != nil {
		t.Fatalf("SaveBoard update: %v", err)
	}
	if _, err := s.SaveBoard(ctx, stale); !errors.Is(err, store.ErrRevisionConflict) {
		t.Fatalf("expected ErrRevisionConflict, got %v", err)
	}

	// Cannot drop a column that still holds a card.
	c, err := s.CreateCard(ctx, domain.CreateCard{Title: "First"})
	if err != nil || c.ID != "T-0001" || c.Column != "intake" {
		t.Fatalf("CreateCard: %+v err=%v", c, err)
	}
	cur, _ := s.GetBoard(ctx)
	cur.Columns = cur.Columns[1:]
	if _, err := s.SaveBoard(ctx, cur); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected error removing non-empty column, got %v", err)
	}
}

func TestCardLifecycleApprovalGuardrailDeleteAndClearColumn(t *testing.T) {
	s, dataDir, _ := newTestStore(t)
	ctx := context.Background()
	wsRoot := t.TempDir()
	_, err := s.SaveBoard(ctx, domain.Board{Columns: customColumns(), WorkspaceRoots: []string{wsRoot}})
	if err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	c1, err := s.CreateCard(ctx, domain.CreateCard{
		Title:       "Task 1",
		Description: "- [ ] step 1",
		Environment: &domain.Environment{Path: filepath.Join(wsRoot, "tabby"), Mode: domain.EnvModeWorktree},
		Tags:        []string{"project:tabby", "spike", "spike"},
		Author:      domain.AuthorHuman,
	})
	if err != nil || c1.ID != "T-0001" || len(c1.Tags) != 2 {
		t.Fatalf("CreateCard 1: %+v err=%v", c1, err)
	}
	c2, err := s.CreateCard(ctx, domain.CreateCard{Title: "Task 2", Tags: []string{"shower-thought"}})
	if err != nil || c2.ID != "T-0002" {
		t.Fatalf("CreateCard 2: %+v err=%v", c2, err)
	}

	// Verify flat card files.
	mdPath := filepath.Join(dataDir, "cards", c1.ID+".md")
	rawMD, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("read card md: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "cards", c1.ID+".events.jsonl")); err != nil {
		t.Fatalf("expected events.jsonl: %v", err)
	}

	// ReorderColumn + ListCards filtering by column, tag, query, limit/offset.
	if err := s.ReorderColumn(ctx, "intake", []string{c2.ID, c1.ID}); err != nil {
		t.Fatalf("ReorderColumn: %v", err)
	}
	all, err := s.ListCards(ctx, domain.CardFilter{Column: "intake"})
	if err != nil || len(all) != 2 || all[0].ID != c2.ID || all[1].ID != c1.ID {
		t.Fatalf("unexpected order: %+v err=%v", all, err)
	}
	byTag, err := s.ListCards(ctx, domain.CardFilter{Tag: "SPIKE"})
	if err != nil || len(byTag) != 1 || byTag[0].ID != c1.ID {
		t.Fatalf("tag filter mismatch: %+v err=%v", byTag, err)
	}
	byQuery, err := s.ListCards(ctx, domain.CardFilter{Query: "step 1"})
	if err != nil || len(byQuery) != 1 || byQuery[0].ID != c1.ID {
		t.Fatalf("query filter mismatch: %+v err=%v", byQuery, err)
	}
	paged, err := s.ListCards(ctx, domain.CardFilter{Limit: 1, Offset: 1})
	if err != nil || len(paged) != 1 || paged[0].ID != c1.ID {
		t.Fatalf("paged filter mismatch: %+v err=%v", paged, err)
	}

	// BaseRevision optimistic concurrency on UpdateCard.
	rev1 := c1.Revision
	newTitle := "Task 1 Edited"
	c1Up, err := s.UpdateCard(ctx, domain.UpdateCard{ID: c1.ID, BaseRevision: &rev1, Title: &newTitle})
	if err != nil || c1Up.Title != newTitle {
		t.Fatalf("UpdateCard: %+v err=%v", c1Up, err)
	}
	staleTitle := "Stale"
	if _, err := s.UpdateCard(ctx, domain.UpdateCard{ID: c1.ID, BaseRevision: &rev1, Title: &staleTitle}); !errors.Is(err, store.ErrRevisionConflict) {
		t.Fatalf("expected ErrRevisionConflict, got %v", err)
	}

	// RequiresApproval guardrail: AuthorAgent blocked without Approved=true; AuthorHuman passes immediately!
	if _, err := s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c1.ID}, ToColumn: "queued", Author: domain.AuthorAgent}); !errors.Is(err, store.ErrApprovalRequired) {
		t.Fatalf("expected ErrApprovalRequired for agent move, got %v", err)
	}
	if _, err := s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c1.ID}, ToColumn: "queued", Author: domain.AuthorHuman}); err != nil {
		t.Fatalf("expected human move to pass RequiresApproval immediately, got %v", err)
	}
	if _, err := s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c2.ID}, ToColumn: "queued", Author: domain.AuthorAgent, Approved: true}); err != nil {
		t.Fatalf("expected approved agent move to succeed, got %v", err)
	}

	// DeleteCard works in ANY column (not just first column).
	if err := s.DeleteCard(ctx, c2.ID); err != nil {
		t.Fatalf("DeleteCard from queued column: %v", err)
	}
	if _, err := s.GetCard(ctx, c2.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}

	// ClearColumn only allowed on MarksDone columns, deletes non-leased cards, skips leased ones.
	if _, err := s.ClearColumn(ctx, "queued"); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ClearColumn rejected on non-done column, got %v", err)
	}
	_, _ = s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c1.ID}, ToColumn: "shipped"})
	c3, _ := s.CreateCard(ctx, domain.CreateCard{Title: "Leased Done", Column: "shipped"})
	_, err = s.ClaimCard(ctx, c3.ID, domain.RunLease{
		RunID: "run-keep", ColumnID: "shipped", Backend: "local", ExpiresAt: time.Now().UTC().Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("ClaimCard: %v", err)
	}
	n, err := s.ClearColumn(ctx, "shipped")
	if err != nil || n != 1 {
		t.Fatalf("expected ClearColumn to delete 1 non-leased card, got n=%d err=%v", n, err)
	}
	if _, err := s.GetCard(ctx, c1.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected c1 deleted by ClearColumn, got %v", err)
	}
	if _, err := s.GetCard(ctx, c3.ID); err != nil {
		t.Fatalf("expected leased card c3 preserved by ClearColumn, got %v", err)
	}

	// CRLF frontmatter tolerance.
	crlfMD := strings.ReplaceAll(string(rawMD), "\n", "\r\n")
	if err := os.WriteFile(filepath.Join(dataDir, "cards", c3.ID+".md"), []byte(crlfMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if crlfCard, err := s.GetCard(ctx, c3.ID); err != nil || crlfCard.Description != "- [ ] step 1" {
		t.Fatalf("CRLF card parse failed: %+v err=%v", crlfCard, err)
	}
}

func TestParallelClaimLeaseSetBackendRunIDAndGuards(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	_, _ = s.SaveBoard(ctx, domain.Board{Columns: customColumns()})
	card, err := s.CreateCard(ctx, domain.CreateCard{Title: "Contended", Column: "forge"})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	const workers = 16
	var (
		wg       sync.WaitGroup
		winners  atomic.Int32
		winnerID atomic.Value
	)
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			runID := fmt.Sprintf("run-%02d", idx)
			_, err := s.ClaimCard(ctx, card.ID, domain.RunLease{
				RunID: runID, ColumnID: "forge", Backend: "local", ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
			})
			if err == nil {
				winners.Add(1)
				winnerID.Store(runID)
			} else if !errors.Is(err, store.ErrLeaseActive) {
				t.Errorf("unexpected ClaimCard error: %v", err)
			}
		}(i)
	}
	wg.Wait()

	if winners.Load() != 1 {
		t.Fatalf("expected 1 ClaimCard winner, got %d", winners.Load())
	}
	win := winnerID.Load().(string)

	// SetLeaseBackendRunID persists backend run ID without bumping revision.
	revBefore, _ := s.Revision(ctx)
	if err := s.SetLeaseBackendRunID(ctx, card.ID, "wrong-lease", "b-1"); !errors.Is(err, store.ErrLeaseMismatch) {
		t.Fatalf("expected ErrLeaseMismatch, got %v", err)
	}
	if err := s.SetLeaseBackendRunID(ctx, card.ID, win, "backend-42"); err != nil {
		t.Fatalf("SetLeaseBackendRunID: %v", err)
	}
	if revAfter, _ := s.Revision(ctx); revAfter != revBefore {
		t.Fatalf("SetLeaseBackendRunID must not bump revision: %d -> %d", revBefore, revAfter)
	}
	got, _ := s.GetCard(ctx, card.ID)
	if got.ActiveRun == nil || got.ActiveRun.BackendRunID != "backend-42" {
		t.Fatalf("expected BackendRunID=backend-42, got %+v", got.ActiveRun)
	}

	// Active lease blocks DeleteCard, UpdateCard, and MoveCards without OverrideLease.
	if err := s.DeleteCard(ctx, card.ID); !errors.Is(err, store.ErrLeaseActive) {
		t.Fatalf("expected ErrLeaseActive on DeleteCard, got %v", err)
	}
	newTitle := "Blocked"
	if _, err := s.UpdateCard(ctx, domain.UpdateCard{ID: card.ID, Title: &newTitle}); !errors.Is(err, store.ErrLeaseActive) {
		t.Fatalf("expected ErrLeaseActive on UpdateCard, got %v", err)
	}
	if _, err := s.ReleaseClaim(ctx, card.ID, "wrong-run"); !errors.Is(err, store.ErrLeaseMismatch) {
		t.Fatalf("expected ErrLeaseMismatch on ReleaseClaim, got %v", err)
	}

	// Human override move succeeds and clears lease.
	if _, err := s.MoveCards(ctx, domain.MoveCards{
		CardIDs: []string{card.ID}, ToColumn: "intake", OverrideLease: true, Author: domain.AuthorHuman,
	}); err != nil {
		t.Fatalf("human override move: %v", err)
	}
	after, _ := s.GetCard(ctx, card.ID)
	if after.ActiveRun != nil {
		t.Fatal("expected lease cleared after override move")
	}
}

func TestBlobsMagicBytesRangeStreamingAndTraversal(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()

	// Images
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("0123456789abcdef")...)
	pngRef, err := s.PutBlob(ctx, "Bug Shot 1.PNG", bytes.NewReader(pngBytes))
	if err != nil || pngRef.Kind != domain.MediaImage || pngRef.MimeType != "image/png" || pngRef.FileName != "Bug-Shot-1.png" {
		t.Fatalf("PutBlob PNG: %+v err=%v", pngRef, err)
	}
	if st, err := s.StatBlob(ctx, pngRef.BlobID); err != nil || st.SizeBytes != int64(len(pngBytes)) {
		t.Fatalf("StatBlob PNG: %+v err=%v", st, err)
	}

	// Videos (MP4 + MOV)
	mp4Bytes := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, bytes.Repeat([]byte("V"), 64)...)
	mp4Ref, err := s.PutBlob(ctx, "demo.mp4", bytes.NewReader(mp4Bytes))
	if err != nil || mp4Ref.Kind != domain.MediaVideo || mp4Ref.MimeType != "video/mp4" {
		t.Fatalf("PutBlob MP4: %+v err=%v", mp4Ref, err)
	}
	rc, mimeType, err := s.OpenBlob(ctx, mp4Ref.BlobID)
	if err != nil || mimeType != "video/mp4" {
		t.Fatalf("OpenBlob MP4: mime=%q err=%v", mimeType, err)
	}
	defer func() { _ = rc.Close() }()
	if _, err := rc.Seek(4, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	chunk := make([]byte, 8)
	if _, err := io.ReadFull(rc, chunk); err != nil || string(chunk) != "ftypisom" {
		t.Fatalf("range read got %q err=%v", string(chunk), err)
	}

	movBytes := append([]byte{0x00, 0x00, 0x00, 0x14, 'f', 't', 'y', 'p', 'q', 't', ' ', ' '}, []byte("quicktime")...)
	movRef, err := s.PutBlob(ctx, "clip.mov", bytes.NewReader(movBytes))
	if err != nil || movRef.Kind != domain.MediaVideo || movRef.MimeType != "video/quicktime" || movRef.FileName != "clip.mov" {
		t.Fatalf("PutBlob MOV: %+v err=%v", movRef, err)
	}

	// Audio (MP3 ID3, MP3 frame sync, WAV, OGG, FLAC, M4A, AAC)
	for _, tc := range []struct {
		name     string
		data     []byte
		wantName string
		wantMime string
	}{
		{"voice.mp3", append([]byte("ID3\x03\x00"), []byte("audio")...), "voice.mp3", "audio/mpeg"},
		{"sync.mp3", []byte{0xff, 0xfb, 0x90, 0x64, 0x00, 0x00}, "sync.mp3", "audio/mpeg"},
		{"sound.wav", append([]byte("RIFF\x24\x00\x00\x00WAVE"), []byte("fmt ")...), "sound.wav", "audio/wav"},
		{"note.ogg", append([]byte("OggS"), []byte("vorbis")...), "note.ogg", "audio/ogg"},
		{"lossless.flac", append([]byte("fLaC"), []byte("streaminfo")...), "lossless.flac", "audio/flac"},
		{"memo.m4a", append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'M', '4', 'A', ' '}, []byte("aac")...), "memo.m4a", "audio/mp4"},
		{"track.aac", []byte{0xff, 0xf1, 0x50, 0x80, 0x01, 0xff}, "track.aac", "audio/aac"},
	} {
		ref, err := s.PutBlob(ctx, tc.name, bytes.NewReader(tc.data))
		if err != nil || ref.Kind != domain.MediaAudio || ref.MimeType != tc.wantMime || ref.FileName != tc.wantName {
			t.Fatalf("PutBlob audio %s: got %+v err=%v (want kind=audio mime=%s name=%s)", tc.name, ref, err, tc.wantMime, tc.wantName)
		}
	}

	// Generic files (PDF, HTML, Markdown, RAR, JSON, SVG, unsafe/missing extension)
	for _, tc := range []struct {
		name     string
		data     []byte
		wantName string
		wantMime string // empty means any non-empty MIME accepted
	}{
		{"report.pdf", []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj\n"), "report.pdf", "application/pdf"},
		{"page.html", []byte(`<!DOCTYPE html><html><script>alert(1)</script></html>`), "page.html", "text/html"},
		{"notes.md", []byte("# Meeting Notes\n\n- Ship attachments\n"), "notes.md", ""},
		{"archive.rar", append([]byte("Rar!\x1a\x07\x00"), []byte("payload")...), "archive.rar", ""},
		{"config.json", []byte(`{"enabled":true}`), "config.json", "application/json"},
		{"icon.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "icon.svg", ""},
		{"Makefile", []byte("all:\n\tgo test ./...\n"), "Makefile.bin", ""},
		{"weird.bad!ext", []byte("binary"), "weird.bin", ""},
	} {
		ref, err := s.PutBlob(ctx, tc.name, bytes.NewReader(tc.data))
		if err != nil {
			t.Fatalf("PutBlob file %s: unexpected err=%v", tc.name, err)
		}
		if ref.Kind != domain.MediaFile || ref.FileName != tc.wantName || ref.MimeType == "" {
			t.Fatalf("PutBlob file %s: got %+v (want kind=file name=%s)", tc.name, ref, tc.wantName)
		}
		if tc.wantMime != "" && ref.MimeType != tc.wantMime {
			t.Fatalf("PutBlob file %s: mime=%q want %q", tc.name, ref.MimeType, tc.wantMime)
		}
		if strings.HasSuffix(ref.BlobID, ".json") {
			t.Fatalf("PutBlob file %s: blob ID %q must not end in .json", tc.name, ref.BlobID)
		}
		// Verify round-trip read via OpenBlob works for every file type (including .json).
		f, gotMime, err := s.OpenBlob(ctx, ref.BlobID)
		if err != nil {
			t.Fatalf("OpenBlob file %s (%s): %v", tc.name, ref.BlobID, err)
		}
		gotBytes, readErr := io.ReadAll(f)
		_ = f.Close()
		if readErr != nil || !bytes.Equal(gotBytes, tc.data) || gotMime != ref.MimeType {
			t.Fatalf("OpenBlob roundtrip %s: len=%d mime=%q err=%v", tc.name, len(gotBytes), gotMime, readErr)
		}
	}

	// Empty payload fails fast; large payloads (>25 MiB) stream cleanly without artificial caps.
	if _, err := s.PutBlob(ctx, "empty.txt", bytes.NewReader(nil)); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty.txt, got %v", err)
	}
	bigPayload := io.MultiReader(
		bytes.NewReader([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}),
		io.LimitReader(zeroReader{}, 26<<20),
	)
	bigRef, err := s.PutBlob(ctx, "large-selfie.png", bigPayload)
	if err != nil {
		t.Fatalf("expected >25 MiB blob to stream cleanly, got %v", err)
	}
	if bigRef.Kind != domain.MediaImage || bigRef.SizeBytes != (26<<20)+8 {
		t.Fatalf("unexpected large blob ref: %+v", bigRef)
	}

	// Traversal and sidecar metadata protection
	if _, err := s.StatBlob(ctx, pngRef.BlobID+".json"); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected sidecar .json blob ID rejection, got %v", err)
	}
	if _, err := s.StatBlob(ctx, "../board.yaml"); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected blob traversal rejection, got %v", err)
	}
	if _, err := s.GetCard(ctx, "../../etc/passwd"); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected card traversal rejection, got %v", err)
	}
}

func TestWorkspacesDiscoveryAndConfinement(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()

	rootA := filepath.Join(t.TempDir(), "projects")
	rootB := filepath.Join(t.TempDir(), "extra")
	outside := filepath.Join(t.TempDir(), "outside-secret")
	for _, d := range []string{
		filepath.Join(rootA, "zeta", ".git"),
		filepath.Join(rootA, "alpha", ".git"),
		filepath.Join(rootA, "not-a-repo"),
		filepath.Join(rootA, ".hidden-repo", ".git"),
		filepath.Join(rootB, "beta"),
		outside,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// .git file (worktree/submodule style) in beta.
	if err := os.WriteFile(filepath.Join(rootB, "beta", ".git"), []byte("gitdir: ../.git/worktrees/beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink inside rootA pointing to beta (duplicate) and symlink pointing outside (escape).
	if err := os.Symlink(filepath.Join(rootB, "beta"), filepath.Join(rootA, "beta-link")); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(rootA, "escape-link")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}

	b, _ := s.GetBoard(ctx)
	b.WorkspaceRoots = []string{rootA, rootB, filepath.Join(t.TempDir(), "nonexistent")}
	if _, err := s.SaveBoard(ctx, b); err != nil {
		t.Fatalf("SaveBoard roots: %v", err)
	}

	found, err := s.DiscoverWorkspaces(ctx)
	if err != nil {
		t.Fatalf("DiscoverWorkspaces: %v", err)
	}
	if len(found) != 3 || found[0].Name != "alpha" || found[1].Name != "beta" || found[2].Name != "zeta" {
		t.Fatalf("expected sorted deduplicated [alpha beta zeta], got %+v", found)
	}

	// IsWorkspaceAllowed checks confinement and symlink escape against configured roots.
	if !domain.IsWorkspaceAllowed(filepath.Join(rootA, "alpha"), b.WorkspaceRoots) {
		t.Fatal("expected alpha inside rootA to be allowed")
	}
	if domain.IsWorkspaceAllowed(outside, b.WorkspaceRoots) {
		t.Fatal("expected outside path to be rejected")
	}
	if domain.IsWorkspaceAllowed(escapeLink, b.WorkspaceRoots) {
		t.Fatal("expected symlink escape outside roots to be rejected")
	}
	if domain.IsWorkspaceAllowed(outside, nil) {
		t.Fatal("expected local path rejected (fail-closed) when workspace_roots is empty")
	}

	// CreateCard enforces IsWorkspaceAllowed against board WorkspaceRoots.
	if _, err := s.CreateCard(ctx, domain.CreateCard{Title: "Bad WS", Environment: &domain.Environment{Path: escapeLink, Mode: domain.EnvModeWorktree}}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected CreateCard to reject escaped workspace, got %v", err)
	}
	if _, err := s.CreateCard(ctx, domain.CreateCard{Title: "Good WS", Environment: &domain.Environment{Path: filepath.Join(rootA, "alpha"), Mode: domain.EnvModeWorktree}}); err != nil {
		t.Fatalf("expected CreateCard to accept workspace inside roots, got %v", err)
	}
}

func TestBouncesEscalationAndAppendEvent(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	_, _ = s.SaveBoard(ctx, domain.Board{Columns: customColumns()})

	c, _ := s.CreateCard(ctx, domain.CreateCard{Title: "C1", Column: "forge"})

	// Agent bounce increments Bounces; human bounce does not.
	if _, err := s.MoveCards(ctx, domain.MoveCards{
		CardIDs: []string{c.ID}, ToColumn: "queued", Approved: true, Author: domain.AuthorAgent, Reason: "gate failed",
	}); err != nil {
		t.Fatalf("agent bounce: %v", err)
	}
	_, _ = s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c.ID}, ToColumn: "forge", Author: domain.AuthorHuman})
	_, _ = s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c.ID}, ToColumn: "queued", Author: domain.AuthorHuman})

	got, err := s.GetCard(ctx, c.ID)
	if err != nil || got.Bounces != 1 {
		t.Fatalf("expected 1 agent bounce, got %d err=%v", got.Bounces, err)
	}

	// AppendEvent escalated sets Escalated=true; human comment clears it.
	revBefore, _ := s.Revision(ctx)
	_, err = s.AppendEvent(ctx, c.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "escalated", FromCol: "queued", Body: "needs input",
		FactStrip: &domain.FactStrip{HeadSHA: "deadbeef", DiffStat: "1 file changed"},
	})
	if err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}
	if revAfter, _ := s.Revision(ctx); revAfter != revBefore+1 {
		t.Fatalf("expected revision bump %d -> %d, got %d", revBefore, revBefore+1, revAfter)
	}
	got, _ = s.GetCard(ctx, c.ID)
	if !got.Escalated {
		t.Fatal("expected Escalated=true after escalated event")
	}
	_, _ = s.AppendEvent(ctx, c.ID, domain.Event{Author: domain.AuthorHuman, Kind: "commented", Body: "fixed"})
	got, _ = s.GetCard(ctx, c.ID)
	if got.Escalated {
		t.Fatal("expected Escalated=false after human comment")
	}
}

func TestWorkflowsDefaultsSaveDeleteAndRevisionBump(t *testing.T) {
	s, dataDir, _ := newTestStore(t)
	ctx := context.Background()

	// Before workflows.yaml exists, ListWorkflows returns the 6 defaults in pipeline order.
	defs, err := s.ListWorkflows(ctx)
	if err != nil {
		t.Fatalf("ListWorkflows defaults: %v", err)
	}
	if len(defs) != 6 || defs[0].Name != "backlog" || defs[5].Name != "done" {
		t.Fatalf("unexpected default workflows: %+v", defs)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "workflows.yaml")); !os.IsNotExist(err) {
		t.Fatal("ListWorkflows should not create workflows.yaml on read")
	}

	// Deleting a default workflow before workflows.yaml exists must persist the remaining defaults so deletion sticks.
	rev0, _ := s.Revision(ctx)
	if err := s.DeleteWorkflow(ctx, "done"); err != nil {
		t.Fatalf("DeleteWorkflow(done): %v", err)
	}
	rev1, _ := s.Revision(ctx)
	if rev1 != rev0+1 {
		t.Fatalf("DeleteWorkflow should bump board revision: %d -> %d", rev0, rev1)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "workflows.yaml")); err != nil {
		t.Fatalf("expected workflows.yaml written on delete: %v", err)
	}
	afterDel, err := s.ListWorkflows(ctx)
	if err != nil || len(afterDel) != 5 {
		t.Fatalf("expected 5 remaining defaults after delete, got %d err=%v", len(afterDel), err)
	}
	for _, w := range afterDel {
		if w.Name == "done" {
			t.Fatal("deleted default workflow reappeared")
		}
	}

	// SaveWorkflow creates a custom workflow, updates an existing one, and bumps revision each time.
	saved, err := s.SaveWorkflow(ctx, domain.Workflow{
		Name:  " Security-Audit ",
		Title: "Security Audit",
		Body:  "1. Check auth and secrets.",
	})
	if err != nil || saved.Name != "security-audit" || saved.Title != "Security Audit" || saved.UpdatedAt.IsZero() {
		t.Fatalf("SaveWorkflow custom: %+v err=%v", saved, err)
	}
	rev2, _ := s.Revision(ctx)
	if rev2 != rev1+1 {
		t.Fatalf("SaveWorkflow should bump board revision: %d -> %d", rev1, rev2)
	}

	// Updating body without title preserves existing title.
	updated, err := s.SaveWorkflow(ctx, domain.Workflow{
		Name: "security-audit",
		Body: "1. Check auth, secrets, and dependencies.",
	})
	if err != nil || updated.Title != "Security Audit" || !strings.Contains(updated.Body, "dependencies") {
		t.Fatalf("SaveWorkflow update: %+v err=%v", updated, err)
	}

	// Validation & not-found errors fail fast.
	if _, err := s.SaveWorkflow(ctx, domain.Workflow{Name: "bad name!", Body: "x"}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on bad name, got %v", err)
	}
	if _, err := s.SaveWorkflow(ctx, domain.Workflow{Name: "ok_name", Body: "   "}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on empty body, got %v", err)
	}
	if err := s.DeleteWorkflow(ctx, "does_not_exist"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on unknown delete, got %v", err)
	}
}

func TestTagsEmptySaveUpdateDeleteAndNoCardMutation(t *testing.T) {
	s, dataDir, _ := newTestStore(t)
	ctx := context.Background()

	// Before tags.yaml exists, ListTags returns DefaultTags and does not create tags.yaml.
	initial, err := s.ListTags(ctx)
	if err != nil {
		t.Fatalf("ListTags initial: %v", err)
	}
	if len(initial) != len(domain.DefaultTags()) {
		t.Fatalf("expected %d default tags, got %d (%#v)", len(domain.DefaultTags()), len(initial), initial)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "tags.yaml")); !os.IsNotExist(err) {
		t.Fatal("ListTags should not create tags.yaml on read")
	}

	// Cards remain 100% free-form even with no tag definitions in tags.yaml.
	card, err := s.CreateCard(ctx, domain.CreateCard{
		Title: "Freeform tagged card",
		Tags:  []string{"zeta/tag", "unregistered:label"},
	})
	if err != nil || len(card.Tags) != 2 {
		t.Fatalf("CreateCard freeform tags: %+v err=%v", card, err)
	}

	// SaveTag normalizes name and hex colors, trims description, preserves skip_git_gates, bumps board revision, and sorts alphabetically.
	rev0, _ := s.Revision(ctx)
	savedZ, err := s.SaveTag(ctx, domain.TagDef{
		Name:         "  Zeta/Tag ",
		Color:        "#AABBCC",
		Background:   "#112233",
		Description:  "  Custom label  ",
		SkipGitGates: true,
	})
	if err != nil {
		t.Fatalf("SaveTag zeta: %v", err)
	}
	if savedZ.Name != "Zeta/Tag" || savedZ.Color != "#aabbcc" || savedZ.Background != "#112233" || savedZ.Description != "Custom label" || !savedZ.SkipGitGates || savedZ.UpdatedAt.IsZero() {
		t.Fatalf("unexpected saved tag: %+v", savedZ)
	}
	rev1, _ := s.Revision(ctx)
	if rev1 != rev0+1 {
		t.Fatalf("SaveTag should bump board revision: %d -> %d", rev0, rev1)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "tags.yaml")); err != nil {
		t.Fatalf("expected tags.yaml created: %v", err)
	}

	if _, err := s.SaveTag(ctx, domain.TagDef{Name: "alpha:one", Color: "#000000"}); err != nil {
		t.Fatalf("SaveTag alpha: %v", err)
	}
	defaultCount := len(domain.DefaultTags())
	list, err := s.ListTags(ctx)
	if err != nil || len(list) != defaultCount+2 || list[0].Name != "alpha:one" || list[len(list)-1].Name != "Zeta/Tag" || !list[len(list)-1].SkipGitGates {
		t.Fatalf("expected alphabetically sorted tags with SkipGitGates persisted, got %+v err=%v", list, err)
	}

	// Updating an existing tag replaces its fields (including clearing optional colors/description/skip_git_gates).
	updated, err := s.SaveTag(ctx, domain.TagDef{Name: "zeta/tag", Description: "Updated"})
	if err != nil || updated.Color != "" || updated.Background != "" || updated.Description != "Updated" || updated.SkipGitGates {
		t.Fatalf("SaveTag update mismatch: %+v err=%v", updated, err)
	}

	// Long multi-paragraph descriptions (mini-prompts) are saved without length caps.
	longDesc := strings.Repeat("Spikes reduce uncertainty. ", 40) + "\n\nInclude tradeoffs and mockups."
	updatedLong, err := s.SaveTag(ctx, domain.TagDef{Name: "zeta/tag", Description: longDesc})
	if err != nil || updatedLong.Description != longDesc {
		t.Fatalf("SaveTag long description mismatch: got=%q err=%v", updatedLong.Description, err)
	}

	// Validation errors fail fast without bumping board revision.
	revBeforeErr, _ := s.Revision(ctx)
	if _, err := s.SaveTag(ctx, domain.TagDef{Name: "bad\nline"}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on bad tag name, got %v", err)
	}
	if _, err := s.SaveTag(ctx, domain.TagDef{Name: "ok", Color: "#xyz"}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on bad color, got %v", err)
	}
	if err := s.DeleteTag(ctx, "missing-tag"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on unknown tag delete, got %v", err)
	}
	if revAfterErr, _ := s.Revision(ctx); revAfterErr != revBeforeErr {
		t.Fatalf("failed tag mutations must not bump revision: %d -> %d", revBeforeErr, revAfterErr)
	}

	// DeleteTag removes the definition, bumps revision, and does NOT mutate card files.
	revBeforeDel, _ := s.Revision(ctx)
	if err := s.DeleteTag(ctx, "Zeta/Tag"); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if revAfterDel, _ := s.Revision(ctx); revAfterDel != revBeforeDel+1 {
		t.Fatalf("DeleteTag should bump board revision: %d -> %d", revBeforeDel, revAfterDel)
	}
	remaining, err := s.ListTags(ctx)
	if err != nil || len(remaining) != defaultCount+1 || remaining[0].Name != "alpha:one" {
		t.Fatalf("unexpected tags after delete: %+v err=%v", remaining, err)
	}
	afterCard, err := s.GetCard(ctx, card.ID)
	if err != nil || len(afterCard.Tags) != 2 || afterCard.Tags[0] != "zeta/tag" || afterCard.Tags[1] != "unregistered:label" {
		t.Fatalf("DeleteTag must not mutate card tags: %+v err=%v", afterCard.Tags, err)
	}
}

func TestTagsLegacyNoCodeDefaultsSkipGitGatesAndHonorsExplicitFalse(t *testing.T) {
	s, dataDir, _ := newTestStore(t)
	ctx := context.Background()
	tagsFile := filepath.Join(dataDir, "tags.yaml")

	// Legacy tags.yaml with no-code lacking skip_git_gates must default SkipGitGates to true,
	// while other tags without skip_git_gates remain false.
	legacyYAML := `- name: no-code
  color: "#4c1d95"
  background: "#ede9fe"
  description: Legacy non-code tag
- name: spike
  description: Exploratory spike
`
	if err := os.WriteFile(tagsFile, []byte(legacyYAML), 0o644); err != nil {
		t.Fatalf("write legacy tags.yaml: %v", err)
	}
	list, err := s.ListTags(ctx)
	if err != nil {
		t.Fatalf("ListTags legacy: %v", err)
	}
	byName := make(map[string]domain.TagDef, len(list))
	for _, td := range list {
		byName[td.Name] = td
	}
	if !byName["no-code"].SkipGitGates {
		t.Fatalf("expected legacy no-code without skip_git_gates to default to true, got %+v", byName["no-code"])
	}
	if byName["spike"].SkipGitGates {
		t.Fatalf("expected spike without skip_git_gates to default to false, got %+v", byName["spike"])
	}

	// Explicit skip_git_gates: false on no-code must be honored on read.
	explicitFalseYAML := `- name: no-code
  skip_git_gates: false
`
	if err := os.WriteFile(tagsFile, []byte(explicitFalseYAML), 0o644); err != nil {
		t.Fatalf("write explicit-false tags.yaml: %v", err)
	}
	list, err = s.ListTags(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "no-code" || list[0].SkipGitGates {
		t.Fatalf("expected explicit skip_git_gates: false on no-code to be honored, got %+v err=%v", list, err)
	}

	// Saving no-code with SkipGitGates: false via SaveTag must persist explicit false across reloads.
	saved, err := s.SaveTag(ctx, domain.TagDef{
		Name:         "no-code",
		Description:  "Explicitly enforce Git gates",
		SkipGitGates: false,
	})
	if err != nil || saved.SkipGitGates {
		t.Fatalf("SaveTag no-code false: %+v err=%v", saved, err)
	}
	reloaded, err := s.ListTags(ctx)
	if err != nil || len(reloaded) != 1 || reloaded[0].SkipGitGates {
		t.Fatalf("expected saved SkipGitGates=false on no-code to persist across reload, got %+v err=%v", reloaded, err)
	}
}

func TestOversizedEventRejectedAndLargeLegacyEventReadable(t *testing.T) {
	s, dataDir, _ := newTestStore(t)
	ctx := context.Background()
	_, err := s.SaveBoard(ctx, domain.Board{Columns: customColumns()})
	if err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	c, err := s.CreateCard(ctx, domain.CreateCard{Title: "Event limit card", Column: "intake"})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	// Legitimate event succeeds and is readable.
	if _, err := s.AppendEvent(ctx, c.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "commented", Body: "normal note",
	}); err != nil {
		t.Fatalf("AppendEvent legitimate: %v", err)
	}

	oversized := strings.Repeat("A", (4<<20)+1)

	// AppendEvent rejects an oversized event without corrupting the card or board.
	if _, err := s.AppendEvent(ctx, c.ID, domain.Event{
		Author: domain.AuthorAgent, Kind: "commented", Body: oversized,
	}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for oversized AppendEvent, got %v", err)
	}

	// MoveCards rejects an oversized reason before mutating the card or writing bounces_reset.
	if _, err := s.MoveCards(ctx, domain.MoveCards{
		CardIDs: []string{c.ID}, ToColumn: "queued", Author: domain.AuthorHuman,
		Reason: oversized, ResetBounces: true,
	}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for oversized MoveCards reason, got %v", err)
	}

	got, err := s.GetCard(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetCard after rejected oversized writes: %v", err)
	}
	if got.Column != "intake" {
		t.Fatalf("expected card to remain in intake after rejected MoveCards, got %q", got.Column)
	}
	if len(got.Events) != 2 {
		t.Fatalf("expected 2 events (created + normal note), got %d", len(got.Events))
	}
	if cards, err := s.ListCards(ctx, domain.CardFilter{}); err != nil || len(cards) != 1 {
		t.Fatalf("ListCards after rejected oversized writes: len=%d err=%v", len(cards), err)
	}

	// Even if a pre-existing .events.jsonl contains a line >4 MiB, readEvents must not fail with bufio.ErrTooLong.
	evPath := filepath.Join(dataDir, "cards", c.ID+".events.jsonl")
	legacyBody := strings.Repeat("B", (4<<20)+1024)
	legacyLine := fmt.Sprintf(`{"id":"%s-EV-legacy","card_id":"%s","timestamp":"2026-01-01T00:00:00Z","author":"agent","kind":"commented","body":"%s"}`+"\n", c.ID, c.ID, legacyBody)
	f, err := os.OpenFile(evPath, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open events.jsonl: %v", err)
	}
	if _, err := f.WriteString(legacyLine); err != nil {
		_ = f.Close()
		t.Fatalf("write legacy event line: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close events.jsonl: %v", err)
	}

	got, err = s.GetCard(ctx, c.ID)
	if err != nil {
		t.Fatalf("GetCard with >4 MiB legacy event line: %v", err)
	}
	if len(got.Events) != 3 || len(got.Events[2].Body) != len(legacyBody) {
		t.Fatalf("unexpected events after reading >4 MiB line: count=%d", len(got.Events))
	}
	if full, err := s.ListFullCards(ctx); err != nil || len(full) != 1 {
		t.Fatalf("ListFullCards with >4 MiB legacy event line: len=%d err=%v", len(full), err)
	}
}

func TestDeleteWorkflowDetachesColumns(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	if _, err := s.SaveWorkflow(ctx, domain.Workflow{Name: "custom_qa", Title: "Custom QA", Body: "Verify checks."}); err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	b, err := s.GetBoard(ctx)
	if err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	b.Columns[0].Workflow = "custom_qa"
	if _, err := s.SaveBoard(ctx, b); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
	if err := s.DeleteWorkflow(ctx, "custom_qa"); err != nil {
		t.Fatalf("DeleteWorkflow: %v", err)
	}
	after, err := s.GetBoard(ctx)
	if err != nil {
		t.Fatalf("GetBoard after delete: %v", err)
	}
	if after.Columns[0].Workflow != "" {
		t.Fatalf("expected DeleteWorkflow to detach column workflow, got %q", after.Columns[0].Workflow)
	}
}

func TestArchiveAndUnarchiveCards(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()

	c1, err := s.CreateCard(ctx, domain.CreateCard{Title: "Done card 1", Column: "done"})
	if err != nil {
		t.Fatalf("CreateCard c1: %v", err)
	}
	c2, err := s.CreateCard(ctx, domain.CreateCard{Title: "Done card 2", Column: "done"})
	if err != nil {
		t.Fatalf("CreateCard c2: %v", err)
	}
	cActive, err := s.CreateCard(ctx, domain.CreateCard{Title: "Active card", Column: "backlog"})
	if err != nil {
		t.Fatalf("CreateCard active: %v", err)
	}

	// ArchiveColumn archives all cards in a marks_done column without deleting them.
	n, err := s.ArchiveColumn(ctx, "done", domain.AuthorHuman)
	if err != nil || n != 2 {
		t.Fatalf("ArchiveColumn done: n=%d err=%v", n, err)
	}
	activeCards, err := s.ListCards(ctx, domain.CardFilter{})
	if err != nil || len(activeCards) != 1 || activeCards[0].ID != cActive.ID {
		t.Fatalf("expected only active card on board, got %+v err=%v", activeCards, err)
	}
	archivedCards, err := s.ListCards(ctx, domain.CardFilter{Archived: "only"})
	if err != nil || len(archivedCards) != 2 {
		t.Fatalf("expected 2 archived cards, got %+v err=%v", archivedCards, err)
	}

	// Individual card archive + restore preserves history, validates outcomes (only completed/aborted), and returns card to board.
	if _, err := s.ArchiveCard(ctx, cActive.ID, domain.ArchiveOutcome("pivoted"), "", domain.AuthorHuman); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected invalid outcome 'pivoted' to fail, got %v", err)
	}
	aborted, err := s.ArchiveCard(ctx, cActive.ID, domain.ArchiveAborted, "no longer needed", domain.AuthorHuman)
	if err != nil || aborted.ArchiveOutcome != domain.ArchiveAborted {
		t.Fatalf("ArchiveCard aborted: %+v err=%v", aborted, err)
	}
	restored, err := s.UnarchiveCard(ctx, c1.ID, "", domain.AuthorHuman)
	if err != nil || restored.Archived || restored.ArchiveOutcome != "" || restored.Column != "done" {
		t.Fatalf("UnarchiveCard c1 mismatch: %+v err=%v", restored, err)
	}
	gotC2, err := s.GetCard(ctx, c2.ID)
	if err != nil || gotC2.ArchiveOutcome != domain.ArchiveCompleted {
		t.Fatalf("archived done card c2 must have outcome completed: %+v err=%v", gotC2, err)
	}
}

func TestCardDependenciesAndCycleProtection(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()

	c1, err := s.CreateCard(ctx, domain.CreateCard{Title: "Prereq", Column: "backlog"})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := s.CreateCard(ctx, domain.CreateCard{Title: "Dependent", Column: "backlog", DependsOn: []string{c1.ID}})
	if err != nil {
		t.Fatalf("CreateCard with depends_on: %v", err)
	}
	if len(c2.BlockedBy) != 1 || c2.BlockedBy[0] != c1.ID {
		t.Fatalf("expected c2 blocked by %s, got %v", c1.ID, c2.BlockedBy)
	}
	// Self-dependency and cycle must be rejected.
	if _, err := s.UpdateCard(ctx, domain.UpdateCard{ID: c1.ID, DependsOn: &[]string{c1.ID}}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected self-dependency rejected, got %v", err)
	}
	if _, err := s.UpdateCard(ctx, domain.UpdateCard{ID: c1.ID, DependsOn: &[]string{c2.ID}}); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected dependency cycle rejected, got %v", err)
	}
	// Moving c1 to a marks_done column unblocks c2.
	if _, err := s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c1.ID}, ToColumn: "done", Author: domain.AuthorHuman}); err != nil {
		t.Fatal(err)
	}
	unblocked, err := s.GetCard(ctx, c2.ID)
	if err != nil || len(unblocked.BlockedBy) != 0 {
		t.Fatalf("expected c2 unblocked after c1 reached done, got blocked=%v err=%v", unblocked.BlockedBy, err)
	}
	// Archiving c1 as completed keeps c2 unblocked; archiving as aborted re-blocks it.
	if _, err := s.ArchiveCard(ctx, c1.ID, domain.ArchiveCompleted, "", domain.AuthorHuman); err != nil {
		t.Fatal(err)
	}
	stillClear, _ := s.GetCard(ctx, c2.ID)
	if len(stillClear.BlockedBy) != 0 {
		t.Fatalf("expected c2 unblocked when c1 archived completed, got %v", stillClear.BlockedBy)
	}
	if _, err := s.ArchiveCard(ctx, c1.ID, domain.ArchiveAborted, "dropped", domain.AuthorHuman); err != nil {
		t.Fatal(err)
	}
	reblocked, _ := s.GetCard(ctx, c2.ID)
	if len(reblocked.BlockedBy) != 1 || reblocked.BlockedBy[0] != c1.ID {
		t.Fatalf("expected c2 blocked when c1 archived aborted, got %v", reblocked.BlockedBy)
	}
}

func TestPutBlobContentAddressedDeduplication(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()

	ref1, err := s.PutBlob(ctx, "audit-report.md", strings.NewReader("# Verdict\nClean.\n"))
	if err != nil {
		t.Fatalf("PutBlob 1: %v", err)
	}
	if ref1.MimeType != "text/markdown" {
		t.Fatalf("expected text/markdown mime for .md, got %q", ref1.MimeType)
	}
	ref2, err := s.PutBlob(ctx, "audit-report.md", strings.NewReader("# Verdict\nClean.\n"))
	if err != nil {
		t.Fatalf("PutBlob 2: %v", err)
	}
	if ref1.BlobID != ref2.BlobID {
		t.Fatalf("expected identical bytes to reuse blob_id, got %q vs %q", ref1.BlobID, ref2.BlobID)
	}
	ref3, err := s.PutBlob(ctx, "audit-report.md", strings.NewReader("# Verdict\nUpdated.\n"))
	if err != nil {
		t.Fatalf("PutBlob 3: %v", err)
	}
	if ref3.BlobID == ref1.BlobID {
		t.Fatalf("expected modified bytes to produce a distinct blob_id, got %q", ref3.BlobID)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

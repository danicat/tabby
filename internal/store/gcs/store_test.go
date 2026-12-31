// SPDX-License-Identifier: Apache-2.0

package gcs_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	"github.com/danicat/tabby/internal/store/gcs"
	localstore "github.com/danicat/tabby/internal/store/local"
)

func customColumns() []domain.Column {
	return []domain.Column{
		{ID: "intake", Label: "Intake", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay},
		{ID: "queued", Label: "Queued", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, RequiresApproval: true},
		{ID: "forge", Label: "Forge", Mode: domain.ColumnModeAutomatic, State: domain.ColumnStatePlay, RequireDiff: true, MaxRetries: 2, RejectTo: "queued"},
		{ID: "shipped", Label: "Shipped", Mode: domain.ColumnModeManual, State: domain.ColumnStatePlay, MarksDone: true},
	}
}

func TestClientGenerationPreconditions(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-test")
	c := srv.client(t)
	ctx := t.Context()

	zero := int64(0)
	gen1, err := c.Put(ctx, "tabby/doc.txt", "text/plain", []byte("v1"), &zero)
	if err != nil || gen1 <= 0 {
		t.Fatalf("Put create: gen=%d err=%v", gen1, err)
	}
	// Second create with ifGenerationMatch=0 must fail with ErrPreconditionFailed.
	if _, err := c.Put(ctx, "tabby/doc.txt", "text/plain", []byte("v2"), &zero); !errors.Is(err, gcs.ErrPreconditionFailed) {
		t.Fatalf("expected ErrPreconditionFailed on duplicate create, got %v", err)
	}
	// Update with matching generation succeeds.
	gen2, err := c.Put(ctx, "tabby/doc.txt", "text/plain", []byte("v2"), &gen1)
	if err != nil || gen2 <= gen1 {
		t.Fatalf("Put update: gen=%d err=%v", gen2, err)
	}
	// Stale generation fails.
	if _, err := c.Put(ctx, "tabby/doc.txt", "text/plain", []byte("v3"), &gen1); !errors.Is(err, gcs.ErrPreconditionFailed) {
		t.Fatalf("expected ErrPreconditionFailed on stale gen, got %v", err)
	}

	data, gotGen, err := c.Get(ctx, "tabby/doc.txt")
	if err != nil || gotGen != gen2 || string(data) != "v2" {
		t.Fatalf("Get: data=%q gen=%d err=%v", string(data), gotGen, err)
	}
	if err := c.Delete(ctx, "tabby/doc.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, _, err := c.Get(ctx, "tabby/doc.txt"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestRemoteStoreFullContract(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-remote")
	s, err := gcs.NewRemoteStore(t.Context(), gcs.RemoteConfig{
		Objects: srv.client(t),
		Prefix:  "boards/main",
	})
	if err != nil {
		t.Fatalf("NewRemoteStore: %v", err)
	}
	ctx := t.Context()

	// Default board and settings.
	b, err := s.GetBoard(ctx)
	if err != nil || b.Revision != 1 || len(b.Columns) != len(domain.DefaultColumns()) {
		t.Fatalf("default board: %+v err=%v", b, err)
	}
	if cfg, err := s.GetSettings(ctx); err != nil || cfg.Theme != "system" {
		t.Fatalf("default settings: %+v err=%v", cfg, err)
	}
	if err := s.SaveSettings(ctx, domain.Settings{Theme: "dark", ShowPrompts: true}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if cfg, err := s.GetSettings(ctx); err != nil || cfg.Theme != "dark" || !cfg.ShowPrompts {
		t.Fatalf("loaded settings: %+v err=%v", cfg, err)
	}

	// SaveBoard + revision conflict + non-empty column guard.
	b, err = s.SaveBoard(ctx, domain.Board{Columns: customColumns(), DefaultModel: "gemini-4-neon"})
	if err != nil || b.Revision != 2 {
		t.Fatalf("SaveBoard: %+v err=%v", b, err)
	}
	stale := b
	if _, err := s.SaveBoard(ctx, stale); err != nil {
		t.Fatalf("SaveBoard 2: %v", err)
	}
	if _, err := s.SaveBoard(ctx, stale); !errors.Is(err, store.ErrRevisionConflict) {
		t.Fatalf("expected ErrRevisionConflict, got %v", err)
	}

	// Cards, approval guardrail, update with BaseRevision, archive/unarchive, delete.
	c1, err := s.CreateCard(ctx, domain.CreateCard{Title: "First", Description: "body 1", Tags: []string{"feature"}})
	if err != nil || c1.ID != "T-0001" || c1.Column != "intake" {
		t.Fatalf("CreateCard: %+v err=%v", c1, err)
	}
	if _, err := s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c1.ID}, ToColumn: "queued", Author: domain.AuthorAgent}); !errors.Is(err, store.ErrApprovalRequired) {
		t.Fatalf("expected ErrApprovalRequired, got %v", err)
	}
	if _, err := s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c1.ID}, ToColumn: "queued", Author: domain.AuthorHuman}); err != nil {
		t.Fatalf("human MoveCards: %v", err)
	}
	got, err := s.GetCard(ctx, c1.ID)
	if err != nil || got.Column != "queued" || len(got.Events) != 2 {
		t.Fatalf("GetCard: %+v err=%v", got, err)
	}

	// Workflows, tags, prompts.
	wfs, err := s.ListWorkflows(ctx)
	if err != nil || len(wfs) != 6 {
		t.Fatalf("ListWorkflows defaults: len=%d err=%v", len(wfs), err)
	}
	if _, err := s.SaveWorkflow(ctx, domain.Workflow{Name: "custom", Title: "Custom", Body: "Do work."}); err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	if _, err := s.SaveTag(ctx, domain.TagDef{Name: "gcs", Color: "#112233", Description: "Cloud backend"}); err != nil {
		t.Fatalf("SaveTag: %v", err)
	}
	if _, err := s.SavePrompt(ctx, domain.Prompt{Name: "review", Body: "Check everything"}, ""); err != nil {
		t.Fatalf("SavePrompt: %v", err)
	}
	if prompts, err := s.ListPrompts(ctx); err != nil || len(prompts) != 1 || prompts[0].Name != "review" {
		t.Fatalf("ListPrompts: %+v err=%v", prompts, err)
	}

	// Blobs with Range seeking & deduplication.
	mp4Bytes := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, bytes.Repeat([]byte("V"), 64)...)
	ref1, err := s.PutBlob(ctx, "demo.mp4", bytes.NewReader(mp4Bytes))
	if err != nil || ref1.Kind != domain.MediaVideo || ref1.MimeType != "video/mp4" {
		t.Fatalf("PutBlob: %+v err=%v", ref1, err)
	}
	ref2, err := s.PutBlob(ctx, "demo-copy.mp4", bytes.NewReader(mp4Bytes))
	if err != nil || ref2.BlobID != ref1.BlobID {
		t.Fatalf("expected deduplicated blob ID, got %+v err=%v", ref2, err)
	}
	rc, mimeType, err := s.OpenBlob(ctx, ref1.BlobID)
	if err != nil || mimeType != "video/mp4" {
		t.Fatalf("OpenBlob: mime=%q err=%v", mimeType, err)
	}
	defer func() { _ = rc.Close() }()
	if _, err := rc.Seek(4, io.SeekStart); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	chunk := make([]byte, 8)
	if _, err := io.ReadFull(rc, chunk); err != nil || string(chunk) != "ftypisom" {
		t.Fatalf("range read got %q err=%v", string(chunk), err)
	}

	// Run details.
	if err := s.SaveRunDetail(ctx, domain.RunDetail{RunID: "r1", CardID: c1.ID, ColumnID: "forge", Log: "ok"}); err != nil {
		t.Fatalf("SaveRunDetail: %v", err)
	}
	if detail, err := s.GetRunDetail(ctx, c1.ID); err != nil || detail.Log != "ok" {
		t.Fatalf("GetRunDetail: %+v err=%v", detail, err)
	}
}

// TestRemoteConcurrentMultiAgentClaims verifies that 16 independent agents
// sharing the same GCS bucket race to claim a single card with exact-once winner
// semantics enforced by GCS generation preconditions.
func TestRemoteConcurrentMultiAgentClaims(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-claims")
	ctx := t.Context()

	bootstrap, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{Objects: srv.client(t), Prefix: "shared"})
	if err != nil {
		t.Fatalf("NewRemoteStore: %v", err)
	}
	if _, err := bootstrap.SaveBoard(ctx, domain.Board{Columns: customColumns()}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
	card, err := bootstrap.CreateCard(ctx, domain.CreateCard{Title: "Contended", Column: "forge"})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	const agents = 16
	stores := make([]*gcs.RemoteStore, agents)
	for i := range agents {
		st, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{Objects: srv.client(t), Prefix: "shared"})
		if err != nil {
			t.Fatalf("agent %d NewRemoteStore: %v", i, err)
		}
		stores[i] = st
	}

	start := make(chan struct{})
	var (
		wg       sync.WaitGroup
		winners  atomic.Int32
		winnerID atomic.Value
	)
	wg.Add(agents)
	for i := range agents {
		go func(idx int) {
			defer wg.Done()
			<-start
			runID := fmt.Sprintf("agent-run-%02d", idx)
			_, err := stores[idx].ClaimCard(ctx, card.ID, domain.RunLease{
				RunID:     runID,
				ColumnID:  "forge",
				Backend:   "local",
				ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
			})
			if err == nil {
				winners.Add(1)
				winnerID.Store(runID)
			} else if !errors.Is(err, store.ErrLeaseActive) {
				t.Errorf("agent %d unexpected ClaimCard error: %v", idx, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if winners.Load() != 1 {
		t.Fatalf("expected exactly 1 ClaimCard winner across %d agents, got %d", agents, winners.Load())
	}
	got, err := bootstrap.GetCard(ctx, card.ID)
	if err != nil || got.ActiveRun == nil || got.ActiveRun.RunID != winnerID.Load().(string) {
		t.Fatalf("unexpected winning lease: %+v err=%v", got.ActiveRun, err)
	}
	if srv.preconditionFailures.Load() == 0 {
		t.Log("note: no GCS 412 collisions observed on this run (fast scheduler), invariant still verified")
	}
}

// TestRemoteConcurrentMultiAgentCreatesAndZeroDirtyReads runs concurrent writer
// agents creating, moving, updating, and commenting on cards while concurrent
// reader agents continuously assert strict snapshot invariants on every read.
func TestRemoteConcurrentMultiAgentCreatesAndZeroDirtyReads(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-concurrent")
	ctx := t.Context()

	bootstrap, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{Objects: srv.client(t), Prefix: "team-board"})
	if err != nil {
		t.Fatalf("NewRemoteStore: %v", err)
	}
	if _, err := bootstrap.SaveBoard(ctx, domain.Board{Columns: customColumns()}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}

	const (
		writerAgents  = 6
		cardsPerAgent = 5
		readerAgents  = 6
	)

	writers := make([]*gcs.RemoteStore, writerAgents)
	for i := range writerAgents {
		st, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{Objects: srv.client(t), Prefix: "team-board"})
		if err != nil {
			t.Fatalf("writer %d NewRemoteStore: %v", i, err)
		}
		writers[i] = st
	}
	readers := make([]*gcs.RemoteStore, readerAgents)
	for i := range readerAgents {
		st, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{Objects: srv.client(t), Prefix: "team-board"})
		if err != nil {
			t.Fatalf("reader %d NewRemoteStore: %v", i, err)
		}
		readers[i] = st
	}

	readCtx, stopReaders := context.WithCancel(ctx)
	var (
		readerWG  sync.WaitGroup
		readCount atomic.Int64
	)
	readerWG.Add(readerAgents)
	for i := range readerAgents {
		go func(idx int) {
			defer readerWG.Done()
			rs := readers[idx]
			var lastRev uint64
			for readCtx.Err() == nil {
				cards, err := rs.ListFullCards(readCtx)
				if err != nil {
					if readCtx.Err() != nil {
						return
					}
					t.Errorf("reader %d ListFullCards: %v", idx, err)
					return
				}
				b, err := rs.GetBoard(readCtx)
				if err != nil {
					if readCtx.Err() != nil {
						return
					}
					t.Errorf("reader %d GetBoard: %v", idx, err)
					return
				}
				// Monotonicity check for single-agent reads.
				if b.Revision < lastRev {
					t.Errorf("reader %d observed non-monotonic board revision: %d < %d", idx, b.Revision, lastRev)
				}
				lastRev = b.Revision

				// Every card in the atomic ListFullCards snapshot must be fully hydrated and consistent.
				seenIDs := make(map[string]bool, len(cards))
				for _, c := range cards {
					if seenIDs[c.ID] {
						t.Errorf("reader %d observed duplicate card ID %s", idx, c.ID)
					}
					seenIDs[c.ID] = true
					if c.Title == "" || c.Column == "" {
						t.Errorf("reader %d observed partially written card %+v", idx, c)
					}
					if len(c.Events) == 0 || c.Events[0].Kind != "created" {
						t.Errorf("reader %d observed card %s without created event: %+v", idx, c.ID, c.Events)
					}
					if c.EventCount != len(c.Events) {
						t.Errorf("reader %d observed unhydrated EventCount on %s: %d != %d", idx, c.ID, c.EventCount, len(c.Events))
					}
				}
				readCount.Add(1)
			}
		}(i)
	}

	var writerWG sync.WaitGroup
	writerWG.Add(writerAgents)
	for i := range writerAgents {
		go func(agentIdx int) {
			defer writerWG.Done()
			ws := writers[agentIdx]
			for j := range cardsPerAgent {
				c, err := ws.CreateCard(ctx, domain.CreateCard{
					Title:  fmt.Sprintf("Agent-%d-Card-%d", agentIdx, j),
					Column: "intake",
					Author: domain.AuthorAgent,
				})
				if err != nil {
					t.Errorf("writer %d CreateCard %d: %v", agentIdx, j, err)
					return
				}
				if _, err := ws.AppendEvent(ctx, c.ID, domain.Event{
					Author: domain.AuthorAgent,
					Kind:   "commented",
					Body:   fmt.Sprintf("note from agent %d", agentIdx),
				}); err != nil {
					t.Errorf("writer %d AppendEvent %s: %v", agentIdx, c.ID, err)
					return
				}
				if _, err := ws.MoveCards(ctx, domain.MoveCards{
					CardIDs:  []string{c.ID},
					ToColumn: "forge",
					Author:   domain.AuthorAgent,
				}); err != nil {
					t.Errorf("writer %d MoveCards %s: %v", agentIdx, c.ID, err)
					return
				}
			}
		}(i)
	}

	writerWG.Wait()
	stopReaders()
	readerWG.Wait()

	// Final consistency assertions: zero lost writes, exact sequential IDs, clean ColumnOrder.
	wantCards := writerAgents * cardsPerAgent
	finalBoard, err := bootstrap.GetBoard(ctx)
	if err != nil {
		t.Fatalf("final GetBoard: %v", err)
	}
	if finalBoard.NextCardNum != wantCards {
		t.Fatalf("NextCardNum = %d, want %d", finalBoard.NextCardNum, wantCards)
	}
	finalCards, err := bootstrap.ListFullCards(ctx)
	if err != nil {
		t.Fatalf("final ListFullCards: %v", err)
	}
	if len(finalCards) != wantCards {
		t.Fatalf("len(finalCards) = %d, want %d", len(finalCards), wantCards)
	}
	if len(finalBoard.ColumnOrder["forge"]) != wantCards {
		t.Fatalf("len(ColumnOrder[forge]) = %d, want %d", len(finalBoard.ColumnOrder["forge"]), wantCards)
	}
	if len(finalBoard.ColumnOrder["intake"]) != 0 {
		t.Fatalf("expected intake ColumnOrder empty, got %v", finalBoard.ColumnOrder["intake"])
	}
	for _, c := range finalCards {
		if c.Column != "forge" {
			t.Errorf("card %s in column %q, want forge", c.ID, c.Column)
		}
		if len(c.Events) != 3 {
			t.Errorf("card %s has %d events, want 3 (created, commented, moved)", c.ID, len(c.Events))
		}
	}
	if srv.preconditionFailures.Load() == 0 {
		t.Errorf("expected GCS ifGenerationMatch collisions under %d concurrent writers, got 0", writerAgents)
	}
	if readCount.Load() == 0 {
		t.Errorf("expected concurrent readers to complete reads during writes")
	}
}

func TestBackupModeMirrorsAndRestoresCleanlyAfterWipe(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-backup")
	ctx := t.Context()

	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	settingsPath := filepath.Join(root, "host-settings", "settings.json")

	bs, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:      dataDir,
		SettingsPath: settingsPath,
		Objects:      srv.client(t),
		Prefix:       "backups/laptop",
		Async:        false,
	})
	if err != nil {
		t.Fatalf("NewBackupStore: %v", err)
	}

	// Populate rich Tabby state: settings, board, workflow, tag, prompt, blob, cards, events, archive, run detail, delete.
	if err := bs.SaveSettings(ctx, domain.Settings{Theme: "dark", ShowPrompts: true}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if _, err := bs.SaveBoard(ctx, domain.Board{Columns: customColumns(), DefaultModel: "gemini-4-neon"}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
	if _, err := bs.SaveWorkflow(ctx, domain.Workflow{Name: "deploy-check", Title: "Deploy Check", Body: "Verify rollout."}); err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	if _, err := bs.SaveTag(ctx, domain.TagDef{Name: "dr-test", Color: "#00aa00", Description: "Disaster recovery"}); err != nil {
		t.Fatalf("SaveTag: %v", err)
	}
	if _, err := bs.SavePrompt(ctx, domain.Prompt{Name: "triage", Body: "Triage incoming cards."}, ""); err != nil {
		t.Fatalf("SavePrompt: %v", err)
	}

	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("backup-image-bytes")...)
	blobRef, err := bs.PutBlob(ctx, "proof.png", bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}

	c1, err := bs.CreateCard(ctx, domain.CreateCard{
		Title:       "Survive Wipe",
		Description: "Must restore cleanly after machine wipe.",
		Tags:        []string{"dr-test"},
		Media:       []domain.MediaRef{blobRef},
	})
	if err != nil {
		t.Fatalf("CreateCard c1: %v", err)
	}
	if _, err := bs.AppendEvent(ctx, c1.ID, domain.Event{Author: domain.AuthorHuman, Kind: "commented", Body: "important note"}); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}
	if err := bs.SaveRunDetail(ctx, domain.RunDetail{RunID: "run-99", CardID: c1.ID, ColumnID: "forge", Log: "all checks green"}); err != nil {
		t.Fatalf("SaveRunDetail: %v", err)
	}

	c2, err := bs.CreateCard(ctx, domain.CreateCard{Title: "Will Be Deleted"})
	if err != nil {
		t.Fatalf("CreateCard c2: %v", err)
	}
	if err := bs.DeleteCard(ctx, c2.ID); err != nil {
		t.Fatalf("DeleteCard c2: %v", err)
	}

	// Verify reads in Backup mode hit local disk only (ZERO GCS GETs).
	getsBefore := srv.gets.Load()
	if _, err := bs.GetBoard(ctx); err != nil {
		t.Fatalf("GetBoard: %v", err)
	}
	if _, err := bs.ListFullCards(ctx); err != nil {
		t.Fatalf("ListFullCards: %v", err)
	}
	if _, err := bs.GetSettings(ctx); err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if srv.gets.Load() != getsBefore {
		t.Fatalf("expected 0 GCS GETs for local reads in backup mode, got %d", srv.gets.Load()-getsBefore)
	}

	// Simulate complete machine wipe!
	if err := os.RemoveAll(dataDir); err != nil {
		t.Fatalf("wipe dataDir: %v", err)
	}
	if err := os.RemoveAll(filepath.Dir(settingsPath)); err != nil {
		t.Fatalf("wipe settingsPath: %v", err)
	}

	// Re-open BackupStore on wiped machine with AutoRestore enabled.
	restored, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:      dataDir,
		SettingsPath: settingsPath,
		Objects:      srv.client(t),
		Prefix:       "backups/laptop",
		AutoRestore:  true,
	})
	if err != nil {
		t.Fatalf("NewBackupStore restore: %v", err)
	}

	// Verify every piece of Tabby state survived the wipe intact.
	gotSettings, err := restored.GetSettings(ctx)
	if err != nil || gotSettings.Theme != "dark" || !gotSettings.ShowPrompts {
		t.Fatalf("restored settings mismatch: %+v err=%v", gotSettings, err)
	}
	gotBoard, err := restored.GetBoard(ctx)
	if err != nil || gotBoard.DefaultModel != "gemini-4-neon" || len(gotBoard.Columns) != 4 {
		t.Fatalf("restored board mismatch: %+v err=%v", gotBoard, err)
	}
	gotCard, err := restored.GetCard(ctx, c1.ID)
	if err != nil || gotCard.Title != "Survive Wipe" || gotCard.Description != "Must restore cleanly after machine wipe." || len(gotCard.Events) != 2 {
		t.Fatalf("restored card mismatch: %+v err=%v", gotCard, err)
	}
	if _, err := restored.GetCard(ctx, c2.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected deleted card %s to remain absent after restore, got %v", c2.ID, err)
	}
	gotRun, err := restored.GetRunDetail(ctx, c1.ID)
	if err != nil || gotRun.Log != "all checks green" {
		t.Fatalf("restored run detail mismatch: %+v err=%v", gotRun, err)
	}
	gotPrompts, err := restored.ListPrompts(ctx)
	if err != nil || len(gotPrompts) != 1 || gotPrompts[0].Name != "triage" {
		t.Fatalf("restored prompts mismatch: %+v err=%v", gotPrompts, err)
	}
	rc, mimeType, err := restored.OpenBlob(ctx, blobRef.BlobID)
	if err != nil || mimeType != "image/png" {
		t.Fatalf("restored OpenBlob: mime=%q err=%v", mimeType, err)
	}
	gotPNG, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(gotPNG, pngBytes) {
		t.Fatalf("restored blob bytes mismatch: len=%d want %d", len(gotPNG), len(pngBytes))
	}
}

func TestBackupModeAsyncFlushAndClose(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-async-backup")
	ctx := t.Context()

	dataDir := filepath.Join(t.TempDir(), "data")
	bs, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir: dataDir,
		Objects: srv.client(t),
		Prefix:  "async-board",
		Async:   true,
	})
	if err != nil {
		t.Fatalf("NewBackupStore async: %v", err)
	}

	for i := range 5 {
		if _, err := bs.CreateCard(ctx, domain.CreateCard{Title: fmt.Sprintf("Fast Card %d", i)}); err != nil {
			t.Fatalf("CreateCard %d: %v", i, err)
		}
	}
	if err := bs.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Restore into a brand new directory to verify Close() flushed everything.
	newDir := filepath.Join(t.TempDir(), "restored")
	restored, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:      newDir,
		Objects:      srv.client(t),
		Prefix:       "async-board",
		ForceRestore: true,
	})
	if err != nil {
		t.Fatalf("NewBackupStore ForceRestore: %v", err)
	}
	cards, err := restored.ListFullCards(ctx)
	if err != nil || len(cards) != 5 {
		t.Fatalf("expected 5 restored cards, got len=%d err=%v", len(cards), err)
	}
}

func TestBackupRestoreRejectsCorruptChecksumAndUnsafePathsAndPreservesLocalState(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-integrity")
	client := srv.client(t)
	ctx := t.Context()

	// Seed a healthy local board and settings to prove failed restores never partially overwrite them.
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	settingsPath := filepath.Join(root, "settings.json")
	bs, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:      dataDir,
		SettingsPath: settingsPath,
		Objects:      client,
		Prefix:       "healthy",
	})
	if err != nil {
		t.Fatalf("NewBackupStore healthy: %v", err)
	}
	if err := bs.SaveSettings(ctx, domain.Settings{Theme: "light"}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	origCard, err := bs.CreateCard(ctx, domain.CreateCard{Title: "Original Local Card"})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	assertLocalUnchanged := func(t *testing.T, label string) {
		t.Helper()
		cfg, err := bs.GetSettings(ctx)
		if err != nil || cfg.Theme != "light" {
			t.Fatalf("%s: local settings corrupted: %+v err=%v", label, cfg, err)
		}
		c, err := bs.GetCard(ctx, origCard.ID)
		if err != nil || c.Title != "Original Local Card" {
			t.Fatalf("%s: local card corrupted: %+v err=%v", label, c, err)
		}
	}

	validContent := []byte(`{"theme":"dark"}`)
	validSum := sha256.Sum256(validContent)
	validHex := hex.EncodeToString(validSum[:])

	// 1. Unsafe traversal path in manifest must be rejected upfront before touching disk.
	badManifest := fmt.Sprintf(`{"version":1,"files":{"settings.json":%q,"../escape.txt":%q}}`, validHex, validHex)
	if _, err := client.Put(ctx, "bad/objects/"+validHex, "application/octet-stream", validContent, nil); err != nil {
		t.Fatalf("Put valid object: %v", err)
	}
	if _, err := client.Put(ctx, "bad/backup-manifest.json", "application/json", []byte(badManifest), nil); err != nil {
		t.Fatalf("Put bad manifest: %v", err)
	}
	if err := gcs.RestoreBackup(ctx, client, "bad", dataDir, settingsPath); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for traversal path in manifest, got %v", err)
	}
	assertLocalUnchanged(t, "unsafe path")

	// 2. Empty/invalid checksum must be rejected upfront.
	emptyHashManifest := `{"version":1,"files":{"board.yaml":""}}`
	if _, err := client.Put(ctx, "empty-hash/backup-manifest.json", "application/json", []byte(emptyHashManifest), nil); err != nil {
		t.Fatalf("Put empty-hash manifest: %v", err)
	}
	if err := gcs.RestoreBackup(ctx, client, "empty-hash", dataDir, settingsPath); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty checksum, got %v", err)
	}
	assertLocalUnchanged(t, "empty hash")

	// 3. Partial-restore failure: settings.json is valid, but board.yaml fails checksum.
	// Local settings.json and cards must remain completely untouched.
	corruptHash := strings.Repeat("0", 64)
	if _, err := client.Put(ctx, "corrupt/objects/"+validHex, "application/octet-stream", validContent, nil); err != nil {
		t.Fatalf("Put valid settings object: %v", err)
	}
	if _, err := client.Put(ctx, "corrupt/objects/"+corruptHash, "application/octet-stream", []byte("corrupted"), nil); err != nil {
		t.Fatalf("Put corrupt board object: %v", err)
	}
	corruptManifest := fmt.Sprintf(`{"version":1,"files":{"settings.json":%q,"board.yaml":%q}}`, validHex, corruptHash)
	if _, err := client.Put(ctx, "corrupt/backup-manifest.json", "application/json", []byte(corruptManifest), nil); err != nil {
		t.Fatalf("Put corrupt manifest: %v", err)
	}
	err = gcs.RestoreBackup(ctx, client, "corrupt", dataDir, settingsPath)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}
	assertLocalUnchanged(t, "checksum mismatch")

	// 4. Partial-restore failure: settings.json is valid, but board.yaml object is missing (404).
	missingHash := strings.Repeat("a", 64)
	if _, err := client.Put(ctx, "missing/objects/"+validHex, "application/octet-stream", validContent, nil); err != nil {
		t.Fatalf("Put valid settings object: %v", err)
	}
	missingManifest := fmt.Sprintf(`{"version":1,"files":{"settings.json":%q,"board.yaml":%q}}`, validHex, missingHash)
	if _, err := client.Put(ctx, "missing/backup-manifest.json", "application/json", []byte(missingManifest), nil); err != nil {
		t.Fatalf("Put missing manifest: %v", err)
	}
	if err := gcs.RestoreBackup(ctx, client, "missing", dataDir, settingsPath); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing backup object, got %v", err)
	}
	assertLocalUnchanged(t, "missing object")
}

// TestBackupConcurrentWritesAndCrashConsistency verifies that concurrent local
// mutations racing with Backup/Flush never corrupt snapshots, and that a failed
// manifest commit leaves the previously committed remote backup intact.
func TestBackupConcurrentWritesAndCrashConsistency(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-concurrent-backup")
	ctx := t.Context()

	dataDir := filepath.Join(t.TempDir(), "data")
	bs, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir: dataDir,
		Objects: srv.client(t),
		Prefix:  "concurrent-board",
		Async:   true,
	})
	if err != nil {
		t.Fatalf("NewBackupStore: %v", err)
	}

	// Upload a blob once and verify subsequent concurrent writes run cleanly.
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte("B"), 128)...)
	blobRef, err := bs.PutBlob(ctx, "logo.png", bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}

	const writers = 4
	const cardsPerWriter = 6
	var wg sync.WaitGroup
	wg.Add(writers + 1)
	for w := range writers {
		go func(idx int) {
			defer wg.Done()
			for j := range cardsPerWriter {
				c, err := bs.CreateCard(ctx, domain.CreateCard{
					Title: fmt.Sprintf("W%d-Card-%d", idx, j),
					Media: []domain.MediaRef{blobRef},
				})
				if err != nil {
					t.Errorf("writer %d CreateCard %d: %v", idx, j, err)
					return
				}
				if _, err := bs.AppendEvent(ctx, c.ID, domain.Event{
					Author: domain.AuthorHuman,
					Kind:   "commented",
					Body:   "concurrent note",
				}); err != nil {
					t.Errorf("writer %d AppendEvent %s: %v", idx, c.ID, err)
					return
				}
			}
		}(w)
	}
	// Concurrent explicit Backup() caller racing with local writes and the async worker.
	go func() {
		defer wg.Done()
		for range 8 {
			if err := bs.Backup(ctx); err != nil {
				t.Errorf("concurrent Backup: %v", err)
				return
			}
		}
	}()
	wg.Wait()

	if err := bs.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// Crash-consistency check: fail the next manifest commit after a new card is written.
	// The previous committed backup (24 cards) must remain 100% restorable!
	srv.setUploadHook(func(name string) int {
		if strings.HasSuffix(name, "backup-manifest.json") {
			return http.StatusInternalServerError
		}
		return 0
	})
	if _, err := bs.CreateCard(ctx, domain.CreateCard{Title: "Uncommitted Card"}); err != nil {
		t.Fatalf("CreateCard during manifest outage: %v", err)
	}
	if err := bs.Flush(ctx); err == nil {
		t.Fatal("expected Flush error while manifest uploads fail")
	}

	// Restore from GCS while the new manifest failed -> must cleanly restore the previous 24 cards.
	crashRestoreDir := filepath.Join(t.TempDir(), "crash-restored")
	if err := gcs.RestoreBackup(ctx, srv.client(t), "concurrent-board", crashRestoreDir, filepath.Join(crashRestoreDir, "settings.json")); err != nil {
		t.Fatalf("RestoreBackup after failed manifest commit: %v", err)
	}
	crashStore, err := localstore.New(crashRestoreDir, filepath.Join(crashRestoreDir, "settings.json"))
	if err != nil {
		t.Fatalf("open crash-restored store: %v", err)
	}
	cards, err := crashStore.ListFullCards(ctx)
	if err != nil || len(cards) != writers*cardsPerWriter {
		t.Fatalf("expected %d cards in previous consistent backup, got len=%d err=%v", writers*cardsPerWriter, len(cards), err)
	}

	// Recover GCS -> async worker retained dirty state and must flush the 25th card!
	srv.setUploadHook(nil)
	if err := bs.Flush(ctx); err != nil {
		t.Fatalf("Flush after recovery: %v", err)
	}
	if err := bs.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	finalRestoreDir := filepath.Join(t.TempDir(), "final-restored")
	finalStore, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:      finalRestoreDir,
		Objects:      srv.client(t),
		Prefix:       "concurrent-board",
		ForceRestore: true,
	})
	if err != nil {
		t.Fatalf("open final-restored store: %v", err)
	}
	finalCards, err := finalStore.ListFullCards(ctx)
	if err != nil || len(finalCards) != writers*cardsPerWriter+1 {
		t.Fatalf("expected %d cards after retry recovery, got len=%d err=%v", writers*cardsPerWriter+1, len(finalCards), err)
	}
}

func TestBackupAsyncFlushCancellationAndIdempotentClose(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-cancel")
	ctx := t.Context()

	blockCh := make(chan struct{})
	srv.setUploadHook(func(name string) int {
		<-blockCh
		return 0
	})

	bs, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir: filepath.Join(t.TempDir(), "data"),
		Objects: srv.client(t),
		Prefix:  "cancel-board",
		Async:   true,
	})
	if err != nil {
		t.Fatalf("NewBackupStore: %v", err)
	}
	if _, err := bs.CreateCard(ctx, domain.CreateCard{Title: "Slow Upload"}); err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	cancelCtx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	if err := bs.Flush(cancelCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on cancelled Flush, got %v", err)
	}

	// Unblock upload and verify Close succeeds and is idempotent.
	close(blockCh)
	if err := bs.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := bs.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestClientGetMissingGenerationFailsFast(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"board":{"columns":[]},"cards":{}}`))
	}))
	defer srv.Close()

	c, err := gcs.NewClient(gcs.ClientConfig{
		Bucket:     "missing-gen",
		Endpoint:   srv.URL,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, _, err := c.Get(t.Context(), "tabby/state.json"); err == nil || !strings.Contains(err.Error(), "X-Goog-Generation") {
		t.Fatalf("expected missing X-Goog-Generation error, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected single fail-fast GET, got %d", hits.Load())
	}
}

func TestBackupStoreInitialStartupSyncAndRestoreAndEmptyAutoRestore(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-startup-sync")
	ctx := t.Context()

	// 1. Seed a pre-existing local board BEFORE enabling BackupStore.
	existingDir := filepath.Join(t.TempDir(), "existing")
	existingSettings := filepath.Join(existingDir, "settings.json")
	ls, err := localstore.New(existingDir, existingSettings)
	if err != nil {
		t.Fatalf("localstore.New: %v", err)
	}
	if err := ls.SaveSettings(ctx, domain.Settings{Theme: "dark"}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	orig, err := ls.CreateCard(ctx, domain.CreateCard{Title: "Pre-existing Local Card"})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	// Open BackupStore without writing anything -> startup sync must mirror existing state immediately.
	bs, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:      existingDir,
		SettingsPath: existingSettings,
		Objects:      srv.client(t),
		Prefix:       "existing-board",
		Async:        false,
	})
	if err != nil {
		t.Fatalf("NewBackupStore: %v", err)
	}

	// Verify a fresh machine can immediately restore the pre-existing card without any post-open write.
	checkDir := filepath.Join(t.TempDir(), "check")
	if err := gcs.RestoreBackup(ctx, srv.client(t), "existing-board", checkDir, filepath.Join(checkDir, "settings.json")); err != nil {
		t.Fatalf("RestoreBackup after startup sync: %v", err)
	}
	checkStore, err := localstore.New(checkDir, filepath.Join(checkDir, "settings.json"))
	if err != nil {
		t.Fatalf("localstore.New checkDir: %v", err)
	}
	got, err := checkStore.GetCard(ctx, orig.ID)
	if err != nil || got.Title != "Pre-existing Local Card" {
		t.Fatalf("startup sync did not back up pre-existing card: %+v err=%v", got, err)
	}

	// 2. Test BackupStore.Restore() directly on a live BackupStore after local drift.
	if _, err := ls.CreateCard(ctx, domain.CreateCard{Title: "Unbacked Local Drift"}); err != nil {
		t.Fatalf("local drift CreateCard: %v", err)
	}
	if err := bs.Restore(ctx); err != nil {
		t.Fatalf("BackupStore.Restore: %v", err)
	}
	cards, err := bs.ListFullCards(ctx)
	if err != nil || len(cards) != 1 || cards[0].Title != "Pre-existing Local Card" {
		t.Fatalf("expected BackupStore.Restore to discard local drift and restore 1 card, got %+v err=%v", cards, err)
	}

	// 3. Test empty-bucket AutoRestore: fresh local dir + empty GCS prefix initializes cleanly and mirrors initial board.
	freshDir := filepath.Join(t.TempDir(), "fresh")
	freshBS, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:     freshDir,
		Objects:     srv.client(t),
		Prefix:      "brand-new-empty-prefix",
		AutoRestore: true,
		Async:       true,
	})
	if err != nil {
		t.Fatalf("NewBackupStore empty-bucket AutoRestore: %v", err)
	}
	if err := freshBS.Flush(ctx); err != nil {
		t.Fatalf("Flush empty-bucket initial backup: %v", err)
	}
	if err := freshBS.Close(); err != nil {
		t.Fatalf("Close freshBS: %v", err)
	}
	// Confirm the initial board was mirrored to the previously empty prefix.
	verifyDir := filepath.Join(t.TempDir(), "verify-empty")
	if err := gcs.RestoreBackup(ctx, srv.client(t), "brand-new-empty-prefix", verifyDir, filepath.Join(verifyDir, "settings.json")); err != nil {
		t.Fatalf("RestoreBackup from newly initialized prefix: %v", err)
	}
}

func TestRestoreBackupRollsBackWhenSettingsCommitFails(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-rollback")
	ctx := t.Context()

	// Create a remote backup containing settings.json and a card.
	srcDir := filepath.Join(t.TempDir(), "src")
	srcBS, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir: srcDir,
		Objects: srv.client(t),
		Prefix:  "rollback-backup",
	})
	if err != nil {
		t.Fatalf("NewBackupStore src: %v", err)
	}
	if err := srcBS.SaveSettings(ctx, domain.Settings{Theme: "dark"}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if _, err := srcBS.CreateCard(ctx, domain.CreateCard{Title: "Remote Card"}); err != nil {
		t.Fatalf("CreateCard remote: %v", err)
	}

	// Create an existing local board we expect to survive a failed restore unchanged.
	dstRoot := t.TempDir()
	dstDir := filepath.Join(dstRoot, "dst")
	dstStore, err := localstore.New(dstDir, filepath.Join(dstDir, "settings.json"))
	if err != nil {
		t.Fatalf("localstore.New dst: %v", err)
	}
	localCard, err := dstStore.CreateCard(ctx, domain.CreateCard{Title: "Keep Local Card"})
	if err != nil {
		t.Fatalf("CreateCard local: %v", err)
	}

	// Make settingsPath an existing directory so committing settings.json fails AFTER dataDir renames.
	badSettingsPath := filepath.Join(dstRoot, "settings-is-a-dir")
	if err := os.MkdirAll(badSettingsPath, 0o755); err != nil {
		t.Fatalf("MkdirAll badSettingsPath: %v", err)
	}
	if err := gcs.RestoreBackup(ctx, srv.client(t), "rollback-backup", dstDir, badSettingsPath); err == nil {
		t.Fatal("expected RestoreBackup to fail when settingsPath is a directory")
	}

	// Verify dataDir was rolled back cleanly to the pre-restore local state.
	gotCards, err := dstStore.ListFullCards(ctx)
	if err != nil || len(gotCards) != 1 || gotCards[0].ID != localCard.ID || gotCards[0].Title != "Keep Local Card" {
		t.Fatalf("expected rollback to preserve local board, got %+v err=%v", gotCards, err)
	}
}

func TestRemoteStoreAllMutations(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-remote-all")
	ctx := t.Context()

	s, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{
		Objects: srv.client(t),
		Prefix:  "full-coverage",
	})
	if err != nil {
		t.Fatalf("NewRemoteStore: %v", err)
	}
	if _, err := s.SaveBoard(ctx, domain.Board{Columns: customColumns()}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
	if rev, err := s.Revision(ctx); err != nil || rev != 2 {
		t.Fatalf("Revision = %d, err=%v", rev, err)
	}
	if ws, err := s.DiscoverWorkspaces(ctx); err != nil || len(ws) != 0 {
		t.Fatalf("DiscoverWorkspaces = %+v, err=%v", ws, err)
	}

	// Blob Put + StatBlob.
	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("remote-img")...)
	blob, err := s.PutBlob(ctx, "shot.png", bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	statRef, err := s.StatBlob(ctx, blob.BlobID)
	if err != nil || statRef.BlobID != blob.BlobID || statRef.SizeBytes != int64(len(pngBytes)) {
		t.Fatalf("StatBlob: %+v err=%v", statRef, err)
	}

	// Create two cards, one depending on the other.
	c1, err := s.CreateCard(ctx, domain.CreateCard{Title: "Card One", Column: "intake", Media: []domain.MediaRef{blob}})
	if err != nil {
		t.Fatalf("CreateCard c1: %v", err)
	}
	c2, err := s.CreateCard(ctx, domain.CreateCard{Title: "Card Two", Column: "intake", DependsOn: []string{c1.ID}})
	if err != nil {
		t.Fatalf("CreateCard c2: %v", err)
	}
	if len(c2.BlockedBy) != 1 || c2.BlockedBy[0] != c1.ID {
		t.Fatalf("expected c2 blocked by %s, got %v", c1.ID, c2.BlockedBy)
	}

	// ReorderColumn.
	if err := s.ReorderColumn(ctx, "intake", []string{c2.ID, c1.ID}); err != nil {
		t.Fatalf("ReorderColumn: %v", err)
	}
	summaries, err := s.ListCards(ctx, domain.CardFilter{Column: "intake", Limit: 2})
	if err != nil || len(summaries) != 2 || summaries[0].ID != c2.ID || summaries[1].ID != c1.ID {
		t.Fatalf("ListCards after ReorderColumn: %+v err=%v", summaries, err)
	}

	// UpdateCard + BaseRevision conflict.
	newTitle := "Card One Updated"
	paired := true
	tags := []string{"backend"}
	staleRev := uint64(1)
	if _, err := s.UpdateCard(ctx, domain.UpdateCard{ID: c1.ID, Title: &newTitle, BaseRevision: &staleRev}); !errors.Is(err, store.ErrRevisionConflict) {
		t.Fatalf("expected ErrRevisionConflict on stale BaseRevision, got %v", err)
	}
	updated, err := s.UpdateCard(ctx, domain.UpdateCard{
		ID: c1.ID, Title: &newTitle, Paired: &paired, Tags: &tags, BaseRevision: &c1.Revision,
	})
	if err != nil || updated.Title != newTitle || !updated.Paired || len(updated.Tags) != 1 {
		t.Fatalf("UpdateCard: %+v err=%v", updated, err)
	}

	// RemoveCardMedia.
	afterMedia, removedN, err := s.RemoveCardMedia(ctx, c1.ID, []string{blob.BlobID}, domain.AuthorHuman, false)
	if err != nil || removedN != 1 || len(afterMedia.Media) != 0 {
		t.Fatalf("RemoveCardMedia: removed=%d media=%v err=%v", removedN, afterMedia.Media, err)
	}

	// ClaimCard + SetLeaseBackendRunID + ReleaseClaim.
	if _, err := s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c1.ID}, ToColumn: "forge"}); err != nil {
		t.Fatalf("MoveCards to forge: %v", err)
	}
	claimed, err := s.ClaimCard(ctx, c1.ID, domain.RunLease{
		RunID: "run-1", ColumnID: "forge", Backend: "local", ExpiresAt: time.Now().UTC().Add(time.Minute),
	})
	if err != nil || claimed.ActiveRun == nil || claimed.ActiveRun.RunID != "run-1" {
		t.Fatalf("ClaimCard: %+v err=%v", claimed, err)
	}
	if err := s.SetLeaseBackendRunID(ctx, c1.ID, "run-1", "backend-42"); err != nil {
		t.Fatalf("SetLeaseBackendRunID: %v", err)
	}
	gotClaimed, err := s.GetCard(ctx, c1.ID)
	if err != nil || gotClaimed.ActiveRun == nil || gotClaimed.ActiveRun.BackendRunID != "backend-42" {
		t.Fatalf("GetCard after SetLeaseBackendRunID: %+v err=%v", gotClaimed.ActiveRun, err)
	}
	released, err := s.ReleaseClaim(ctx, c1.ID, "run-1")
	if err != nil || released.ActiveRun != nil {
		t.Fatalf("ReleaseClaim: %+v err=%v", released.ActiveRun, err)
	}

	// ArchiveCard + ListArchivedFullCards + UnarchiveCard.
	arch, err := s.ArchiveCard(ctx, c1.ID, domain.ArchiveAborted, "superseded", domain.AuthorHuman)
	if err != nil || !arch.Archived || arch.ArchiveOutcome != domain.ArchiveAborted {
		t.Fatalf("ArchiveCard: %+v err=%v", arch, err)
	}
	archList, err := s.ListArchivedFullCards(ctx)
	if err != nil || len(archList) != 1 || archList[0].ID != c1.ID {
		t.Fatalf("ListArchivedFullCards: %+v err=%v", archList, err)
	}
	unarch, err := s.UnarchiveCard(ctx, c1.ID, "shipped", domain.AuthorHuman)
	if err != nil || unarch.Archived || unarch.Column != "shipped" {
		t.Fatalf("UnarchiveCard: %+v err=%v", unarch, err)
	}

	// ArchiveColumn on marks_done column.
	archN, err := s.ArchiveColumn(ctx, "shipped", domain.AuthorHuman)
	if err != nil || archN != 1 {
		t.Fatalf("ArchiveColumn = %d, err=%v", archN, err)
	}

	// Move c2 to shipped, save RunDetail, ClearColumn, verify RunDetail removed.
	if _, err := s.MoveCards(ctx, domain.MoveCards{CardIDs: []string{c2.ID}, ToColumn: "shipped"}); err != nil {
		t.Fatalf("MoveCards c2 to shipped: %v", err)
	}
	if err := s.SaveRunDetail(ctx, domain.RunDetail{RunID: "r2", CardID: c2.ID, ColumnID: "shipped", Log: "done"}); err != nil {
		t.Fatalf("SaveRunDetail c2: %v", err)
	}
	clearedN, err := s.ClearColumn(ctx, "shipped")
	if err != nil || clearedN != 1 {
		t.Fatalf("ClearColumn = %d, err=%v", clearedN, err)
	}
	if _, err := s.GetRunDetail(ctx, c2.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected run detail deleted by ClearColumn, got %v", err)
	}

	// DeleteCard on c1 (and verify run detail removed).
	if err := s.SaveRunDetail(ctx, domain.RunDetail{RunID: "r1", CardID: c1.ID, ColumnID: "shipped", Log: "done"}); err != nil {
		t.Fatalf("SaveRunDetail c1: %v", err)
	}
	if err := s.DeleteCard(ctx, c1.ID); err != nil {
		t.Fatalf("DeleteCard c1: %v", err)
	}
	if _, err := s.GetCard(ctx, c1.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after DeleteCard, got %v", err)
	}
	if _, err := s.GetRunDetail(ctx, c1.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected run detail deleted by DeleteCard, got %v", err)
	}

	// DeleteWorkflow, ListTags + DeleteTag, DeletePrompt.
	if _, err := s.SaveWorkflow(ctx, domain.Workflow{Name: "temp-wf", Title: "Temp", Body: "body"}); err != nil {
		t.Fatalf("SaveWorkflow: %v", err)
	}
	if err := s.DeleteWorkflow(ctx, "temp-wf"); err != nil {
		t.Fatalf("DeleteWorkflow: %v", err)
	}
	if _, err := s.SaveTag(ctx, domain.TagDef{Name: "temp-tag", Color: "#abcdef"}); err != nil {
		t.Fatalf("SaveTag: %v", err)
	}
	tagsList, err := s.ListTags(ctx)
	if err != nil || len(tagsList) == 0 {
		t.Fatalf("ListTags: %+v err=%v", tagsList, err)
	}
	if err := s.DeleteTag(ctx, "temp-tag"); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	if _, err := s.SavePrompt(ctx, domain.Prompt{Name: "temp-prompt", Body: "hello"}, ""); err != nil {
		t.Fatalf("SavePrompt: %v", err)
	}
	if err := s.DeletePrompt(ctx, "temp-prompt"); err != nil {
		t.Fatalf("DeletePrompt: %v", err)
	}
}

func TestClientOpenRangeRequires206ForNonZeroStart(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Deliberately ignore Range header and respond with 200 OK.
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("0123456789"))
	}))
	t.Cleanup(ts.Close)

	c, err := gcs.NewClient(gcs.ClientConfig{
		Bucket:     "range-test",
		Endpoint:   ts.URL,
		HTTPClient: ts.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx := t.Context()

	// start=0 accepts 200 OK.
	rc, err := c.OpenRange(ctx, "blob", 0)
	if err != nil {
		t.Fatalf("OpenRange(0): %v", err)
	}
	_ = rc.Close()

	// start>0 must reject 200 OK and require 206 Partial Content.
	if rc, err := c.OpenRange(ctx, "blob", 4); err == nil {
		_ = rc.Close()
		t.Fatal("expected error when server returns 200 OK for non-zero Range offset")
	} else if !strings.Contains(err.Error(), "206") {
		t.Fatalf("expected 206 Partial Content error, got %v", err)
	}
}

func TestRemoteMoveCardsHydratesBlockedByAcrossBatch(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-batch-blocked")
	ctx := t.Context()
	s, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{Objects: srv.client(t), Prefix: "b"})
	if err != nil {
		t.Fatalf("NewRemoteStore: %v", err)
	}
	if _, err := s.SaveBoard(ctx, domain.Board{Columns: customColumns()}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
	prereq, err := s.CreateCard(ctx, domain.CreateCard{Title: "Prereq", Column: "intake"})
	if err != nil {
		t.Fatalf("CreateCard prereq: %v", err)
	}
	dep, err := s.CreateCard(ctx, domain.CreateCard{Title: "Dependent", Column: "intake", DependsOn: []string{prereq.ID}})
	if err != nil {
		t.Fatalf("CreateCard dep: %v", err)
	}
	// Move dependent BEFORE prerequisite in the same batch into marks_done column.
	moved, err := s.MoveCards(ctx, domain.MoveCards{
		CardIDs:  []string{dep.ID, prereq.ID},
		ToColumn: "shipped",
		Author:   domain.AuthorHuman,
	})
	if err != nil {
		t.Fatalf("MoveCards: %v", err)
	}
	if len(moved[0].BlockedBy) != 0 {
		t.Fatalf("expected dependent card BlockedBy to be empty after batch move, got %v", moved[0].BlockedBy)
	}
}

func TestRemoteReorderColumnIgnoresArchivedCards(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-reorder-archived")
	ctx := t.Context()
	s, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{Objects: srv.client(t), Prefix: "r"})
	if err != nil {
		t.Fatalf("NewRemoteStore: %v", err)
	}
	if _, err := s.SaveBoard(ctx, domain.Board{Columns: customColumns()}); err != nil {
		t.Fatalf("SaveBoard: %v", err)
	}
	c1, err := s.CreateCard(ctx, domain.CreateCard{Title: "Active", Column: "shipped"})
	if err != nil {
		t.Fatalf("CreateCard c1: %v", err)
	}
	c2, err := s.CreateCard(ctx, domain.CreateCard{Title: "ToArchive", Column: "shipped"})
	if err != nil {
		t.Fatalf("CreateCard c2: %v", err)
	}
	if _, err := s.ArchiveCard(ctx, c2.ID, domain.ArchiveCompleted, "done", domain.AuthorHuman); err != nil {
		t.Fatalf("ArchiveCard: %v", err)
	}
	if err := s.ReorderColumn(ctx, "shipped", []string{c1.ID}); err != nil {
		t.Fatalf("ReorderColumn with archived card in same column failed: %v", err)
	}
}

func TestBackupRetainsRetiredObjectsForConcurrentRestore(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-gc-grace")
	ctx := t.Context()
	dir := t.TempDir()
	bs, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:      dir,
		SettingsPath: filepath.Join(dir, "settings.json"),
		Objects:      srv.client(t),
		Prefix:       "grace",
		Async:        false,
	})
	if err != nil {
		t.Fatalf("NewBackupStore: %v", err)
	}
	c1, err := bs.CreateCard(ctx, domain.CreateCard{Title: "Snapshot v1"})
	if err != nil {
		t.Fatalf("CreateCard v1: %v", err)
	}
	// Capture the manifest hash references from v1.
	v1Raw, _, err := srv.client(t).Get(ctx, "grace/backup-manifest.json")
	if err != nil {
		t.Fatalf("Get v1 manifest: %v", err)
	}
	// Mutate card so its content hash changes and backup v2 commits.
	updatedTitle := "Snapshot v2"
	if _, err := bs.UpdateCard(ctx, domain.UpdateCard{ID: c1.ID, Title: &updatedTitle}); err != nil {
		t.Fatalf("UpdateCard v2: %v", err)
	}
	// Re-verify all objects referenced by v1 manifest are still readable (not immediately deleted).
	if srv.deletes.Load() != 0 {
		t.Fatalf("expected 0 immediate deletes during GC retention window, got %d", srv.deletes.Load())
	}
	// Overwrite manifest temporarily with v1Raw to simulate a concurrent restorer that read v1.
	if _, err := srv.client(t).Put(ctx, "grace/backup-manifest.json", "application/json", v1Raw, nil); err != nil {
		t.Fatalf("Put v1 manifest: %v", err)
	}
	restoreDir := t.TempDir()
	if err := gcs.RestoreBackup(ctx, srv.client(t), "grace", restoreDir, filepath.Join(restoreDir, "settings.json")); err != nil {
		t.Fatalf("concurrent RestoreBackup using previous manifest failed: %v", err)
	}
}

func TestManagerLiveSwitchBackupAndRestore(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-mgr")
	ctx := t.Context()
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	mgr, err := gcs.NewManager(ctx, gcs.ManagerConfig{
		DataDir:      dir,
		SettingsPath: settingsPath,
		SyncBackup:   true,
		ClientFactory: func(cc gcs.ClientConfig) (gcs.ObjectStore, error) {
			return gcs.NewClient(gcs.ClientConfig{
				Bucket:     cc.Bucket,
				Endpoint:   srv.server.URL,
				HTTPClient: srv.server.Client(),
			})
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	if st := mgr.Status(); st.Mode != domain.StorageModeLocal || st.SyncState != "local" {
		t.Fatalf("initial status = %+v, want local", st)
	}
	c1, err := mgr.CreateCard(ctx, domain.CreateCard{Title: "Local card"})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	// Switch live to GCS backup mode.
	st, err := mgr.Configure(ctx, domain.StorageConfig{
		Mode:   domain.StorageModeBackup,
		Bucket: "tabby-mgr",
		Prefix: "live",
	})
	if err != nil {
		t.Fatalf("Configure backup: %v", err)
	}
	if st.Mode != domain.StorageModeBackup || st.SyncState != "synced" {
		t.Fatalf("backup status = %+v", st)
	}
	// Verify settings.json persisted storage config.
	savedCfg, err := gcs.LoadSavedStorageConfig(settingsPath)
	if err != nil || savedCfg == nil || savedCfg.Mode != domain.StorageModeBackup || savedCfg.Bucket != "tabby-mgr" {
		t.Fatalf("LoadSavedStorageConfig = %+v err=%v", savedCfg, err)
	}

	// Trigger explicit BackupNow, then mutate local file on disk, then RestoreBackup.
	if _, err := mgr.BackupNow(ctx); err != nil {
		t.Fatalf("BackupNow: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cards", c1.ID+".md"), []byte("corrupted"), 0o644); err != nil {
		t.Fatalf("corrupt card file: %v", err)
	}
	if _, err := mgr.RestoreBackup(ctx); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	got, err := mgr.GetCard(ctx, c1.ID)
	if err != nil || got.Title != "Local card" {
		t.Fatalf("GetCard after restore = %+v err=%v", got, err)
	}

	// Switch live to GCS remote mode; BackupNow must reject outside backup mode.
	st, err = mgr.Configure(ctx, domain.StorageConfig{
		Mode:   domain.StorageModeRemote,
		Bucket: "tabby-mgr",
		Prefix: "remote-live",
	})
	if err != nil {
		t.Fatalf("Configure remote: %v", err)
	}
	if st.Mode != domain.StorageModeRemote || st.SyncState != "connected" {
		t.Fatalf("remote status = %+v", st)
	}
	if _, err := mgr.BackupNow(ctx); err == nil {
		t.Fatal("expected BackupNow error in remote mode")
	}
}

func TestStorageBucketAndEndpointValidation(t *testing.T) {
	badBuckets := []string{"", ".", "..", "a..b", "ab", "UPPERCASE", "bad/bucket", "bad\\bucket", "-leading", "trailing-"}
	for _, b := range badBuckets {
		if err := domain.ValidateGCSBucket(b); err == nil {
			t.Errorf("ValidateGCSBucket(%q) = nil, want error", b)
		}
		if _, err := gcs.NewClient(gcs.ClientConfig{Bucket: b, Endpoint: "http://127.0.0.1:4443"}); err == nil {
			t.Errorf("NewClient(bucket=%q) = nil, want error", b)
		}
	}
	goodBuckets := []string{"tabby-prod", "my.tabby_bucket-1", "abc"}
	for _, b := range goodBuckets {
		if err := domain.ValidateGCSBucket(b); err != nil {
			t.Errorf("ValidateGCSBucket(%q) = %v, want nil", b, err)
		}
	}

	badEndpoints := []string{
		"http://169.254.169.254",
		"http://169.254.169.254/computeMetadata/v1/",
		"http://10.0.0.1:8080",
		"https://evil.example.com",
		"http://storage.googleapis.com",
		"file:///etc/passwd",
		"http://user:pass@localhost:4443",
		"http://localhost:4443?foo=bar",
		"https://notgoogleapis.com",
		"https://..googleapis.com",
	}
	for _, ep := range badEndpoints {
		if err := domain.ValidateGCSEndpoint(ep); err == nil {
			t.Errorf("ValidateGCSEndpoint(%q) = nil, want error", ep)
		}
		if _, err := gcs.NewClient(gcs.ClientConfig{Bucket: "tabby-valid", Endpoint: ep}); err == nil {
			t.Errorf("NewClient(endpoint=%q) = nil, want error", ep)
		}
	}
	goodEndpoints := []string{
		"",
		"https://storage.googleapis.com",
		"https://storage.us-central1.rep.googleapis.com",
		"http://localhost:4443",
		"http://127.0.0.1:4443",
		"http://[::1]:4443",
		"https://127.0.0.1:4443",
	}
	for _, ep := range goodEndpoints {
		if err := domain.ValidateGCSEndpoint(ep); err != nil {
			t.Errorf("ValidateGCSEndpoint(%q) = %v, want nil", ep, err)
		}
	}
}

func TestManagerAsyncModeSwitchToLocalAndFailedConfigureRecovery(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-async-mgr")
	ctx := t.Context()
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	mgr, err := gcs.NewManager(ctx, gcs.ManagerConfig{
		DataDir:      dir,
		SettingsPath: settingsPath,
		SyncBackup:   false, // async mode
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	c1, err := mgr.CreateCard(ctx, domain.CreateCard{Title: "Survives failed configure"})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	// 1. Failing GCS endpoint in async backup mode must fail synchronously and leave local store intact.
	brokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	t.Cleanup(brokenSrv.Close)

	if _, err := mgr.Configure(ctx, domain.StorageConfig{
		Mode:     domain.StorageModeBackup,
		Bucket:   "tabby-async-mgr",
		Prefix:   "broken",
		Endpoint: brokenSrv.URL,
	}); err == nil {
		t.Fatal("expected Configure to fail synchronously when GCS backup endpoint returns 403")
	}
	if st := mgr.Status(); st.Mode != domain.StorageModeLocal {
		t.Fatalf("status after failed Configure = %+v, want local", st)
	}
	if got, err := mgr.GetCard(ctx, c1.ID); err != nil || got.Title != c1.Title {
		t.Fatalf("active store disrupted after failed Configure: got=%+v err=%v", got, err)
	}

	// 2. Valid async backup mode succeeds synchronously and mirrors state.
	st, err := mgr.Configure(ctx, domain.StorageConfig{
		Mode:     domain.StorageModeBackup,
		Bucket:   "tabby-async-mgr",
		Prefix:   "async-live",
		Endpoint: srv.server.URL,
	})
	if err != nil {
		t.Fatalf("Configure async backup: %v", err)
	}
	if st.Mode != domain.StorageModeBackup || st.SyncState != "synced" {
		t.Fatalf("async backup status = %+v", st)
	}

	// Write a second card in async mode, then switch back to local (which closes and flushes BackupStore).
	c2, err := mgr.CreateCard(ctx, domain.CreateCard{Title: "Async flushed card"})
	if err != nil {
		t.Fatalf("CreateCard c2: %v", err)
	}
	st, err = mgr.Configure(ctx, domain.StorageConfig{Mode: domain.StorageModeLocal})
	if err != nil {
		t.Fatalf("Configure back to local: %v", err)
	}
	if st.Mode != domain.StorageModeLocal || st.SyncState != "local" {
		t.Fatalf("status after switch to local = %+v", st)
	}
	savedCfg, err := gcs.LoadSavedStorageConfig(settingsPath)
	if err != nil || savedCfg == nil || savedCfg.Mode != domain.StorageModeLocal {
		t.Fatalf("LoadSavedStorageConfig after switch to local = %+v err=%v", savedCfg, err)
	}
	if _, err := mgr.BackupNow(ctx); err == nil {
		t.Fatal("expected BackupNow error after switching back to local")
	}
	// Verify async BackupStore flushed c2 before closing on switch to local.
	restoreDir := t.TempDir()
	if err := gcs.RestoreBackup(ctx, srv.client(t), "async-live", restoreDir, filepath.Join(restoreDir, "settings.json")); err != nil {
		t.Fatalf("RestoreBackup after switch to local: %v", err)
	}
	restoredStore, err := localstore.New(restoreDir, filepath.Join(restoreDir, "settings.json"))
	if err != nil {
		t.Fatalf("localstore.New restored: %v", err)
	}
	if got, err := restoredStore.GetCard(ctx, c2.ID); err != nil || got.Title != c2.Title {
		t.Fatalf("expected async BackupStore to flush c2 before closing, got=%+v err=%v", got, err)
	}
}

func TestManagerPreservesLocalSettingsOnRemoteFailureAndStripsRemoteStorage(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-remote-strip")
	ctx := t.Context()
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	mgr, err := gcs.NewManager(ctx, gcs.ManagerConfig{
		DataDir:      dir,
		SettingsPath: settingsPath,
		SyncBackup:   true,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	if err := mgr.SaveSettings(ctx, domain.Settings{Theme: "dark", ShowPrompts: true}); err != nil {
		t.Fatalf("SaveSettings local: %v", err)
	}

	// Switch to remote mode and save settings.
	if _, err := mgr.Configure(ctx, domain.StorageConfig{
		Mode:     domain.StorageModeRemote,
		Bucket:   "tabby-remote-strip",
		Prefix:   "shared",
		Endpoint: srv.server.URL,
	}); err != nil {
		t.Fatalf("Configure remote: %v", err)
	}
	if err := mgr.SaveSettings(ctx, domain.Settings{Theme: "dark", ShowPrompts: true}); err != nil {
		t.Fatalf("SaveSettings remote: %v", err)
	}

	// Shared remote settings.json must NOT contain host-local storage config.
	remoteRaw, _, err := srv.client(t).Get(ctx, "shared/settings.json")
	if err != nil {
		t.Fatalf("Get remote settings.json: %v", err)
	}
	var remoteSettings domain.Settings
	if err := json.Unmarshal(remoteRaw, &remoteSettings); err != nil {
		t.Fatalf("unmarshal remote settings.json: %v", err)
	}
	if remoteSettings.Storage != nil {
		t.Fatalf("expected host-local Storage to be stripped from shared remote settings.json, got %+v", remoteSettings.Storage)
	}

	// Shut down the fake GCS server so RemoteStore.GetSettings fails during Configure back to local.
	srv.server.Close()
	if _, err := mgr.Configure(ctx, domain.StorageConfig{Mode: domain.StorageModeLocal}); err != nil {
		t.Fatalf("Configure back to local while remote is down: %v", err)
	}
	gotSettings, err := mgr.GetSettings(ctx)
	if err != nil {
		t.Fatalf("GetSettings local: %v", err)
	}
	if gotSettings.Theme != "dark" || !gotSettings.ShowPrompts {
		t.Fatalf("expected local Theme=dark and ShowPrompts=true preserved on GetSettings error, got %+v", gotSettings)
	}
}

func TestManagerConcurrentConfigureSerialized(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-concurrent-cfg")
	ctx := t.Context()
	dir := t.TempDir()
	mgr, err := gcs.NewManager(ctx, gcs.ManagerConfig{
		DataDir:      dir,
		SettingsPath: filepath.Join(dir, "settings.json"),
		SyncBackup:   false,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				_, _ = mgr.Configure(ctx, domain.StorageConfig{
					Mode:     domain.StorageModeBackup,
					Bucket:   "tabby-concurrent-cfg",
					Prefix:   "race",
					Endpoint: srv.server.URL,
				})
			} else {
				_, _ = mgr.Configure(ctx, domain.StorageConfig{Mode: domain.StorageModeLocal})
			}
		}(i)
	}
	wg.Wait()
	if _, err := mgr.GetBoard(ctx); err != nil {
		t.Fatalf("GetBoard after concurrent Configure: %v", err)
	}
}

func TestManagerModeTransitionsAvoidSplitBrain(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-switch")
	ctx := t.Context()

	t.Run("fresh_local_to_backup_restores_existing_cloud_backup", func(t *testing.T) {
		// Machine A creates a card and backs it up to GCS.
		dirA := t.TempDir()
		mgrA, err := gcs.NewManager(ctx, gcs.ManagerConfig{
			DataDir:      dirA,
			SettingsPath: filepath.Join(dirA, "settings.json"),
			SyncBackup:   true,
		})
		if err != nil {
			t.Fatalf("NewManager A: %v", err)
		}
		defer func() { _ = mgrA.Close() }()

		c1, err := mgrA.CreateCard(ctx, domain.CreateCard{Title: "Cloud backup card"})
		if err != nil {
			t.Fatalf("CreateCard A: %v", err)
		}
		if _, err := mgrA.Configure(ctx, domain.StorageConfig{
			Mode:     domain.StorageModeBackup,
			Bucket:   "tabby-switch",
			Prefix:   "restore-guard",
			Endpoint: srv.server.URL,
		}); err != nil {
			t.Fatalf("Configure backup A: %v", err)
		}

		// Machine B starts fresh in local mode (creating an empty starter board.yaml),
		// then toggles Local -> Backup pointing at the same prefix. It must restore
		// Machine A's backup instead of overwriting it with an empty board.
		dirB := t.TempDir()
		mgrB, err := gcs.NewManager(ctx, gcs.ManagerConfig{
			DataDir:      dirB,
			SettingsPath: filepath.Join(dirB, "settings.json"),
			SyncBackup:   true,
		})
		if err != nil {
			t.Fatalf("NewManager B: %v", err)
		}
		defer func() { _ = mgrB.Close() }()

		if _, err := mgrB.Configure(ctx, domain.StorageConfig{
			Mode:     domain.StorageModeBackup,
			Bucket:   "tabby-switch",
			Prefix:   "restore-guard",
			Endpoint: srv.server.URL,
		}); err != nil {
			t.Fatalf("Configure backup B: %v", err)
		}
		got, err := mgrB.GetCard(ctx, c1.ID)
		if err != nil || got.Title != "Cloud backup card" {
			t.Fatalf("expected fresh local->backup to restore existing backup, got=%+v err=%v", got, err)
		}
	})

	t.Run("local_to_remote_seeds_empty_prefix_and_remote_to_local_snapshots_back", func(t *testing.T) {
		dir := t.TempDir()
		mgr, err := gcs.NewManager(ctx, gcs.ManagerConfig{
			DataDir:      dir,
			SettingsPath: filepath.Join(dir, "settings.json"),
			SyncBackup:   true,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer func() { _ = mgr.Close() }()

		ref, err := mgr.PutBlob(ctx, "note.txt", strings.NewReader("local attachment"))
		if err != nil {
			t.Fatalf("PutBlob local: %v", err)
		}
		c1, err := mgr.CreateCard(ctx, domain.CreateCard{
			Title:       "Seeded from local",
			Description: "Preserved across switch",
			Media:       []domain.MediaRef{ref},
		})
		if err != nil {
			t.Fatalf("CreateCard local: %v", err)
		}

		// Local -> Remote against a brand-new prefix seeds remote from local.
		if _, err := mgr.Configure(ctx, domain.StorageConfig{
			Mode:     domain.StorageModeRemote,
			Bucket:   "tabby-switch",
			Prefix:   "seed-and-return",
			Endpoint: srv.server.URL,
		}); err != nil {
			t.Fatalf("Configure remote: %v", err)
		}
		gotRemote, err := mgr.GetCard(ctx, c1.ID)
		if err != nil || gotRemote.Title != "Seeded from local" {
			t.Fatalf("expected local card seeded into new remote, got=%+v err=%v", gotRemote, err)
		}
		rc, _, err := mgr.OpenBlob(ctx, ref.BlobID)
		if err != nil {
			t.Fatalf("expected seeded blob in remote: %v", err)
		}
		blobData, _ := io.ReadAll(rc)
		_ = rc.Close()
		if string(blobData) != "local attachment" {
			t.Fatalf("seeded blob data = %q, want %q", string(blobData), "local attachment")
		}

		// Create a second card + blob while in Remote mode.
		ref2, err := mgr.PutBlob(ctx, "remote.txt", strings.NewReader("remote attachment"))
		if err != nil {
			t.Fatalf("PutBlob remote: %v", err)
		}
		c2, err := mgr.CreateCard(ctx, domain.CreateCard{
			Title: "Created while remote",
			Media: []domain.MediaRef{ref2},
		})
		if err != nil {
			t.Fatalf("CreateCard remote: %v", err)
		}

		// Remote -> Local snapshots latest remote board + blobs atomically to local disk.
		if _, err := mgr.Configure(ctx, domain.StorageConfig{Mode: domain.StorageModeLocal}); err != nil {
			t.Fatalf("Configure back to local: %v", err)
		}
		gotLocal, err := mgr.GetCard(ctx, c2.ID)
		if err != nil || gotLocal.Title != "Created while remote" {
			t.Fatalf("expected remote card snapshotted to local, got=%+v err=%v", gotLocal, err)
		}
		rc2, _, err := mgr.OpenBlob(ctx, ref2.BlobID)
		if err != nil {
			t.Fatalf("expected remote blob snapshotted to local: %v", err)
		}
		blobData2, _ := io.ReadAll(rc2)
		_ = rc2.Close()
		if string(blobData2) != "remote attachment" {
			t.Fatalf("snapshotted blob data = %q, want %q", string(blobData2), "remote attachment")
		}
	})

	t.Run("local_to_remote_joins_existing_remote_without_overwriting", func(t *testing.T) {
		// Pre-populate an existing shared remote board.
		existingRemote, err := gcs.NewRemoteStore(ctx, gcs.RemoteConfig{
			Objects: srv.client(t),
			Prefix:  "existing-shared",
		})
		if err != nil {
			t.Fatalf("NewRemoteStore: %v", err)
		}
		sharedCard, err := existingRemote.CreateCard(ctx, domain.CreateCard{Title: "Shared team card"})
		if err != nil {
			t.Fatalf("CreateCard shared: %v", err)
		}

		// A local machine with its own local card switches to that existing remote prefix.
		dir := t.TempDir()
		mgr, err := gcs.NewManager(ctx, gcs.ManagerConfig{
			DataDir:      dir,
			SettingsPath: filepath.Join(dir, "settings.json"),
			SyncBackup:   true,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer func() { _ = mgr.Close() }()
		if _, err := mgr.CreateCard(ctx, domain.CreateCard{Title: "Unrelated local card"}); err != nil {
			t.Fatalf("CreateCard local: %v", err)
		}

		if _, err := mgr.Configure(ctx, domain.StorageConfig{
			Mode:     domain.StorageModeRemote,
			Bucket:   "tabby-switch",
			Prefix:   "existing-shared",
			Endpoint: srv.server.URL,
		}); err != nil {
			t.Fatalf("Configure remote: %v", err)
		}
		got, err := mgr.GetCard(ctx, sharedCard.ID)
		if err != nil || got.Title != "Shared team card" {
			t.Fatalf("expected existing remote board to be preserved, got=%+v err=%v", got, err)
		}
	})
}

func TestManagerConfigureBacksUpUpdatedStorageSettings(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-settings-backup")
	ctx := t.Context()
	dir := t.TempDir()
	mgr, err := gcs.NewManager(ctx, gcs.ManagerConfig{
		DataDir:      dir,
		SettingsPath: filepath.Join(dir, "settings.json"),
		SyncBackup:   false,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer func() { _ = mgr.Close() }()

	if _, err := mgr.Configure(ctx, domain.StorageConfig{
		Mode:     domain.StorageModeBackup,
		Bucket:   "tabby-settings-backup",
		Prefix:   "settings-check",
		Endpoint: srv.server.URL,
	}); err != nil {
		t.Fatalf("Configure backup: %v", err)
	}

	// Restore into a fresh directory and verify the backed-up settings.json
	// contains the new backup StorageConfig.
	restoreDir := t.TempDir()
	restoreSettings := filepath.Join(restoreDir, "settings.json")
	if err := gcs.RestoreBackup(ctx, srv.client(t), "settings-check", restoreDir, restoreSettings); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	savedCfg, err := gcs.LoadSavedStorageConfig(restoreSettings)
	if err != nil {
		t.Fatalf("LoadSavedStorageConfig: %v", err)
	}
	if savedCfg == nil || savedCfg.Mode != domain.StorageModeBackup || savedCfg.Bucket != "tabby-settings-backup" || savedCfg.Prefix != "settings-check" {
		t.Fatalf("backed-up storage config = %+v, want backup/tabby-settings-backup/settings-check", savedCfg)
	}
}

type blockingObjectStore struct {
	gcs.ObjectStore
	blockWrites atomic.Bool
}

func (b *blockingObjectStore) Get(ctx context.Context, name string) ([]byte, int64, error) {
	if b.blockWrites.Load() {
		<-ctx.Done()
		return nil, 0, ctx.Err()
	}
	return b.ObjectStore.Get(ctx, name)
}

func (b *blockingObjectStore) Put(ctx context.Context, name, contentType string, data []byte, ifGenerationMatch *int64) (int64, error) {
	if b.blockWrites.Load() {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return b.ObjectStore.Put(ctx, name, contentType, data, ifGenerationMatch)
}

func TestBackupStoreCloseBoundedByTimeout(t *testing.T) {
	srv := newFakeGCSServer(t, "tabby-close-timeout")
	ctx := t.Context()
	dir := t.TempDir()
	obj := &blockingObjectStore{ObjectStore: srv.client(t)}

	bs, err := gcs.NewBackupStore(ctx, gcs.BackupConfig{
		DataDir:      dir,
		SettingsPath: filepath.Join(dir, "settings.json"),
		Objects:      obj,
		Prefix:       "timeout-test",
		Async:        true,
		CloseTimeout: 120 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewBackupStore: %v", err)
	}
	if err := bs.Flush(ctx); err != nil {
		t.Fatalf("initial Flush: %v", err)
	}

	// Block all subsequent GCS calls and trigger a dirty async write.
	obj.blockWrites.Store(true)
	if _, err := bs.CreateCard(ctx, domain.CreateCard{Title: "Will hang on flush"}); err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	start := time.Now()
	closeErr := bs.Close()
	elapsed := time.Since(start)

	if closeErr == nil {
		t.Fatalf("expected Close() to return timeout/cancel error when GCS hangs, got nil")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Close() took %v, expected bounded close near 120ms", elapsed)
	}
}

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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
)

func ageBlob(t *testing.T, dataDir, blobID string, age time.Duration) {
	t.Helper()
	ts := time.Now().UTC().Add(-age)
	dataPath := filepath.Join(dataDir, "blobs", blobID)
	metaPath := dataPath + ".json"
	if err := os.Chtimes(dataPath, ts, ts); err != nil {
		t.Fatalf("Chtimes(%s): %v", dataPath, err)
	}
	if err := os.Chtimes(metaPath, ts, ts); err != nil {
		t.Fatalf("Chtimes(%s): %v", metaPath, err)
	}
}

func TestSweepOrphanBlobs_RemoveMediaAndDeletedCardAndGraceWindow(t *testing.T) {
	s, dataDir, _ := newTestStore(t)
	ctx := context.Background()

	// Negative grace window must fail with ErrInvalidInput.
	if _, err := s.SweepOrphanBlobs(ctx, -time.Second); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for negative grace window, got %v", err)
	}

	// 1. Active card referencing blob via card.Media.
	cardMediaBlob, err := s.PutBlob(ctx, "card-media.txt", strings.NewReader("card media content"))
	if err != nil {
		t.Fatalf("PutBlob cardMediaBlob: %v", err)
	}
	c1, err := s.CreateCard(ctx, domain.CreateCard{
		Title: "Active Card",
		Media: []domain.MediaRef{cardMediaBlob},
	})
	if err != nil {
		t.Fatalf("CreateCard c1: %v", err)
	}

	// 2. Active card referencing blob via events.jsonl.
	eventMediaBlob, err := s.PutBlob(ctx, "event-media.txt", strings.NewReader("event media content"))
	if err != nil {
		t.Fatalf("PutBlob eventMediaBlob: %v", err)
	}
	if _, err := s.AppendEvent(ctx, c1.ID, domain.Event{
		Author: domain.AuthorHuman,
		Kind:   "commented",
		Body:   "attached in event",
		Media:  []domain.MediaRef{eventMediaBlob},
	}); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}

	// 3. Archived card referencing blobs via card.Media and events.jsonl.
	archCardBlob, err := s.PutBlob(ctx, "archived-card.txt", strings.NewReader("archived card media"))
	if err != nil {
		t.Fatalf("PutBlob archCardBlob: %v", err)
	}
	archEventBlob, err := s.PutBlob(ctx, "archived-event.txt", strings.NewReader("archived event media"))
	if err != nil {
		t.Fatalf("PutBlob archEventBlob: %v", err)
	}
	cArch, err := s.CreateCard(ctx, domain.CreateCard{
		Title: "Archived Card",
		Media: []domain.MediaRef{archCardBlob},
	})
	if err != nil {
		t.Fatalf("CreateCard cArch: %v", err)
	}
	if _, err := s.AppendEvent(ctx, cArch.ID, domain.Event{
		Author: domain.AuthorHuman,
		Kind:   "commented",
		Body:   "archived event attachment",
		Media:  []domain.MediaRef{archEventBlob},
	}); err != nil {
		t.Fatalf("AppendEvent cArch: %v", err)
	}
	if _, err := s.ArchiveCard(ctx, cArch.ID, domain.ArchiveCompleted, "done", domain.AuthorHuman); err != nil {
		t.Fatalf("ArchiveCard: %v", err)
	}

	// 4. Orphan created via RemoveCardMedia.
	removedBlob, err := s.PutBlob(ctx, "removed.txt", strings.NewReader("to be removed via remove_media"))
	if err != nil {
		t.Fatalf("PutBlob removedBlob: %v", err)
	}
	if _, err := s.AppendEvent(ctx, c1.ID, domain.Event{
		Author: domain.AuthorHuman,
		Kind:   "commented",
		Body:   "temp attachment",
		Media:  []domain.MediaRef{removedBlob},
	}); err != nil {
		t.Fatalf("AppendEvent removedBlob: %v", err)
	}
	if _, removedCount, err := s.RemoveCardMedia(ctx, c1.ID, []string{removedBlob.BlobID}, domain.AuthorHuman, false); err != nil || removedCount != 1 {
		t.Fatalf("RemoveCardMedia: count=%d err=%v", removedCount, err)
	}

	// 5. Orphan created via DeleteCard.
	deletedCardBlob, err := s.PutBlob(ctx, "deleted-card.txt", strings.NewReader("to be orphaned by card delete"))
	if err != nil {
		t.Fatalf("PutBlob deletedCardBlob: %v", err)
	}
	cDel, err := s.CreateCard(ctx, domain.CreateCard{
		Title: "Deleted Card",
		Media: []domain.MediaRef{deletedCardBlob},
	})
	if err != nil {
		t.Fatalf("CreateCard cDel: %v", err)
	}
	if err := s.DeleteCard(ctx, cDel.ID); err != nil {
		t.Fatalf("DeleteCard: %v", err)
	}

	// 6. Fresh in-flight upload (not yet attached to any card).
	inFlightBlob, err := s.PutBlob(ctx, "inflight.txt", strings.NewReader("fresh upload within grace window"))
	if err != nil {
		t.Fatalf("PutBlob inFlightBlob: %v", err)
	}

	// Age all referenced blobs and both true orphans past the 15m grace window;
	// keep inFlightBlob fresh.
	for _, id := range []string{
		cardMediaBlob.BlobID,
		eventMediaBlob.BlobID,
		archCardBlob.BlobID,
		archEventBlob.BlobID,
		removedBlob.BlobID,
		deletedCardBlob.BlobID,
	} {
		ageBlob(t, dataDir, id, 2*time.Hour)
	}

	// Sweep with 15-minute grace window: reclaims only the 2 aged orphans,
	// skips the fresh in-flight blob, and preserves all 4 referenced blobs.
	res, err := s.SweepOrphanBlobs(ctx, store.DefaultBlobGCGraceWindow)
	if err != nil {
		t.Fatalf("SweepOrphanBlobs(15m): %v", err)
	}
	if res.ScannedBlobs != 7 || res.ReferencedBlobs != 4 || res.GraceSkipped != 1 || res.DeletedBlobs != 2 {
		t.Fatalf("unexpected GC result: %+v", res)
	}
	if res.ReclaimedBytes <= 0 {
		t.Fatalf("expected positive ReclaimedBytes, got %d", res.ReclaimedBytes)
	}
	if !slices.Contains(res.DeletedIDs, removedBlob.BlobID) || !slices.Contains(res.DeletedIDs, deletedCardBlob.BlobID) {
		t.Fatalf("unexpected DeletedIDs: %v", res.DeletedIDs)
	}

	// Verify deleted blobs and their .json sidecars are gone.
	for _, id := range []string{removedBlob.BlobID, deletedCardBlob.BlobID} {
		if _, err := s.StatBlob(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("expected orphan %s to be deleted, StatBlob err=%v", id, err)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "blobs", id+".json")); !os.IsNotExist(err) {
			t.Fatalf("expected orphan sidecar %s.json to be deleted, err=%v", id, err)
		}
	}

	// Verify all referenced blobs and the fresh in-flight blob still exist.
	for _, id := range []string{
		cardMediaBlob.BlobID,
		eventMediaBlob.BlobID,
		archCardBlob.BlobID,
		archEventBlob.BlobID,
		inFlightBlob.BlobID,
	} {
		if _, err := s.StatBlob(ctx, id); err != nil {
			t.Fatalf("expected blob %s to be preserved, StatBlob err=%v", id, err)
		}
	}

	// Sweep with 0 grace window reclaims the unreferenced inFlightBlob immediately
	// while still preserving all 4 referenced blobs.
	res2, err := s.SweepOrphanBlobs(ctx, 0)
	if err != nil {
		t.Fatalf("SweepOrphanBlobs(0): %v", err)
	}
	if res2.ScannedBlobs != 5 || res2.ReferencedBlobs != 4 || res2.GraceSkipped != 0 || res2.DeletedBlobs != 1 {
		t.Fatalf("unexpected second GC result: %+v", res2)
	}
	if _, err := s.StatBlob(ctx, inFlightBlob.BlobID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected inFlightBlob to be reclaimed with 0 grace, err=%v", err)
	}
	for _, id := range []string{cardMediaBlob.BlobID, eventMediaBlob.BlobID, archCardBlob.BlobID, archEventBlob.BlobID} {
		if _, err := s.StatBlob(ctx, id); err != nil {
			t.Fatalf("expected referenced blob %s preserved after 0-grace sweep: %v", id, err)
		}
	}
}

func TestSweepOrphanBlobs_SharedContentAddressedBlobs(t *testing.T) {
	s, dataDir, _ := newTestStore(t)
	ctx := context.Background()

	payload := []byte("shared content-addressed attachment bytes across three cards")
	ref1, err := s.PutBlob(ctx, "shared-a.txt", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("PutBlob 1: %v", err)
	}
	ref2, err := s.PutBlob(ctx, "shared-b.txt", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("PutBlob 2: %v", err)
	}
	if ref1.BlobID != ref2.BlobID {
		t.Fatalf("expected identical content-addressed blob ID, got %s vs %s", ref1.BlobID, ref2.BlobID)
	}

	// Attach the shared blob to Card A (card.Media), Card B (events.jsonl), and Card C (archived).
	cardA, err := s.CreateCard(ctx, domain.CreateCard{Title: "Card A", Media: []domain.MediaRef{ref1}})
	if err != nil {
		t.Fatalf("CreateCard A: %v", err)
	}
	cardB, err := s.CreateCard(ctx, domain.CreateCard{Title: "Card B"})
	if err != nil {
		t.Fatalf("CreateCard B: %v", err)
	}
	if _, err := s.AppendEvent(ctx, cardB.ID, domain.Event{
		Author: domain.AuthorHuman, Kind: "commented", Body: "shared ref", Media: []domain.MediaRef{ref2},
	}); err != nil {
		t.Fatalf("AppendEvent B: %v", err)
	}
	cardC, err := s.CreateCard(ctx, domain.CreateCard{Title: "Card C", Media: []domain.MediaRef{ref1}})
	if err != nil {
		t.Fatalf("CreateCard C: %v", err)
	}
	if _, err := s.ArchiveCard(ctx, cardC.ID, domain.ArchiveCompleted, "archived with shared blob", domain.AuthorHuman); err != nil {
		t.Fatalf("ArchiveCard C: %v", err)
	}

	ageBlob(t, dataDir, ref1.BlobID, 2*time.Hour)

	// Remove from Card A: still referenced by Card B and archived Card C.
	if _, _, err := s.RemoveCardMedia(ctx, cardA.ID, []string{ref1.BlobID}, domain.AuthorHuman, false); err != nil {
		t.Fatalf("RemoveCardMedia A: %v", err)
	}
	res, err := s.SweepOrphanBlobs(ctx, 0)
	if err != nil {
		t.Fatalf("SweepOrphanBlobs after removing from A: %v", err)
	}
	if res.DeletedBlobs != 0 || res.ReferencedBlobs != 1 {
		t.Fatalf("shared blob must never be deleted while referenced by B and C: %+v", res)
	}
	if _, err := s.StatBlob(ctx, ref1.BlobID); err != nil {
		t.Fatalf("shared blob missing after removing from A: %v", err)
	}

	// Delete Card B: still referenced by archived Card C.
	if err := s.DeleteCard(ctx, cardB.ID); err != nil {
		t.Fatalf("DeleteCard B: %v", err)
	}
	res, err = s.SweepOrphanBlobs(ctx, 0)
	if err != nil {
		t.Fatalf("SweepOrphanBlobs after deleting B: %v", err)
	}
	if res.DeletedBlobs != 0 || res.ReferencedBlobs != 1 {
		t.Fatalf("shared blob must never be deleted while referenced by archived card C: %+v", res)
	}
	if _, err := s.StatBlob(ctx, ref1.BlobID); err != nil {
		t.Fatalf("shared blob missing while archived card C references it: %v", err)
	}

	// Delete archived Card C: ref count drops to 0, so the blob is now reclaimed.
	if err := s.DeleteCard(ctx, cardC.ID); err != nil {
		t.Fatalf("DeleteCard C: %v", err)
	}
	res, err = s.SweepOrphanBlobs(ctx, 0)
	if err != nil {
		t.Fatalf("SweepOrphanBlobs after deleting C: %v", err)
	}
	if res.DeletedBlobs != 1 || res.ReferencedBlobs != 0 {
		t.Fatalf("expected shared blob reclaimed once all 3 cards release it, got %+v", res)
	}
	if _, err := s.StatBlob(ctx, ref1.BlobID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected shared blob deleted, StatBlob err=%v", err)
	}
}

func TestSweepOrphanBlobs_ReuploadRefreshesGraceWindow(t *testing.T) {
	s, dataDir, _ := newTestStore(t)
	ctx := context.Background()

	payload := []byte("previously orphaned payload re-uploaded later")
	ref1, err := s.PutBlob(ctx, "reuse.txt", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("PutBlob 1: %v", err)
	}
	ageBlob(t, dataDir, ref1.BlobID, 2*time.Hour)

	// Re-uploading the exact same bytes refreshes the blob's mtime so a concurrent
	// sweep with a grace window will not delete it before the caller attaches it.
	ref2, err := s.PutBlob(ctx, "reuse.txt", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("PutBlob 2: %v", err)
	}
	if ref2.BlobID != ref1.BlobID {
		t.Fatalf("expected deduped blob ID %s, got %s", ref1.BlobID, ref2.BlobID)
	}

	res, err := s.SweepOrphanBlobs(ctx, store.DefaultBlobGCGraceWindow)
	if err != nil {
		t.Fatalf("SweepOrphanBlobs: %v", err)
	}
	if res.DeletedBlobs != 0 || res.GraceSkipped != 1 {
		t.Fatalf("expected re-uploaded blob protected by refreshed grace window, got %+v", res)
	}
	if _, err := s.StatBlob(ctx, ref1.BlobID); err != nil {
		t.Fatalf("expected re-uploaded blob to remain on disk: %v", err)
	}
}

func TestSweepOrphanBlobs_ConcurrentUploadsAndSweeps(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()

	card, err := s.CreateCard(ctx, domain.CreateCard{Title: "Concurrent Upload Target"})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	const (
		uploadWorkers = 8
		sweepWorkers  = 4
		itemsPerLoop  = 6
	)

	var (
		wg            sync.WaitGroup
		mu            sync.Mutex
		attachedBlobs []domain.MediaRef
		orphanBlobs   []string
	)

	// Upload workers concurrently stream blobs, attach half to the card, and
	// leave the other half unreferenced while sweepers run continuously.
	for w := range uploadWorkers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := range itemsPerLoop {
				payload := fmt.Sprintf("worker-%d-item-%d-attached-payload", workerID, i)
				ref, err := s.PutBlob(ctx, fmt.Sprintf("w%d-i%d.txt", workerID, i), strings.NewReader(payload))
				if err != nil {
					t.Errorf("PutBlob attached: %v", err)
					return
				}
				if _, err := s.AppendEvent(ctx, card.ID, domain.Event{
					Author: domain.AuthorAgent,
					Kind:   "commented",
					Body:   fmt.Sprintf("attach %d-%d", workerID, i),
					Media:  []domain.MediaRef{ref},
				}); err != nil {
					t.Errorf("AppendEvent: %v", err)
					return
				}
				mu.Lock()
				attachedBlobs = append(attachedBlobs, ref)
				mu.Unlock()

				orphanPayload := fmt.Sprintf("worker-%d-item-%d-orphan-payload", workerID, i)
				orphanRef, err := s.PutBlob(ctx, fmt.Sprintf("orphan-%d-%d.txt", workerID, i), strings.NewReader(orphanPayload))
				if err != nil {
					t.Errorf("PutBlob orphan: %v", err)
					return
				}
				mu.Lock()
				orphanBlobs = append(orphanBlobs, orphanRef.BlobID)
				mu.Unlock()
			}
		}(w)
	}

	// Sweep workers concurrently run GC with the grace window during active uploads.
	for range sweepWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range itemsPerLoop {
				if _, err := s.SweepOrphanBlobs(ctx, store.DefaultBlobGCGraceWindow); err != nil {
					t.Errorf("SweepOrphanBlobs: %v", err)
					return
				}
			}
		}()
	}

	wg.Wait()

	// Every attached blob must be intact and readable; run a 0-grace sweep to
	// reclaim all unreferenced orphans and verify referenced blobs stay 100% intact.
	res, err := s.SweepOrphanBlobs(ctx, 0)
	if err != nil {
		t.Fatalf("final SweepOrphanBlobs(0): %v", err)
	}
	if res.ReferencedBlobs != len(attachedBlobs) {
		t.Fatalf("expected %d referenced blobs, got %d (%+v)", len(attachedBlobs), res.ReferencedBlobs, res)
	}
	if res.DeletedBlobs != len(orphanBlobs) {
		t.Fatalf("expected %d deleted orphan blobs, got %d (%+v)", len(orphanBlobs), res.DeletedBlobs, res)
	}

	for _, ref := range attachedBlobs {
		rc, _, err := s.OpenBlob(ctx, ref.BlobID)
		if err != nil {
			t.Fatalf("OpenBlob(%s) failed after concurrent GC: %v", ref.BlobID, err)
		}
		data, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil || int64(len(data)) != ref.SizeBytes {
			t.Fatalf("blob %s corrupted: len=%d want=%d err=%v", ref.BlobID, len(data), ref.SizeBytes, readErr)
		}
	}
	for _, id := range orphanBlobs {
		if _, err := s.StatBlob(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("expected orphan %s deleted after 0-grace sweep, err=%v", id, err)
		}
	}
}

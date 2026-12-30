// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/danicat/tabby/internal/backend"
	localstore "github.com/danicat/tabby/internal/store/local"
)

type uploadTestBackend struct{}

func (uploadTestBackend) Name() string                              { return "stub" }
func (uploadTestBackend) HealthCheck(context.Context, string) error { return nil }
func (uploadTestBackend) Start(context.Context, backend.RunSpec) (backend.RunHandle, error) {
	return nil, errors.New("not implemented")
}
func (uploadTestBackend) Cancel(context.Context, string) error        { return nil }
func (uploadTestBackend) Probe(context.Context, string) (bool, error) { return false, nil }

func newUploadTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	uploadDir := filepath.Join(dir, "uploads")
	repo, err := localstore.New(dir, filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{
		Repo:      repo,
		Backend:   uploadTestBackend{},
		UploadDir: uploadDir,
		AppHTML:   []byte("<!doctype html><html></html>"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, uploadDir
}

func TestHandleAppUploadMediaConcurrentLimit(t *testing.T) {
	srv, uploadDir := newUploadTestServer(t)
	ctx := t.Context()
	pngHeader := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', '0', '1', '2', '3'}
	chunkB64 := base64.StdEncoding.EncodeToString(pngHeader)

	var uploadIDs []string
	for i := range maxConcurrentUploads {
		res, out, err := srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
			FileName:    "shot.png",
			ChunkIndex:  0,
			TotalChunks: 2,
			ChunkBase64: chunkB64,
		})
		if err != nil || res.IsError || out.UploadID == "" || out.Done {
			t.Fatalf("staged upload %d failed: err=%v res=%+v out=%+v", i, err, res, out)
		}
		uploadIDs = append(uploadIDs, out.UploadID)
	}

	// Exceeding maxConcurrentUploads must fail without creating an extra temp file.
	res, _, err := srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		FileName:    "overflow.png",
		ChunkIndex:  0,
		TotalChunks: 2,
		ChunkBase64: chunkB64,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected error when exceeding maxConcurrentUploads")
	}
	entries, err := os.ReadDir(uploadDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != maxConcurrentUploads {
		t.Fatalf("expected %d temp files in uploadDir, got %d", maxConcurrentUploads, len(entries))
	}

	// Single-chunk upload (no persistent staging) should still succeed and leave no extra temp file.
	res, out, err := srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		FileName:    "single.png",
		ChunkIndex:  0,
		TotalChunks: 1,
		ChunkBase64: chunkB64,
	})
	if err != nil || res.IsError || !out.Done || out.Media == nil {
		t.Fatalf("single-chunk upload failed: err=%v res=%+v out=%+v", err, res, out)
	}
	entries, _ = os.ReadDir(uploadDir)
	if len(entries) != maxConcurrentUploads {
		t.Fatalf("expected %d temp files after single-chunk upload, got %d", maxConcurrentUploads, len(entries))
	}

	// Completing one staged upload frees a slot so a new multi-chunk upload succeeds.
	res, out, err = srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		UploadID:    uploadIDs[0],
		ChunkIndex:  1,
		TotalChunks: 2,
		ChunkBase64: base64.StdEncoding.EncodeToString([]byte("4567")),
	})
	if err != nil || res.IsError || !out.Done {
		t.Fatalf("completing staged upload failed: err=%v res=%+v out=%+v", err, res, out)
	}

	res, out, err = srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		FileName:    "replacement.png",
		ChunkIndex:  0,
		TotalChunks: 2,
		ChunkBase64: chunkB64,
	})
	if err != nil || res.IsError || out.UploadID == "" {
		t.Fatalf("expected new upload to succeed after freeing slot: err=%v res=%+v out=%+v", err, res, out)
	}
}

func TestHandleAppUploadMediaMultiChunkStreamingCommit(t *testing.T) {
	srv, uploadDir := newUploadTestServer(t)
	ctx := t.Context()

	// TotalChunks > 50 (the old 25 MiB cap) is accepted cleanly.
	res, out, err := srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		FileName:    "report.txt",
		ChunkIndex:  0,
		TotalChunks: 60,
		ChunkBase64: base64.StdEncoding.EncodeToString([]byte("chunk0")),
	})
	if err != nil || res.IsError || out.UploadID == "" || out.Done {
		t.Fatalf("expected >50 total_chunks upload to stage cleanly: err=%v res=%+v out=%+v", err, res, out)
	}
	srv.uploadMu.Lock()
	srv.abortUploadLocked(out.UploadID)
	srv.uploadMu.Unlock()

	// Multi-chunk commit stores the blob and removes the temporary staging file.
	res, out, err = srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		FileName:    "notes.md",
		ChunkIndex:  0,
		TotalChunks: 2,
		ChunkBase64: base64.StdEncoding.EncodeToString([]byte("# Hello\n")),
	})
	if err != nil || res.IsError || out.UploadID == "" {
		t.Fatalf("chunk 0 failed: err=%v res=%+v out=%+v", err, res, out)
	}
	res, out, err = srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		UploadID:    out.UploadID,
		ChunkIndex:  1,
		TotalChunks: 2,
		ChunkBase64: base64.StdEncoding.EncodeToString([]byte("World\n")),
	})
	if err != nil || res.IsError || !out.Done || out.Media == nil || out.Media.SizeBytes != 14 {
		t.Fatalf("chunk 1 commit failed: err=%v res=%+v out=%+v", err, res, out)
	}
	entries, _ := os.ReadDir(uploadDir)
	if len(entries) != 0 {
		t.Fatalf("expected upload staging dir clean after commit, got %d files", len(entries))
	}
}

func TestHandleAppUploadMediaStalePruningAndReaper(t *testing.T) {
	srv, uploadDir := newUploadTestServer(t)
	ctx := t.Context()
	chunkB64 := base64.StdEncoding.EncodeToString([]byte("stale-data"))

	// Stage an upload and backdate it past uploadStaleTTL.
	res, out, err := srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		FileName:    "old.bin",
		ChunkIndex:  0,
		TotalChunks: 2,
		ChunkBase64: chunkB64,
	})
	if err != nil || res.IsError || out.UploadID == "" {
		t.Fatalf("stage upload failed: err=%v res=%+v", err, res)
	}
	srv.uploadMu.Lock()
	srv.uploads[out.UploadID].createdAt = time.Now().UTC().Add(-uploadStaleTTL - time.Second)
	srv.uploadMu.Unlock()

	// Appending chunk 1 to an expired upload must prune it and reject.
	res, _, err = srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		UploadID:    out.UploadID,
		ChunkIndex:  1,
		TotalChunks: 2,
		ChunkBase64: chunkB64,
	})
	if err != nil || !res.IsError {
		t.Fatalf("expected expired upload append to fail, got err=%v res=%+v", err, res)
	}
	if entries, _ := os.ReadDir(uploadDir); len(entries) != 0 {
		t.Fatalf("expected expired upload temp file to be pruned, found %d", len(entries))
	}

	// Stage two uploads: one expired, one fresh; verify reapStaleUploads cleans up only the expired one.
	_, expiredOut, _ := srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		FileName:    "expired.bin",
		ChunkIndex:  0,
		TotalChunks: 2,
		ChunkBase64: chunkB64,
	})
	_, freshOut, _ := srv.handleAppUploadMedia(ctx, nil, AppUploadMediaInput{
		FileName:    "fresh.bin",
		ChunkIndex:  0,
		TotalChunks: 2,
		ChunkBase64: chunkB64,
	})
	srv.uploadMu.Lock()
	srv.uploads[expiredOut.UploadID].createdAt = time.Now().UTC().Add(-uploadStaleTTL - time.Second)
	srv.uploadMu.Unlock()

	srv.reapStaleUploads()

	srv.uploadMu.Lock()
	_, hasExpired := srv.uploads[expiredOut.UploadID]
	_, hasFresh := srv.uploads[freshOut.UploadID]
	hasReaper := srv.uploadReaper != nil
	srv.uploadMu.Unlock()

	if hasExpired {
		t.Fatal("expected expired upload to be reaped")
	}
	if !hasFresh {
		t.Fatal("expected fresh upload to remain staged")
	}
	if !hasReaper {
		t.Fatal("expected reaper timer to be rescheduled while fresh upload remains")
	}
	if entries, _ := os.ReadDir(uploadDir); len(entries) != 1 {
		t.Fatalf("expected 1 remaining temp file in uploadDir, got %d", len(entries))
	}
}

func TestHandleAppSaveMedia(t *testing.T) {
	srv, _ := newUploadTestServer(t)
	ctx := t.Context()

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)

	payload := []byte("# Audit Report\n\nAll checks passed.\n")
	ref, err := srv.repo.PutBlob(ctx, "report.md", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}

	// First save lands in ~/Downloads/report.md.
	res, out1, err := srv.handleAppSaveMedia(ctx, nil, AppSaveMediaInput{
		BlobID:   ref.BlobID,
		FileName: "../evil/report.md",
	})
	if err != nil || res.IsError {
		t.Fatalf("first save failed: err=%v res=%+v", err, res)
	}
	want1 := filepath.Join(fakeHome, "Downloads", "report.md")
	if out1.SavedPath != want1 || out1.SizeBytes != int64(len(payload)) {
		t.Fatalf("unexpected first save output: %+v (want path %q)", out1, want1)
	}
	gotBytes, err := os.ReadFile(out1.SavedPath)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("saved file mismatch: err=%v data=%q", err, string(gotBytes))
	}

	// Second save disambiguates to report (1).md without overwriting.
	res, out2, err := srv.handleAppSaveMedia(ctx, nil, AppSaveMediaInput{
		BlobID:   ref.BlobID,
		FileName: "report.md",
	})
	if err != nil || res.IsError {
		t.Fatalf("second save failed: err=%v res=%+v", err, res)
	}
	want2 := filepath.Join(fakeHome, "Downloads", "report (1).md")
	if out2.SavedPath != want2 {
		t.Fatalf("expected disambiguated path %q, got %q", want2, out2.SavedPath)
	}

	// Outside $HOME and sensitive credential directories are rejected.
	outsideDir := t.TempDir()
	res, _, err = srv.handleAppSaveMedia(ctx, nil, AppSaveMediaInput{
		BlobID:  ref.BlobID,
		SaveDir: outsideDir,
	})
	if err != nil || !res.IsError {
		t.Fatalf("expected outside-$HOME save_dir to fail, got err=%v res=%+v", err, res)
	}
	res, _, err = srv.handleAppSaveMedia(ctx, nil, AppSaveMediaInput{
		BlobID:  ref.BlobID,
		SaveDir: filepath.Join(fakeHome, ".ssh"),
	})
	if err != nil || !res.IsError {
		t.Fatalf("expected ~/.ssh save_dir to fail, got err=%v res=%+v", err, res)
	}
}

func TestHandleAppListDirs(t *testing.T) {
	srv, _ := newUploadTestServer(t)
	ctx := t.Context()

	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)

	if err := os.MkdirAll(filepath.Join(fakeHome, "Downloads", "Reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, "Projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Default dir opens ~/Downloads when present.
	res, out, err := srv.handleAppListDirs(ctx, nil, AppListDirsInput{})
	if err != nil || res.IsError {
		t.Fatalf("default list_dirs failed: err=%v res=%+v", err, res)
	}
	if out.CurrentDir != filepath.Join(fakeHome, "Downloads") || out.ParentDir != fakeHome {
		t.Fatalf("unexpected default dirs: %+v", out)
	}
	if len(out.Dirs) != 1 || out.Dirs[0].Name != "Reports" {
		t.Fatalf("expected [Reports], got %+v", out.Dirs)
	}

	// Home dir hides hidden folders (.ssh) and has no parent_dir above $HOME.
	res, homeOut, err := srv.handleAppListDirs(ctx, nil, AppListDirsInput{Dir: fakeHome})
	if err != nil || res.IsError {
		t.Fatalf("home list_dirs failed: err=%v res=%+v", err, res)
	}
	if homeOut.ParentDir != "" {
		t.Fatalf("expected empty parent_dir at $HOME, got %q", homeOut.ParentDir)
	}
	for _, d := range homeOut.Dirs {
		if d.Name == ".ssh" {
			t.Fatal("hidden .ssh folder must not be listed")
		}
	}

	// Outside $HOME and ~/.ssh are rejected.
	if res, _, _ := srv.handleAppListDirs(ctx, nil, AppListDirsInput{Dir: t.TempDir()}); !res.IsError {
		t.Fatal("expected outside-$HOME dir to fail")
	}
	if res, _, _ := srv.handleAppListDirs(ctx, nil, AppListDirsInput{Dir: filepath.Join(fakeHome, ".ssh")}); !res.IsError {
		t.Fatal("expected ~/.ssh dir to fail")
	}
}

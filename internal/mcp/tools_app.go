// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/danicat/mcp-app-kit/mcpui"
	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	uploadStaleTTL       = 15 * time.Minute
	maxConcurrentUploads = 16
)

type stagedUpload struct {
	id          string
	fileName    string
	totalChunks int
	nextChunk   int
	written     int64
	path        string
	createdAt   time.Time
}

func (s *Server) handleAppSync(ctx context.Context, _ *sdkmcp.CallToolRequest, in AppSyncInput) (*sdkmcp.CallToolResult, AppSyncOutput, error) {
	settingsRev := s.settingsRev.Load()
	settingsChanged := in.SinceSettingsRevision == 0 || in.SinceSettingsRevision != settingsRev

	storageStatus := s.storageStatus()
	out := AppSyncOutput{
		SettingsChanged:   settingsChanged,
		SettingsRevision:  settingsRev,
		Backend:           s.backend.Name(),
		Storage:           &storageStatus,
		ReloadRecommended: s.reloadRecommended(),
	}
	if settingsChanged {
		settings, err := s.repo.GetSettings(ctx)
		if err != nil {
			return toolErr[AppSyncOutput](err)
		}
		out.Settings = &settings
	}

	rev, err := s.repo.Revision(ctx)
	if err != nil {
		return toolErr[AppSyncOutput](err)
	}
	out.Revision = rev
	liveRuns := s.liveRuns()
	storageSwitchedAt := s.storageChangedAtSettingsRev.Load()
	forceBoardReload := storageSwitchedAt > 0 && in.SinceSettingsRevision < storageSwitchedAt
	if in.SinceRevision == 0 || in.SinceRevision != rev || forceBoardReload {
		snap, err := s.loadBoardSnapshot(ctx)
		if err != nil {
			return toolErr[AppSyncOutput](err)
		}
		out.Changed = true
		out.Board = &snap.board
		out.Cards = &snap.cards
		out.Workspaces = &snap.workspaces
		out.Workflows = &snap.workflows
		out.Tags = &snap.tags
		out.Prompts = &snap.prompts
		out.Attention = &snap.attention
		out.LiveRuns = &snap.liveRuns
		archCount := snap.archivedCount
		out.ArchivedCount = &archCount
	} else if len(liveRuns) > 0 {
		out.LiveRuns = &liveRuns
	}
	return mcpui.AppStructuredResult("Synced Tabby state.", out)
}

func (s *Server) handleAppFetchMedia(ctx context.Context, _ *sdkmcp.CallToolRequest, in AppFetchMediaInput) (*sdkmcp.CallToolResult, AppFetchMediaOutput, error) {
	blobID := strings.TrimSpace(in.BlobID)
	if blobID == "" {
		return mcpui.ErrorResult("blob_id is required."), AppFetchMediaOutput{}, nil
	}
	if in.Offset < 0 {
		return mcpui.ErrorResult("offset cannot be negative."), AppFetchMediaOutput{}, nil
	}
	if in.Length < 0 {
		return mcpui.ErrorResult("length cannot be negative."), AppFetchMediaOutput{}, nil
	}
	if in.Length > maxMediaChunkBytes {
		return mcpui.ErrorResult("length %d exceeds maximum chunk size of %d bytes.", in.Length, maxMediaChunkBytes), AppFetchMediaOutput{}, nil
	}
	chunkLen := in.Length
	if chunkLen == 0 {
		chunkLen = defaultMediaChunk
	}
	ref, err := s.repo.StatBlob(ctx, blobID)
	if err != nil {
		return toolErr[AppFetchMediaOutput](err)
	}
	if in.Offset > ref.SizeBytes {
		return mcpui.ErrorResult("offset %d exceeds blob size %d bytes.", in.Offset, ref.SizeBytes), AppFetchMediaOutput{}, nil
	}
	rc, _, err := s.repo.OpenBlob(ctx, blobID)
	if err != nil {
		return toolErr[AppFetchMediaOutput](err)
	}
	defer func() { _ = rc.Close() }()

	if in.Offset > 0 {
		if _, err := rc.Seek(in.Offset, io.SeekStart); err != nil {
			return toolErr[AppFetchMediaOutput](err)
		}
	}
	data, err := io.ReadAll(io.LimitReader(rc, chunkLen))
	if err != nil {
		return toolErr[AppFetchMediaOutput](err)
	}
	done := in.Offset+int64(len(data)) >= ref.SizeBytes
	out := AppFetchMediaOutput{
		BlobID:      ref.BlobID,
		Mime:        ref.MimeType,
		TotalBytes:  ref.SizeBytes,
		Offset:      in.Offset,
		ChunkBase64: base64.StdEncoding.EncodeToString(data),
		Done:        done,
	}
	return mcpui.AppStructuredResult(
		fmt.Sprintf("Read %d of %d bytes for blob %s.", len(data), ref.SizeBytes, ref.BlobID),
		out,
	)
}

func (s *Server) pruneStaleUploadsLocked(now time.Time) {
	for id, st := range s.uploads {
		if now.Sub(st.createdAt) >= uploadStaleTTL {
			_ = os.Remove(st.path)
			delete(s.uploads, id)
		}
	}
}

func (s *Server) scheduleUploadReaperLocked(now time.Time) {
	if s.uploadClosed || len(s.uploads) == 0 || s.uploadReaper != nil {
		return
	}
	var earliest time.Time
	for _, st := range s.uploads {
		if earliest.IsZero() || st.createdAt.Before(earliest) {
			earliest = st.createdAt
		}
	}
	delay := earliest.Add(uploadStaleTTL).Sub(now)
	if delay < time.Second {
		delay = time.Second
	}
	s.uploadReaper = time.AfterFunc(delay, s.reapStaleUploads)
}

func (s *Server) reapStaleUploads() {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	if s.uploadClosed {
		return
	}
	now := time.Now().UTC()
	s.pruneStaleUploadsLocked(now)
	s.uploadReaper = nil
	s.scheduleUploadReaperLocked(now)
}

func (s *Server) writeNewStageFile(data []byte) (string, error) {
	if s.uploadDir != "" {
		if err := os.MkdirAll(s.uploadDir, 0o700); err != nil {
			return "", fmt.Errorf("prepare upload staging directory: %w", err)
		}
	}
	f, err := os.CreateTemp(s.uploadDir, "tabby-upload-*.part")
	if err != nil {
		return "", fmt.Errorf("create upload staging file: %w", err)
	}
	tmpPath := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("write upload chunk: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("close upload staging file: %w", err)
	}
	return tmpPath, nil
}

func (s *Server) abortUploadLocked(uploadID string) {
	if st := s.uploads[uploadID]; st != nil {
		_ = os.Remove(st.path)
		delete(s.uploads, uploadID)
	}
}

func newUploadID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) handleAppUploadMedia(ctx context.Context, _ *sdkmcp.CallToolRequest, in AppUploadMediaInput) (*sdkmcp.CallToolResult, AppUploadMediaOutput, error) {
	if in.TotalChunks < 1 {
		return mcpui.ErrorResult("total_chunks must be at least 1."), AppUploadMediaOutput{}, nil
	}
	if in.ChunkIndex < 0 || in.ChunkIndex >= in.TotalChunks {
		return mcpui.ErrorResult("chunk_index %d is out of range for total_chunks %d.", in.ChunkIndex, in.TotalChunks), AppUploadMediaOutput{}, nil
	}

	chunkB64 := strings.TrimSpace(in.ChunkBase64)
	if chunkB64 == "" {
		return mcpui.ErrorResult("chunk_base64 is required."), AppUploadMediaOutput{}, nil
	}
	if base64.StdEncoding.DecodedLen(len(chunkB64)) > maxUploadChunkBytes+2 {
		return mcpui.ErrorResult("chunk exceeds maximum size of %d bytes (512 KiB).", maxUploadChunkBytes), AppUploadMediaOutput{}, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(chunkB64)
	if err != nil {
		return mcpui.ErrorResult("Invalid chunk_base64 encoding: %v", err), AppUploadMediaOutput{}, nil
	}
	if len(decoded) == 0 || len(decoded) > maxUploadChunkBytes {
		return mcpui.ErrorResult("Decoded chunk size %d bytes must be between 1 and %d bytes.", len(decoded), maxUploadChunkBytes), AppUploadMediaOutput{}, nil
	}

	uploadID := strings.TrimSpace(in.UploadID)
	var commitPath, commitFileName string

	if in.ChunkIndex == 0 {
		if uploadID != "" {
			return mcpui.ErrorResult("upload_id must be omitted on chunk 0."), AppUploadMediaOutput{}, nil
		}
		fileName := strings.TrimSpace(in.FileName)
		if fileName == "" {
			return mcpui.ErrorResult("file_name is required on chunk 0."), AppUploadMediaOutput{}, nil
		}
		if in.TotalChunks == 1 {
			tmpPath, err := s.writeNewStageFile(decoded)
			if err != nil {
				return mcpui.ErrorResult("Failed to stage upload chunk: %v", err), AppUploadMediaOutput{}, nil
			}
			uploadID = newUploadID()
			commitPath = tmpPath
			commitFileName = fileName
		} else {
			s.uploadMu.Lock()
			if s.uploadClosed {
				s.uploadMu.Unlock()
				return mcpui.ErrorResult("Server is shutting down; upload rejected."), AppUploadMediaOutput{}, nil
			}
			now := time.Now().UTC()
			s.pruneStaleUploadsLocked(now)
			if len(s.uploads) >= maxConcurrentUploads {
				s.uploadMu.Unlock()
				return mcpui.ErrorResult("Too many concurrent staged uploads (limit %d); wait for an active upload to finish or expire.", maxConcurrentUploads), AppUploadMediaOutput{}, nil
			}
			tmpPath, err := s.writeNewStageFile(decoded)
			if err != nil {
				s.uploadMu.Unlock()
				return mcpui.ErrorResult("Failed to stage upload chunk: %v", err), AppUploadMediaOutput{}, nil
			}
			uploadID = newUploadID()
			s.uploads[uploadID] = &stagedUpload{
				id:          uploadID,
				fileName:    fileName,
				totalChunks: in.TotalChunks,
				nextChunk:   1,
				written:     int64(len(decoded)),
				path:        tmpPath,
				createdAt:   now,
			}
			s.scheduleUploadReaperLocked(now)
			s.uploadMu.Unlock()
			return mcpui.AppStructuredResult(
				fmt.Sprintf("Staged chunk 1 of %d for %s.", in.TotalChunks, fileName),
				AppUploadMediaOutput{UploadID: uploadID, Done: false},
			)
		}
	} else {
		if uploadID == "" {
			return mcpui.ErrorResult("upload_id is required for chunk_index > 0."), AppUploadMediaOutput{}, nil
		}
		s.uploadMu.Lock()
		s.pruneStaleUploadsLocked(time.Now().UTC())
		st := s.uploads[uploadID]
		if st == nil {
			s.uploadMu.Unlock()
			return mcpui.ErrorResult("Unknown or expired upload_id %q: restart the upload from chunk 0.", uploadID), AppUploadMediaOutput{}, nil
		}
		if st.totalChunks != in.TotalChunks || in.ChunkIndex != st.nextChunk {
			s.abortUploadLocked(uploadID)
			s.uploadMu.Unlock()
			return mcpui.ErrorResult("Out-of-order or mismatched chunk %d (expected chunk %d of %d); upload aborted.", in.ChunkIndex, st.nextChunk, st.totalChunks), AppUploadMediaOutput{}, nil
		}
		f, err := os.OpenFile(st.path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			s.abortUploadLocked(uploadID)
			s.uploadMu.Unlock()
			return mcpui.ErrorResult("Failed to append upload chunk: %v", err), AppUploadMediaOutput{}, nil
		}
		_, writeErr := f.Write(decoded)
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			s.abortUploadLocked(uploadID)
			s.uploadMu.Unlock()
			if writeErr != nil {
				return mcpui.ErrorResult("Failed to write upload chunk: %v", writeErr), AppUploadMediaOutput{}, nil
			}
			return mcpui.ErrorResult("Failed to close upload chunk: %v", closeErr), AppUploadMediaOutput{}, nil
		}
		st.written += int64(len(decoded))
		st.nextChunk++
		isFinal := in.ChunkIndex == in.TotalChunks-1
		if isFinal {
			commitPath = st.path
			commitFileName = st.fileName
			delete(s.uploads, uploadID)
		}
		s.uploadMu.Unlock()
		if !isFinal {
			return mcpui.AppStructuredResult(
				fmt.Sprintf("Staged chunk %d of %d.", in.ChunkIndex+1, in.TotalChunks),
				AppUploadMediaOutput{UploadID: uploadID, Done: false},
			)
		}
	}

	defer func() { _ = os.Remove(commitPath) }()
	f, err := os.Open(commitPath)
	if err != nil {
		return mcpui.ErrorResult("Failed to open staged upload: %v", err), AppUploadMediaOutput{}, nil
	}
	ref, putErr := s.repo.PutBlob(ctx, commitFileName, f)
	_ = f.Close()
	if putErr != nil {
		return toolErr[AppUploadMediaOutput](putErr)
	}
	return mcpui.AppStructuredResult(
		fmt.Sprintf("Uploaded %s (%d bytes, %s).", ref.FileName, ref.SizeBytes, ref.MimeType),
		AppUploadMediaOutput{UploadID: uploadID, Done: true, Media: &ref},
	)
}

func sanitizeDownloadFileName(raw, fallback string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		name = strings.TrimSpace(fallback)
	}
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == '/' || r == '\\' || r == ':' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(strings.Trim(name, "."))
	if name == "" {
		return "attachment"
	}
	return name
}

func (s *Server) handleAppSaveMedia(ctx context.Context, _ *sdkmcp.CallToolRequest, in AppSaveMediaInput) (*sdkmcp.CallToolResult, AppSaveMediaOutput, error) {
	blobID := strings.TrimSpace(in.BlobID)
	if blobID == "" {
		return mcpui.ErrorResult("blob_id is required."), AppSaveMediaOutput{}, nil
	}
	homeDir, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(homeDir) == "" {
		return mcpui.ErrorResult("Cannot locate your home directory to save this file."), AppSaveMediaOutput{}, nil
	}
	homeAbs, err := filepath.Abs(homeDir)
	if err != nil {
		return mcpui.ErrorResult("Cannot resolve your home directory: %v", err), AppSaveMediaOutput{}, nil
	}

	targetDir := filepath.Join(homeAbs, "Downloads")
	if custom := strings.TrimSpace(in.SaveDir); custom != "" {
		resolved, err := domain.ExpandAbsPath(custom)
		if err != nil {
			return mcpui.ErrorResult("Invalid save_dir %q: %v", custom, err), AppSaveMediaOutput{}, nil
		}
		targetDir = resolved
	}
	if domain.IsProtectedPath(targetDir) || pathguard.EnsureConfined([]string{homeAbs}, targetDir) != nil {
		return mcpui.ErrorResult("Save directory must stay inside your home directory and outside protected credential folders."), AppSaveMediaOutput{}, nil
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return mcpui.ErrorResult("Cannot prepare save directory %q: %v", targetDir, err), AppSaveMediaOutput{}, nil
	}

	rc, _, err := s.repo.OpenBlob(ctx, blobID)
	if err != nil {
		return toolErr[AppSaveMediaOutput](err)
	}
	defer func() { _ = rc.Close() }()

	safeName := sanitizeDownloadFileName(in.FileName, blobID)
	ext := filepath.Ext(safeName)
	stem := strings.TrimSuffix(safeName, ext)
	if stem == "" {
		stem = "attachment"
	}

	var (
		outFile   *os.File
		savedPath string
	)
	for n := 0; n < 1000; n++ {
		candidateName := safeName
		if n > 0 {
			candidateName = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		candidatePath := filepath.Join(targetDir, candidateName)
		if err := pathguard.EnsureConfined([]string{homeAbs}, candidatePath); err != nil {
			return mcpui.ErrorResult("Target file path is outside allowed home directory boundaries."), AppSaveMediaOutput{}, nil
		}
		f, openErr := os.OpenFile(candidatePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if openErr == nil {
			outFile = f
			savedPath = candidatePath
			break
		}
		if !os.IsExist(openErr) {
			return mcpui.ErrorResult("Cannot create %q: %v", candidatePath, openErr), AppSaveMediaOutput{}, nil
		}
	}
	if outFile == nil {
		return mcpui.ErrorResult("Could not pick a free filename for %q in %q.", safeName, targetDir), AppSaveMediaOutput{}, nil
	}

	written, copyErr := io.Copy(outFile, rc)
	syncErr := outFile.Sync()
	closeErr := outFile.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(savedPath)
		if copyErr != nil {
			return mcpui.ErrorResult("Failed writing %q: %v", savedPath, copyErr), AppSaveMediaOutput{}, nil
		}
		if syncErr != nil {
			return mcpui.ErrorResult("Failed flushing %q: %v", savedPath, syncErr), AppSaveMediaOutput{}, nil
		}
		return mcpui.ErrorResult("Failed closing %q: %v", savedPath, closeErr), AppSaveMediaOutput{}, nil
	}

	return mcpui.AppStructuredResult(
		fmt.Sprintf("Saved %s to %s (%d bytes).", safeName, savedPath, written),
		AppSaveMediaOutput{SavedPath: savedPath, SizeBytes: written},
	)
}

func (s *Server) handleAppListDirs(_ context.Context, _ *sdkmcp.CallToolRequest, in AppListDirsInput) (*sdkmcp.CallToolResult, AppListDirsOutput, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(homeDir) == "" {
		return mcpui.ErrorResult("Cannot locate your home directory."), AppListDirsOutput{}, nil
	}
	homeAbs, err := filepath.Abs(homeDir)
	if err != nil {
		return mcpui.ErrorResult("Cannot resolve your home directory: %v", err), AppListDirsOutput{}, nil
	}

	targetDir := filepath.Join(homeAbs, "Downloads")
	if custom := strings.TrimSpace(in.Dir); custom != "" {
		resolved, err := domain.ExpandAbsPath(custom)
		if err != nil {
			return mcpui.ErrorResult("Invalid folder path %q: %v", custom, err), AppListDirsOutput{}, nil
		}
		targetDir = resolved
	} else if info, err := os.Stat(targetDir); err != nil || !info.IsDir() {
		targetDir = homeAbs
	}

	if domain.IsProtectedPath(targetDir) || pathguard.EnsureConfined([]string{homeAbs}, targetDir) != nil {
		return mcpui.ErrorResult("Folder must stay inside your home directory and outside protected credential folders."), AppListDirsOutput{}, nil
	}
	info, err := os.Stat(targetDir)
	if err != nil || !info.IsDir() {
		return mcpui.ErrorResult("Folder %q does not exist or is not a directory.", targetDir), AppListDirsOutput{}, nil
	}

	entries, err := os.ReadDir(targetDir)
	if err != nil {
		return mcpui.ErrorResult("Cannot read folder %q: %v", targetDir, err), AppListDirsOutput{}, nil
	}

	dirs := make([]DirEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !entry.IsDir() {
			continue
		}
		full := filepath.Join(targetDir, name)
		if domain.IsProtectedPath(full) || pathguard.EnsureConfined([]string{homeAbs}, full) != nil {
			continue
		}
		dirs = append(dirs, DirEntry{Name: name, Path: full})
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	if len(dirs) > 200 {
		dirs = dirs[:200]
	}

	parentDir := ""
	if filepath.Clean(targetDir) != filepath.Clean(homeAbs) {
		p := filepath.Dir(filepath.Clean(targetDir))
		if pathguard.EnsureConfined([]string{homeAbs}, p) == nil {
			parentDir = p
		}
	}

	out := AppListDirsOutput{
		CurrentDir: filepath.Clean(targetDir),
		ParentDir:  parentDir,
		HomeDir:    filepath.Clean(homeAbs),
		Dirs:       dirs,
	}
	return mcpui.AppStructuredResult(
		fmt.Sprintf("Listed %d subfolder(s) in %s.", len(dirs), out.CurrentDir),
		out,
	)
}

// SPDX-License-Identifier: Apache-2.0

package local

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
)

func sanitizeFileExtension(fileName string) string {
	raw := strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(fileName)), "."))
	if len(raw) == 0 || len(raw) > 12 {
		return ".bin"
	}
	for i := range len(raw) {
		ch := raw[i]
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
			return ".bin"
		}
	}
	return "." + raw
}

func audioMimeByExt(ext string) (string, bool) {
	switch ext {
	case ".mp3":
		return "audio/mpeg", true
	case ".wav":
		return "audio/wav", true
	case ".ogg":
		return "audio/ogg", true
	case ".flac":
		return "audio/flac", true
	case ".aac":
		return "audio/aac", true
	case ".m4a":
		return "audio/mp4", true
	default:
		return "", false
	}
}

func detectFileMime(ext string, header []byte) string {
	switch ext {
	case ".md", ".markdown", ".mdx":
		return "text/markdown"
	case ".yaml", ".yml":
		return "text/yaml"
	case ".json":
		return "application/json"
	case ".csv":
		return "text/csv"
	case ".tsv":
		return "text/tab-separated-values"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".html", ".htm":
		return "text/html"
	case ".r", ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", ".sh", ".sql", ".toml", ".log", ".txt", ".diff", ".patch":
		return "text/plain"
	}
	for _, candidate := range []string{mime.TypeByExtension(ext), http.DetectContentType(header)} {
		if candidate == "" {
			continue
		}
		if mediaType, _, err := mime.ParseMediaType(candidate); err == nil && mediaType != "" {
			return mediaType
		}
	}
	return "application/octet-stream"
}

func detectMediaMagic(header []byte, fileName string) (domain.MediaKind, string, string, error) {
	if len(header) == 0 {
		return "", "", "", fmt.Errorf("%w: attachment payload is empty", store.ErrInvalidInput)
	}

	ext := sanitizeFileExtension(fileName)
	isFtyp := len(header) >= 12 && bytes.Equal(header[4:8], []byte("ftyp")) && isASCIIBrand(header[8:12])

	switch {
	// Images
	case len(header) >= 8 && bytes.Equal(header[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return domain.MediaImage, "image/png", ".png", nil
	case len(header) >= 3 && header[0] == 0xff && header[1] == 0xd8 && header[2] == 0xff:
		return domain.MediaImage, "image/jpeg", ".jpg", nil
	case len(header) >= 6 && (bytes.Equal(header[:6], []byte("GIF87a")) || bytes.Equal(header[:6], []byte("GIF89a"))):
		return domain.MediaImage, "image/gif", ".gif", nil
	case len(header) >= 12 && bytes.Equal(header[:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WEBP")):
		return domain.MediaImage, "image/webp", ".webp", nil

	// Audio (ISO BMFF M4A checked before MP4/MOV video)
	case isFtyp && (ext == ".m4a" || bytes.Equal(header[8:12], []byte("M4A "))):
		return domain.MediaAudio, "audio/mp4", ".m4a", nil

	// Video
	case isFtyp && (ext == ".mov" || bytes.Equal(header[8:12], []byte("qt  "))):
		return domain.MediaVideo, "video/quicktime", ".mov", nil
	case isFtyp:
		return domain.MediaVideo, "video/mp4", ".mp4", nil
	case len(header) >= 4 && bytes.Equal(header[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}) && bytes.Contains(bytes.ToLower(header[:min(len(header), 512)]), []byte("webm")):
		return domain.MediaVideo, "video/webm", ".webm", nil

	// Audio magic bytes
	case len(header) >= 3 && bytes.Equal(header[:3], []byte("ID3")):
		return domain.MediaAudio, "audio/mpeg", ".mp3", nil
	case len(header) >= 2 && header[0] == 0xff && (header[1] == 0xfb || header[1] == 0xf3 || header[1] == 0xf2 || header[1] == 0xfa):
		return domain.MediaAudio, "audio/mpeg", ".mp3", nil
	case len(header) >= 12 && bytes.Equal(header[:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("WAVE")):
		return domain.MediaAudio, "audio/wav", ".wav", nil
	case len(header) >= 4 && bytes.Equal(header[:4], []byte("OggS")):
		return domain.MediaAudio, "audio/ogg", ".ogg", nil
	case len(header) >= 4 && bytes.Equal(header[:4], []byte("fLaC")):
		return domain.MediaAudio, "audio/flac", ".flac", nil
	}

	if audioMime, ok := audioMimeByExt(ext); ok {
		return domain.MediaAudio, audioMime, ext, nil
	}

	return domain.MediaFile, detectFileMime(ext, header), ext, nil
}

func isASCIIBrand(b []byte) bool {
	for _, ch := range b {
		valid := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == ' ' || ch == '-' || ch == '_'
		if !valid {
			return false
		}
	}
	return true
}

func sanitizeBlobName(raw, ext string) string {
	stem := strings.TrimSuffix(filepath.Base(strings.TrimSpace(raw)), filepath.Ext(strings.TrimSpace(raw)))
	var b strings.Builder
	for _, r := range stem {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	clean := strings.Trim(b.String(), ".-_")
	if clean == "" {
		clean = "attachment"
	}
	if len(clean) > 48 {
		clean = clean[:48]
	}
	return clean + ext
}

func (s *Store) safeBlobPaths(blobID string) (string, string, error) {
	if !domain.IsSafePathSegment(blobID) || strings.HasSuffix(blobID, ".json") {
		return "", "", fmt.Errorf("%w: invalid blob id %q", store.ErrInvalidInput, blobID)
	}
	root := filepath.Join(s.dataDir, "blobs")
	dataPath := filepath.Clean(filepath.Join(root, blobID))
	if err := pathguard.EnsureConfined([]string{root}, dataPath); err != nil {
		return "", "", fmt.Errorf("%w: blob path outside root", store.ErrInvalidInput)
	}
	return dataPath, dataPath + ".json", nil
}

// PutBlob streams r directly to disk while computing its SHA-256 content hash
// and sniffing magic bytes from the first 512 bytes, keeping memory usage flat
// regardless of file size.
func (s *Store) PutBlob(ctx context.Context, fileName string, r io.Reader) (domain.MediaRef, error) {
	if r == nil {
		return domain.MediaRef{}, fmt.Errorf("%w: reader is nil", store.ErrInvalidInput)
	}
	blobRoot := filepath.Join(s.dataDir, "blobs")
	if err := os.MkdirAll(blobRoot, 0o755); err != nil {
		return domain.MediaRef{}, err
	}

	tmp, err := os.CreateTemp(blobRoot, ".blob-*.tmp")
	if err != nil {
		return domain.MediaRef{}, err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	var headerBuf [512]byte
	headN, headErr := io.ReadFull(r, headerBuf[:])
	if headErr != nil && headErr != io.EOF && headErr != io.ErrUnexpectedEOF {
		_ = tmp.Close()
		return domain.MediaRef{}, headErr
	}
	header := headerBuf[:headN]
	kind, mimeType, ext, err := detectMediaMagic(header, fileName)
	if err != nil {
		_ = tmp.Close()
		return domain.MediaRef{}, err
	}

	hasher := sha256.New()
	if _, err := tmp.Write(header); err != nil {
		_ = tmp.Close()
		return domain.MediaRef{}, err
	}
	_, _ = hasher.Write(header)
	written := int64(headN)

	if headErr == nil {
		n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), r)
		if copyErr != nil {
			_ = tmp.Close()
			return domain.MediaRef{}, copyErr
		}
		written += n
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return domain.MediaRef{}, err
	}
	if err := tmp.Close(); err != nil {
		return domain.MediaRef{}, err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return domain.MediaRef{}, err
	}

	var ref domain.MediaRef
	err = s.withLock(ctx, true, func() error {
		// Content-addressed blob ID (first 16 bytes of SHA-256) deduplicates identical
		// uploads across stages and retries. Avoid ".json" suffix on disk so blob IDs
		// never collide with metadata sidecars.
		blobExt := ext
		if blobExt == ".json" {
			blobExt = ".bin"
		}
		blobID := hex.EncodeToString(hasher.Sum(nil)[:16]) + blobExt
		dataPath, metaPath, err := s.safeBlobPaths(blobID)
		if err != nil {
			return err
		}
		cleanName := sanitizeBlobName(fileName, ext)
		ref = domain.MediaRef{
			BlobID: blobID, Kind: kind, FileName: cleanName,
			MimeType: mimeType, SizeBytes: written,
		}
		if _, statErr := os.Stat(dataPath); statErr == nil {
			if _, metaErr := os.Stat(metaPath); metaErr == nil {
				// Refresh mtime so re-uploading a previously orphaned content-addressed
				// blob resets its GC grace window before the caller attaches it to a card.
				now := time.Now().UTC()
				_ = os.Chtimes(dataPath, now, now)
				_ = os.Chtimes(metaPath, now, now)
				return nil
			}
		}
		if err := os.Rename(tmpPath, dataPath); err != nil {
			return err
		}
		cleanupTmp = false
		metaBytes, err := json.Marshal(ref)
		if err != nil {
			return err
		}
		return pathguard.WriteFileAtomic(metaPath, metaBytes, 0o644)
	})
	return ref, err
}

func (s *Store) readBlobMetaLocked(blobID string) (string, domain.MediaRef, error) {
	dataPath, metaPath, err := s.safeBlobPaths(blobID)
	if err != nil {
		return "", domain.MediaRef{}, err
	}
	info, err := os.Stat(dataPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", domain.MediaRef{}, fmt.Errorf("%w: blob %s", store.ErrNotFound, blobID)
		}
		return "", domain.MediaRef{}, err
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return "", domain.MediaRef{}, err
	}
	var ref domain.MediaRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		return "", domain.MediaRef{}, err
	}
	ref.SizeBytes = info.Size()
	return dataPath, ref, nil
}

func (s *Store) StatBlob(ctx context.Context, blobID string) (domain.MediaRef, error) {
	var ref domain.MediaRef
	err := s.withLock(ctx, false, func() error {
		_, r, err := s.readBlobMetaLocked(blobID)
		ref = r
		return err
	})
	return ref, err
}

func (s *Store) OpenBlob(ctx context.Context, blobID string) (io.ReadSeekCloser, string, error) {
	var (
		dataPath string
		mimeType string
	)
	err := s.withLock(ctx, false, func() error {
		p, r, err := s.readBlobMetaLocked(blobID)
		dataPath, mimeType = p, r.MimeType
		return err
	})
	if err != nil {
		return nil, "", err
	}
	f, err := os.Open(dataPath)
	if err != nil {
		return nil, "", err
	}
	return f, mimeType, nil
}

// SweepOrphanBlobs performs a ref-counted garbage collection sweep of blobs/
// under the exclusive store lock. It scans all active and archived cards
// (both card.Media and events.jsonl media refs) and deletes unreferenced blob
// files (and their .json metadata sidecars) whose modification time is older
// than graceWindow.
func (s *Store) SweepOrphanBlobs(ctx context.Context, graceWindow time.Duration) (domain.BlobGCResult, error) {
	if graceWindow < 0 {
		return domain.BlobGCResult{}, fmt.Errorf("%w: graceWindow must be non-negative", store.ErrInvalidInput)
	}
	var res domain.BlobGCResult
	err := s.withLock(ctx, true, func() error {
		now := time.Now().UTC()
		cutoff := now.Add(-graceWindow)

		cards, err := s.loadAllCardsLocked(true)
		if err != nil {
			return err
		}
		refCounts := make(map[string]int)
		for _, c := range cards {
			for _, m := range c.Media {
				if id := strings.TrimSpace(m.BlobID); id != "" {
					refCounts[id]++
				}
			}
			for _, ev := range c.Events {
				for _, m := range ev.Media {
					if id := strings.TrimSpace(m.BlobID); id != "" {
						refCounts[id]++
					}
				}
			}
		}

		blobRoot := filepath.Join(s.dataDir, "blobs")
		entries, err := os.ReadDir(blobRoot)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}

		type blobEntry struct {
			hasData bool
			hasMeta bool
		}
		byID := make(map[string]*blobEntry)
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || strings.HasPrefix(name, ".") {
				continue
			}
			if strings.HasSuffix(name, ".json") {
				id := strings.TrimSuffix(name, ".json")
				if !domain.IsSafePathSegment(id) || strings.HasSuffix(id, ".json") {
					continue
				}
				be := byID[id]
				if be == nil {
					be = &blobEntry{}
					byID[id] = be
				}
				be.hasMeta = true
				continue
			}
			if !domain.IsSafePathSegment(name) {
				continue
			}
			be := byID[name]
			if be == nil {
				be = &blobEntry{}
				byID[name] = be
			}
			be.hasData = true
		}

		ids := make([]string, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		sort.Strings(ids)

		for _, id := range ids {
			be := byID[id]
			res.ScannedBlobs++
			if refCounts[id] > 0 {
				res.ReferencedBlobs++
				continue
			}

			dataPath, metaPath, err := s.safeBlobPaths(id)
			if err != nil {
				continue
			}

			var (
				newestMod time.Time
				totalSize int64
			)
			if be.hasData {
				info, err := os.Stat(dataPath)
				if err != nil {
					if !os.IsNotExist(err) {
						return err
					}
					be.hasData = false
				} else {
					totalSize += info.Size()
					if info.ModTime().After(newestMod) {
						newestMod = info.ModTime()
					}
				}
			}
			if be.hasMeta {
				info, err := os.Stat(metaPath)
				if err != nil {
					if !os.IsNotExist(err) {
						return err
					}
					be.hasMeta = false
				} else {
					totalSize += info.Size()
					if info.ModTime().After(newestMod) {
						newestMod = info.ModTime()
					}
				}
			}
			if !be.hasData && !be.hasMeta {
				continue
			}

			if graceWindow > 0 && newestMod.After(cutoff) {
				res.GraceSkipped++
				continue
			}

			if be.hasData {
				if err := os.Remove(dataPath); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			if be.hasMeta {
				if err := os.Remove(metaPath); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			res.DeletedBlobs++
			res.ReclaimedBytes += totalSize
			res.DeletedIDs = append(res.DeletedIDs, id)
		}
		return nil
	})
	return res, err
}

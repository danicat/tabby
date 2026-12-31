// SPDX-License-Identifier: Apache-2.0

package gcs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
)

func validateBlobID(blobID string) error {
	if !domain.IsSafePathSegment(blobID) || strings.HasSuffix(blobID, ".json") {
		return fmt.Errorf("%w: invalid blob id %q", store.ErrInvalidInput, blobID)
	}
	return nil
}

// PutBlob streams r to a temporary file while hashing and sniffing magic bytes,
// then uploads the content-addressed blob and metadata sidecar to GCS using
// ifGenerationMatch=0 so concurrent uploads of identical content are idempotent.
func (s *RemoteStore) PutBlob(ctx context.Context, fileName string, r io.Reader) (domain.MediaRef, error) {
	if r == nil {
		return domain.MediaRef{}, fmt.Errorf("%w: reader is nil", store.ErrInvalidInput)
	}
	if err := ctx.Err(); err != nil {
		return domain.MediaRef{}, err
	}

	tmp, err := os.CreateTemp("", "tabby-gcs-blob-*.tmp")
	if err != nil {
		return domain.MediaRef{}, err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	var headerBuf [512]byte
	headN, headErr := io.ReadFull(r, headerBuf[:])
	if headErr != nil && headErr != io.EOF && headErr != io.ErrUnexpectedEOF {
		return domain.MediaRef{}, headErr
	}
	header := headerBuf[:headN]
	kind, mimeType, ext, err := store.DetectMediaMagic(header, fileName)
	if err != nil {
		return domain.MediaRef{}, err
	}

	hasher := sha256.New()
	if _, err := tmp.Write(header); err != nil {
		return domain.MediaRef{}, err
	}
	_, _ = hasher.Write(header)
	written := int64(headN)
	if headErr == nil {
		n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), r)
		if copyErr != nil {
			return domain.MediaRef{}, copyErr
		}
		written += n
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return domain.MediaRef{}, err
	}

	blobExt := ext
	if blobExt == ".json" {
		blobExt = ".bin"
	}
	blobID := hex.EncodeToString(hasher.Sum(nil)[:16]) + blobExt
	if err := validateBlobID(blobID); err != nil {
		return domain.MediaRef{}, err
	}
	ref := domain.MediaRef{
		BlobID:    blobID,
		Kind:      kind,
		FileName:  store.SanitizeBlobName(fileName, ext),
		MimeType:  mimeType,
		SizeBytes: written,
	}

	// Upload data object with ifGenerationMatch=0 (idempotent deduplication).
	if _, err := s.obj.PutStream(ctx, s.blobDataObject(blobID), mimeType, tmp, written, int64Ptr(0)); err != nil && !errors.Is(err, ErrPreconditionFailed) {
		return domain.MediaRef{}, err
	}
	metaBytes, err := json.Marshal(ref)
	if err != nil {
		return domain.MediaRef{}, err
	}
	if _, err := s.obj.Put(ctx, s.blobMetaObject(blobID), "application/json", metaBytes, int64Ptr(0)); err != nil && !errors.Is(err, ErrPreconditionFailed) {
		return domain.MediaRef{}, err
	}
	return ref, nil
}

func (s *RemoteStore) StatBlob(ctx context.Context, blobID string) (domain.MediaRef, error) {
	if err := validateBlobID(blobID); err != nil {
		return domain.MediaRef{}, err
	}
	raw, _, err := s.obj.Get(ctx, s.blobMetaObject(blobID))
	if err != nil {
		return domain.MediaRef{}, err
	}
	var ref domain.MediaRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		return domain.MediaRef{}, fmt.Errorf("parse blob metadata %s: %w", blobID, err)
	}
	return ref, nil
}

func (s *RemoteStore) OpenBlob(ctx context.Context, blobID string) (io.ReadSeekCloser, string, error) {
	ref, err := s.StatBlob(ctx, blobID)
	if err != nil {
		return nil, "", err
	}
	return &gcsBlobReader{
		ctx:  ctx,
		obj:  s.obj,
		name: s.blobDataObject(blobID),
		size: ref.SizeBytes,
	}, ref.MimeType, nil
}

// SweepOrphanBlobs is a no-op on RemoteStore; remote GCS object retention is
// managed via bucket lifecycle rules without requiring bucket-list permissions.
func (s *RemoteStore) SweepOrphanBlobs(ctx context.Context, graceWindow time.Duration) (domain.BlobGCResult, error) {
	if graceWindow < 0 {
		return domain.BlobGCResult{}, fmt.Errorf("%w: graceWindow must be non-negative", store.ErrInvalidInput)
	}
	if err := ctx.Err(); err != nil {
		return domain.BlobGCResult{}, err
	}
	return domain.BlobGCResult{}, nil
}

type gcsBlobReader struct {
	ctx    context.Context
	obj    ObjectStore
	name   string
	size   int64
	offset int64
	stream io.ReadCloser
	closed bool
}

func (r *gcsBlobReader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, os.ErrClosed
	}
	if r.offset >= r.size {
		return 0, io.EOF
	}
	if r.stream == nil {
		rc, err := r.obj.OpenRange(r.ctx, r.name, r.offset)
		if err != nil {
			return 0, err
		}
		r.stream = rc
	}
	n, err := r.stream.Read(p)
	r.offset += int64(n)
	return n, err
}

func (r *gcsBlobReader) Seek(offset int64, whence int) (int64, error) {
	if r.closed {
		return 0, os.ErrClosed
	}
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = r.offset + offset
	case io.SeekEnd:
		next = r.size + offset
	default:
		return 0, fmt.Errorf("%w: invalid seek whence %d", store.ErrInvalidInput, whence)
	}
	if next < 0 {
		return 0, fmt.Errorf("%w: negative seek offset %d", store.ErrInvalidInput, next)
	}
	if next != r.offset && r.stream != nil {
		_ = r.stream.Close()
		r.stream = nil
	}
	r.offset = next
	return r.offset, nil
}

func (r *gcsBlobReader) Close() error {
	r.closed = true
	if r.stream != nil {
		err := r.stream.Close()
		r.stream = nil
		return err
	}
	return nil
}

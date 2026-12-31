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
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	localstore "github.com/danicat/tabby/internal/store/local"
)

const (
	backupManifestVersion = 1
	backupRetryBase       = 100 * time.Millisecond
	backupRetryMax        = 5 * time.Second
	backupGCRetention     = 15 * time.Minute
	backupCloseTimeout    = 10 * time.Second
)

var _ store.Repository = (*BackupStore)(nil)

// BackupConfig configures a local-first BackupStore that mirrors Tabby state to GCS.
type BackupConfig struct {
	DataDir      string
	SettingsPath string
	Objects      ObjectStore
	Prefix       string
	// Async mirrors mutations in a background coalescing worker so local writes
	// return at local disk speed. Call Flush or Close to wait for pending uploads.
	Async bool
	// AutoRestore automatically restores from GCS when dataDir has no board.yaml
	// and a remote backup manifest exists.
	AutoRestore bool
	// ForceRestore unconditionally restores from GCS before opening local storage.
	ForceRestore bool
	// CloseTimeout bounds the shutdown flush in Close() when Async is true.
	// Defaults to 10s when zero or negative.
	CloseTimeout time.Duration
}

type backupManifest struct {
	Version   int                  `json:"version"`
	UpdatedAt time.Time            `json:"updated_at"`
	Files     map[string]string    `json:"files"`             // slash-separated rel path -> hex sha256
	Retired   map[string]time.Time `json:"retired,omitempty"` // unreferenced sha256 -> retirement time (GC grace window)
}

type flushReq struct {
	resp chan error
}

// BackupStore embeds a local filesystem Store for local disk speed while mirroring
// all persistent Tabby state (board, settings, workflows, tags, prompts, cards,
// events, run details, and blob artifacts) to Google Cloud Storage.
type BackupStore struct {
	*localstore.Store
	dataDir      string
	settingsPath string
	obj          ObjectStore
	prefix       string
	async        bool

	syncMu     sync.Mutex
	blobHashes map[string]string // cached sha256 for immutable blobs/* files

	statusMu     sync.RWMutex
	syncState    string
	lastSyncedAt *time.Time
	lastError    string

	// Background coalescing worker channels (only initialized when async == true).
	closeTimeout time.Duration
	bgCtx        context.Context
	bgCancel     context.CancelFunc
	dirtyCh      chan struct{}
	flushCh      chan flushReq
	closeCh      chan struct{}
	bgDone       chan struct{}
	closeErrCh   chan error
	closeOnce    sync.Once
	closeErr     error
}

// NewBackupStore opens a local-first Tabby store with GCS backup mirroring.
func NewBackupStore(ctx context.Context, cfg BackupConfig) (*BackupStore, error) {
	if cfg.Objects == nil {
		return nil, fmt.Errorf("%w: gcs ObjectStore is required", store.ErrInvalidInput)
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		return nil, fmt.Errorf("%w: dataDir must not be empty", store.ErrInvalidInput)
	}
	absData, err := domain.ExpandAbsPath(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve dataDir: %w", err)
	}
	settingsPath := strings.TrimSpace(cfg.SettingsPath)
	if settingsPath == "" {
		settingsPath = filepath.Join(absData, "settings.json")
	} else if settingsPath, err = domain.ExpandAbsPath(settingsPath); err != nil {
		return nil, fmt.Errorf("resolve settingsPath: %w", err)
	}

	prefix := normalizePrefix(cfg.Prefix)
	if prefix == "" {
		prefix = defaultPrefix
	}

	restored := false
	if cfg.ForceRestore {
		if err := RestoreBackup(ctx, cfg.Objects, prefix, absData, settingsPath); err != nil {
			return nil, fmt.Errorf("restore backup from gcs: %w", err)
		}
		restored = true
	} else if cfg.AutoRestore {
		if isEmptyStarterLocal(absData) {
			if err := RestoreBackup(ctx, cfg.Objects, prefix, absData, settingsPath); err == nil {
				restored = true
			} else if !errors.Is(err, store.ErrNotFound) {
				return nil, fmt.Errorf("auto-restore backup from gcs: %w", err)
			}
		}
	}

	ls, err := localstore.New(absData, settingsPath)
	if err != nil {
		return nil, err
	}

	closeTimeout := cfg.CloseTimeout
	if closeTimeout <= 0 {
		closeTimeout = backupCloseTimeout
	}

	bs := &BackupStore{
		Store:        ls,
		dataDir:      absData,
		settingsPath: settingsPath,
		obj:          cfg.Objects,
		prefix:       prefix,
		async:        cfg.Async,
		closeTimeout: closeTimeout,
		blobHashes:   make(map[string]string),
		syncState:    "synced",
	}
	if restored {
		now := time.Now().UTC()
		bs.lastSyncedAt = &now
	}
	ls.SetOnMutate(bs.mirrorAfterWrite)

	if cfg.Async {
		bs.bgCtx, bs.bgCancel = context.WithCancel(context.Background())
		bs.dirtyCh = make(chan struct{}, 1)
		bs.flushCh = make(chan flushReq)
		bs.closeCh = make(chan struct{})
		bs.bgDone = make(chan struct{})
		bs.closeErrCh = make(chan error, 1)
		go bs.runBackgroundSync()
	}
	if !restored {
		if err := bs.mirrorAfterWrite(ctx); err != nil {
			return nil, fmt.Errorf("initial backup to gcs: %w", err)
		}
	}
	return bs, nil
}

// Status reports the active GCS backup configuration and live mirror status.
func (s *BackupStore) Status() domain.StorageStatus {
	s.statusMu.RLock()
	defer s.statusMu.RUnlock()
	state := s.syncState
	if state == "" {
		state = "synced"
	}
	var last *time.Time
	if s.lastSyncedAt != nil {
		t := *s.lastSyncedAt
		last = &t
	}
	return domain.StorageStatus{
		Mode:         domain.StorageModeBackup,
		Prefix:       s.prefix,
		SyncState:    state,
		LastSyncedAt: last,
		LastError:    s.lastError,
	}
}

func (s *BackupStore) setSyncState(state string, err error) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	s.syncState = state
	if err != nil {
		s.lastError = err.Error()
		return
	}
	if state == "synced" {
		now := time.Now().UTC()
		s.lastSyncedAt = &now
		s.lastError = ""
	}
}

func manifestObject(prefix string) string {
	return joinObject(prefix, "backup-manifest.json")
}

func backupDataObject(prefix, sha256Hex string) string {
	return joinObject(prefix, "objects/"+sha256Hex)
}

func isAllowedBackupRelPath(rel string) bool {
	if rel == "" || strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return false
	}
	if path.Clean(rel) != rel || strings.HasPrefix(rel, "..") {
		return false
	}
	switch rel {
	case "board.yaml", "settings.json", "workflows.yaml", "tags.yaml", "prompts.yaml":
		return true
	}
	dir, file := path.Split(rel)
	if file == "" || !domain.IsSafePathSegment(file) {
		return false
	}
	switch dir {
	case "cards/", "runs/", "blobs/":
		return !strings.HasPrefix(file, ".")
	default:
		return false
	}
}

func isValidSHA256Hex(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func sha256File(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type localSnapshot struct {
	hashes      map[string]string // rel -> sha256 hex
	mutableData map[string][]byte // rel -> exact bytes captured under read lock
	blobPaths   map[string]string // rel -> abs path for immutable blobs/*
}

// snapshotLocalState captures a point-in-time consistent view of all local Tabby
// files under s.local.WithReadLock so concurrent local writes can never race with
// hashing or uploading. Immutable blobs are hashed at most once and cached in s.blobHashes.
func (s *BackupStore) snapshotLocalState(ctx context.Context) (localSnapshot, error) {
	snap := localSnapshot{
		hashes:      make(map[string]string),
		mutableData: make(map[string][]byte),
		blobPaths:   make(map[string]string),
	}
	var blobEntries []string

	err := s.WithReadLock(ctx, func() error {
		readMutable := func(rel, absPath string) error {
			data, err := os.ReadFile(absPath)
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			sum := sha256.Sum256(data)
			snap.hashes[rel] = hex.EncodeToString(sum[:])
			snap.mutableData[rel] = data
			return nil
		}

		for _, top := range []string{"board.yaml", "workflows.yaml", "tags.yaml", "prompts.yaml"} {
			if err := readMutable(top, filepath.Join(s.dataDir, top)); err != nil {
				return err
			}
		}
		if err := readMutable("settings.json", s.settingsPath); err != nil {
			return err
		}

		for _, sub := range []string{"cards", "runs"} {
			entries, err := os.ReadDir(filepath.Join(s.dataDir, sub))
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return err
			}
			for _, e := range entries {
				if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
					continue
				}
				rel := sub + "/" + e.Name()
				if !isAllowedBackupRelPath(rel) {
					continue
				}
				if err := readMutable(rel, filepath.Join(s.dataDir, sub, e.Name())); err != nil {
					return err
				}
			}
		}

		entries, err := os.ReadDir(filepath.Join(s.dataDir, "blobs"))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			rel := "blobs/" + e.Name()
			if !isAllowedBackupRelPath(rel) {
				continue
			}
			blobEntries = append(blobEntries, rel)
		}
		return nil
	})
	if err != nil {
		return localSnapshot{}, err
	}

	// Hash only newly observed immutable blobs; reuse cached hashes for existing ones.
	presentBlobs := make(map[string]struct{}, len(blobEntries))
	for _, rel := range blobEntries {
		presentBlobs[rel] = struct{}{}
		absPath := filepath.Join(s.dataDir, filepath.FromSlash(rel))
		sum, cached := s.blobHashes[rel]
		if !cached {
			var err error
			sum, err = sha256File(absPath)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return localSnapshot{}, err
			}
			s.blobHashes[rel] = sum
		}
		snap.hashes[rel] = sum
		snap.blobPaths[rel] = absPath
	}
	for rel := range s.blobHashes {
		if _, ok := presentBlobs[rel]; !ok {
			delete(s.blobHashes, rel)
		}
	}

	return snap, nil
}

// Backup mirrors the current local Tabby state (board, settings, workflows, tags,
// prompts, cards, events, run details, and blobs) to GCS using content-addressed
// objects and commits backup-manifest.json atomically. Unreferenced objects are
// retained for backupGCRetention before pruning so concurrent restores reading the
// previous manifest never hit missing objects.
func (s *BackupStore) Backup(ctx context.Context) (retErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.setSyncState("syncing", nil)
	defer func() {
		if retErr != nil {
			s.setSyncState("error", retErr)
		} else {
			s.setSyncState("synced", nil)
		}
	}()

	for attempt := range 8 {
		snap, err := s.snapshotLocalState(ctx)
		if err != nil {
			return fmt.Errorf("snapshot local state: %w", err)
		}

		var remoteManifest backupManifest
		var manifestGen int64
		raw, gen, err := s.obj.Get(ctx, manifestObject(s.prefix))
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("read remote backup manifest: %w", err)
			}
			remoteManifest.Files = map[string]string{}
			manifestGen = 0
		} else {
			if err := json.Unmarshal(raw, &remoteManifest); err != nil {
				return fmt.Errorf("parse remote backup manifest: %w", err)
			}
			if remoteManifest.Files == nil {
				remoteManifest.Files = map[string]string{}
			}
			manifestGen = gen
		}

		remoteHashes := make(map[string]struct{}, len(remoteManifest.Files))
		for _, h := range remoteManifest.Files {
			if isValidSHA256Hex(h) {
				remoteHashes[h] = struct{}{}
			}
		}

		// Upload content-addressed objects not yet referenced by the remote manifest.
		// Using ifGenerationMatch=0 makes identical content uploads idempotent and
		// leaves all previously referenced objects untouched until the manifest commits.
		uploaded := make(map[string]struct{})
		for rel, sum := range snap.hashes {
			if _, ok := remoteHashes[sum]; ok {
				continue
			}
			if _, ok := uploaded[sum]; ok {
				continue
			}
			objName := backupDataObject(s.prefix, sum)
			if data, ok := snap.mutableData[rel]; ok {
				_, putErr := s.obj.Put(ctx, objName, "application/octet-stream", data, int64Ptr(0))
				if putErr != nil && !errors.Is(putErr, ErrPreconditionFailed) {
					return fmt.Errorf("upload backup file %s: %w", rel, putErr)
				}
			} else if absPath, ok := snap.blobPaths[rel]; ok {
				f, err := os.Open(absPath)
				if err != nil {
					return fmt.Errorf("open %s for backup: %w", rel, err)
				}
				info, statErr := f.Stat()
				if statErr != nil {
					_ = f.Close()
					return statErr
				}
				_, putErr := s.obj.PutStream(ctx, objName, "application/octet-stream", f, info.Size(), int64Ptr(0))
				_ = f.Close()
				if putErr != nil && !errors.Is(putErr, ErrPreconditionFailed) {
					return fmt.Errorf("upload backup file %s: %w", rel, putErr)
				}
			}
			uploaded[sum] = struct{}{}
		}

		now := time.Now().UTC()
		nextHashes := make(map[string]struct{}, len(snap.hashes))
		for _, h := range snap.hashes {
			nextHashes[h] = struct{}{}
		}
		nextRetired := make(map[string]time.Time)
		var toPrune []string
		for h, retiredAt := range remoteManifest.Retired {
			if !isValidSHA256Hex(h) {
				continue
			}
			if _, reused := nextHashes[h]; reused {
				continue
			}
			if now.Sub(retiredAt) >= backupGCRetention {
				toPrune = append(toPrune, h)
			} else {
				nextRetired[h] = retiredAt
			}
		}
		for oldHash := range remoteHashes {
			if _, stillUsed := nextHashes[oldHash]; !stillUsed {
				if _, alreadyRetired := nextRetired[oldHash]; !alreadyRetired {
					nextRetired[oldHash] = now
				}
			}
		}
		if len(nextRetired) == 0 {
			nextRetired = nil
		}

		nextManifest := backupManifest{
			Version:   backupManifestVersion,
			UpdatedAt: now,
			Files:     snap.hashes,
			Retired:   nextRetired,
		}
		manifestBytes, err := json.MarshalIndent(nextManifest, "", "  ")
		if err != nil {
			return err
		}
		_, err = s.obj.Put(ctx, manifestObject(s.prefix), "application/json", manifestBytes, int64Ptr(manifestGen))
		if err == nil {
			// Manifest committed atomically; only prune objects whose retention window expired.
			for _, expiredHash := range toPrune {
				_ = s.obj.Delete(ctx, backupDataObject(s.prefix, expiredHash))
			}
			return nil
		}
		if !errors.Is(err, ErrPreconditionFailed) {
			return fmt.Errorf("write backup manifest: %w", err)
		}
		if err := sleepBackoff(ctx, attempt); err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: backup manifest contention", store.ErrRevisionConflict)
}

// Restore downloads the mirrored backup from GCS into s.dataDir and s.settingsPath,
// verifying SHA-256 checksums and swapping local state atomically under s.Store's write lock.
func (s *BackupStore) Restore(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	err := s.WithWriteLock(ctx, func() error {
		if err := RestoreBackup(ctx, s.obj, s.prefix, s.dataDir, s.settingsPath); err != nil {
			return err
		}
		clear(s.blobHashes)
		return nil
	})
	if err != nil {
		s.setSyncState("error", err)
		return err
	}
	s.setSyncState("synced", nil)
	return nil
}

func streamObjectToFile(ctx context.Context, obj ObjectStore, objName, dstPath, expectedHash string, perm os.FileMode) error {
	rc, err := obj.OpenRange(ctx, objName, 0)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), rc)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if hex.EncodeToString(h.Sum(nil)) != expectedHash {
		return fmt.Errorf("checksum mismatch")
	}
	return nil
}

func copyStagedFile(srcPath, dstPath string, perm os.FileMode) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// RestoreBackup restores a GCS backup into dataDir and settingsPath.
// It validates every manifest path and checksum upfront, stages all downloaded files
// in a temporary directory, and only swaps them into place once every file is verified.
// It returns store.ErrNotFound if no backup manifest exists at prefix.
func RestoreBackup(ctx context.Context, obj ObjectStore, prefix, dataDir, settingsPath string) error {
	if obj == nil {
		return fmt.Errorf("%w: gcs ObjectStore is required", store.ErrInvalidInput)
	}
	if strings.TrimSpace(dataDir) == "" {
		return fmt.Errorf("%w: dataDir must not be empty", store.ErrInvalidInput)
	}
	absData, err := domain.ExpandAbsPath(dataDir)
	if err != nil {
		return fmt.Errorf("resolve dataDir: %w", err)
	}
	if strings.TrimSpace(settingsPath) == "" {
		settingsPath = filepath.Join(absData, "settings.json")
	} else if settingsPath, err = domain.ExpandAbsPath(settingsPath); err != nil {
		return fmt.Errorf("resolve settingsPath: %w", err)
	}

	prefix = normalizePrefix(prefix)
	if prefix == "" {
		prefix = defaultPrefix
	}
	raw, _, err := obj.Get(ctx, manifestObject(prefix))
	if err != nil {
		return err
	}
	var manifest backupManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("parse backup manifest: %w", err)
	}

	// Phase 1: Validate every manifest path and SHA-256 checksum upfront before touching disk.
	for rel, expectedHash := range manifest.Files {
		if !isAllowedBackupRelPath(rel) {
			return fmt.Errorf("%w: unsafe backup file path %q", store.ErrInvalidInput, rel)
		}
		if !isValidSHA256Hex(expectedHash) {
			return fmt.Errorf("%w: invalid sha256 checksum %q for %s", store.ErrInvalidInput, expectedHash, rel)
		}
		if rel != "settings.json" {
			target := filepath.Join(absData, filepath.FromSlash(rel))
			if err := pathguard.EnsureConfined([]string{absData}, target); err != nil {
				return fmt.Errorf("%w: restored path %q escapes dataDir", store.ErrInvalidInput, rel)
			}
		}
	}

	// Phase 2: Stage all downloaded and checksum-verified files in a sibling temp directory.
	parentDir := filepath.Dir(absData)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("create parent directory: %w", err)
	}
	stageDir, err := os.MkdirTemp(parentDir, ".tabby-restore-*")
	if err != nil {
		return fmt.Errorf("create restore staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	for _, sub := range []string{"cards", "blobs", "runs"} {
		if err := os.MkdirAll(filepath.Join(stageDir, sub), 0o755); err != nil {
			return fmt.Errorf("create staged %s directory: %w", sub, err)
		}
	}

	stagedByHash := make(map[string]string, len(manifest.Files))
	for rel, expectedHash := range manifest.Files {
		perm := os.FileMode(0o644)
		if rel == "settings.json" {
			perm = 0o600
		}
		stagedPath := filepath.Join(stageDir, filepath.FromSlash(rel))
		if prevPath, ok := stagedByHash[expectedHash]; ok {
			if err := copyStagedFile(prevPath, stagedPath, perm); err != nil {
				return fmt.Errorf("stage %s: %w", rel, err)
			}
			continue
		}
		if err := streamObjectToFile(ctx, obj, backupDataObject(prefix, expectedHash), stagedPath, expectedHash, perm); err != nil {
			return fmt.Errorf("download backup file %s: %w", rel, err)
		}
		stagedByHash[expectedHash] = stagedPath
	}

	// Phase 3: Commit verified staged state atomically into dataDir and settingsPath.
	// Roll back all committed renames on any failure, and write settings.json last.
	return commitStagedLocalState(absData, stageDir, func(name string) bool {
		_, ok := manifest.Files[name]
		return ok
	}, func() error {
		if _, hasSettings := manifest.Files["settings.json"]; !hasSettings {
			return nil
		}
		settingsBytes, err := os.ReadFile(filepath.Join(stageDir, "settings.json"))
		if err != nil {
			return fmt.Errorf("read staged settings.json: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
			return fmt.Errorf("create settings directory: %w", err)
		}
		if err := pathguard.WriteFileAtomic(settingsPath, settingsBytes, 0o600); err != nil {
			return fmt.Errorf("restore settings.json: %w", err)
		}
		return nil
	})
}

func (s *BackupStore) runBackgroundSync() {
	defer close(s.bgDone)

	var (
		dirty        bool
		retryAttempt int
		retryTimer   *time.Timer
		retryCh      <-chan time.Time
	)
	stopRetry := func() {
		if retryTimer != nil {
			if !retryTimer.Stop() {
				select {
				case <-retryTimer.C:
				default:
				}
			}
			retryTimer = nil
		}
		retryCh = nil
	}
	defer stopRetry()

	runBackup := func() error {
		err := s.Backup(s.bgCtx)
		if err == nil {
			dirty = false
			retryAttempt = 0
			stopRetry()
			return nil
		}
		// Keep dirty=true and schedule exponential retry so transient errors are never dropped.
		dirty = true
		delay := min(backupRetryBase<<min(retryAttempt, 5), backupRetryMax)
		retryAttempt++
		stopRetry()
		retryTimer = time.NewTimer(delay)
		retryCh = retryTimer.C
		return err
	}

	drainDirty := func() {
		select {
		case <-s.dirtyCh:
			dirty = true
		default:
		}
	}

	for {
		select {
		case <-s.closeCh:
			drainDirty()
			var err error
			if dirty {
				closeCtx, cancel := context.WithTimeout(s.bgCtx, s.closeTimeout)
				err = s.Backup(closeCtx)
				cancel()
			}
			s.closeErrCh <- err
			return

		case req := <-s.flushCh:
			drainDirty()
			var err error
			if dirty {
				err = runBackup()
			}
			req.resp <- err

		case <-s.dirtyCh:
			dirty = true
			_ = runBackup()

		case <-retryCh:
			retryCh = nil
			retryTimer = nil
			if dirty {
				_ = runBackup()
			}
		}
	}
}

func (s *BackupStore) mirrorAfterWrite(ctx context.Context) error {
	if !s.async {
		return s.Backup(ctx)
	}
	s.statusMu.Lock()
	if s.syncState != "syncing" {
		s.syncState = "pending"
	}
	s.statusMu.Unlock()
	select {
	case s.dirtyCh <- struct{}{}:
	default:
	}
	return nil
}

// Flush waits for all previously queued async backup operations to complete and
// returns any sync error. In synchronous mode it runs Backup(ctx).
func (s *BackupStore) Flush(ctx context.Context) error {
	if !s.async {
		return s.Backup(ctx)
	}
	req := flushReq{resp: make(chan error, 1)}
	select {
	case s.flushCh <- req:
	case <-s.bgDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-req.resp:
		return err
	case <-s.bgDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close flushes any pending async backup (bounded by CloseTimeout) and stops
// the background worker. It is safe to call Close multiple times.
func (s *BackupStore) Close() error {
	if !s.async {
		return nil
	}
	s.closeOnce.Do(func() {
		timer := time.AfterFunc(s.closeTimeout, s.bgCancel)
		close(s.closeCh)
		<-s.bgDone
		timer.Stop()
		s.bgCancel()
		s.closeErr = <-s.closeErrCh
	})
	return s.closeErr
}

// SPDX-License-Identifier: Apache-2.0

package gcs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	localstore "github.com/danicat/tabby/internal/store/local"
)

// ManagerConfig configures a live-switchable Tabby storage Manager.
type ManagerConfig struct {
	DataDir      string
	SettingsPath string
	Initial      domain.StorageConfig
	ForceRestore bool
	SyncBackup   bool // for deterministic tests; false uses async coalescing backup
	// ClientFactory overrides GCS client construction (used by tests).
	ClientFactory func(ClientConfig) (ObjectStore, error)
}

// Manager wraps the active store.Repository (local, GCS backup, or GCS remote)
// and supports live reconfiguration, status reporting, and on-demand backup/restore.
type Manager struct {
	dataDir       string
	settingsPath  string
	syncBackup    bool
	clientFactory func(ClientConfig) (ObjectStore, error)

	configMu sync.Mutex
	mu       sync.RWMutex
	cfg      domain.StorageConfig
	repo     store.Repository
}

var (
	_ store.Repository = (*Manager)(nil)
	_ io.Closer        = (*Manager)(nil)
)

// LoadSavedStorageConfig reads any persisted storage config from settingsPath.
// Returns (nil, nil) if settingsPath does not exist or has no storage section.
func LoadSavedStorageConfig(settingsPath string) (*domain.StorageConfig, error) {
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var s domain.Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if s.Storage == nil {
		return nil, nil
	}
	norm, err := domain.NormalizeStorageConfig(*s.Storage)
	if err != nil {
		return nil, err
	}
	return &norm, nil
}

// NewManager initializes a Manager with the requested initial storage mode.
func NewManager(ctx context.Context, cfg ManagerConfig) (*Manager, error) {
	norm, err := domain.NormalizeStorageConfig(cfg.Initial)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	if cfg.ForceRestore && norm.Mode != domain.StorageModeBackup {
		return nil, fmt.Errorf("%w: --gcs-restore is only supported in backup mode (got %q)", store.ErrInvalidInput, norm.Mode)
	}
	settingsPath := strings.TrimSpace(cfg.SettingsPath)
	if settingsPath == "" && strings.TrimSpace(cfg.DataDir) != "" {
		settingsPath = filepath.Join(cfg.DataDir, "settings.json")
	}
	factory := cfg.ClientFactory
	if factory == nil {
		factory = func(cc ClientConfig) (ObjectStore, error) {
			return NewClient(cc)
		}
	}
	m := &Manager{
		dataDir:       cfg.DataDir,
		settingsPath:  settingsPath,
		syncBackup:    cfg.SyncBackup,
		clientFactory: factory,
	}
	repo, err := m.openRepo(ctx, norm, cfg.ForceRestore, nil)
	if err != nil {
		return nil, err
	}
	m.cfg = norm
	m.repo = repo
	return m, nil
}

func (m *Manager) openRepo(ctx context.Context, cfg domain.StorageConfig, forceRestore bool, seedFrom store.Repository) (store.Repository, error) {
	switch cfg.Mode {
	case domain.StorageModeLocal, "":
		return localstore.New(m.dataDir, m.settingsPath)
	case domain.StorageModeBackup:
		obj, err := m.clientFactory(ClientConfig{
			Bucket:   cfg.Bucket,
			Endpoint: cfg.Endpoint,
		})
		if err != nil {
			return nil, fmt.Errorf("backup mode requires a GCS bucket: %w", err)
		}
		return NewBackupStore(ctx, BackupConfig{
			DataDir:      m.dataDir,
			SettingsPath: m.settingsPath,
			Objects:      obj,
			Prefix:       cfg.Prefix,
			Async:        !m.syncBackup,
			AutoRestore:  true,
			ForceRestore: forceRestore,
		})
	case domain.StorageModeRemote:
		obj, err := m.clientFactory(ClientConfig{
			Bucket:   cfg.Bucket,
			Endpoint: cfg.Endpoint,
		})
		if err != nil {
			return nil, fmt.Errorf("remote mode requires a GCS bucket: %w", err)
		}
		return NewRemoteStore(ctx, RemoteConfig{
			Objects:  obj,
			Prefix:   cfg.Prefix,
			SeedFrom: seedFrom,
		})
	default:
		return nil, fmt.Errorf("%w: invalid storage mode %q: must be local, backup, or remote", store.ErrInvalidInput, cfg.Mode)
	}
}

func (m *Manager) current() store.Repository {
	m.mu.RLock()
	r := m.repo
	m.mu.RUnlock()
	return r
}

// Status reports the active storage backend, target bucket/prefix, and live sync state.
func (m *Manager) Status() domain.StorageStatus {
	m.mu.RLock()
	r := m.repo
	cfg := m.cfg
	m.mu.RUnlock()

	if st, ok := r.(interface{ Status() domain.StorageStatus }); ok {
		out := st.Status()
		if out.Bucket == "" {
			out.Bucket = cfg.Bucket
		}
		if out.Prefix == "" {
			out.Prefix = cfg.Prefix
		}
		if out.Endpoint == "" {
			out.Endpoint = cfg.Endpoint
		}
		return out
	}
	return domain.StorageStatus{
		Mode:      domain.StorageModeLocal,
		Bucket:    cfg.Bucket,
		Prefix:    cfg.Prefix,
		Endpoint:  cfg.Endpoint,
		SyncState: "local",
	}
}

// Configure validates cfg, opens the target backend, swaps the active repository
// atomically, closes the previous store, and persists the choice to local settings.json.
func (m *Manager) Configure(ctx context.Context, in domain.StorageConfig) (domain.StorageStatus, error) {
	m.configMu.Lock()
	defer m.configMu.Unlock()

	norm, err := domain.NormalizeStorageConfig(in)
	if err != nil {
		return m.Status(), fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	prevRepo := m.current()

	// When leaving Remote mode for Local or Backup, snapshot the latest remote board
	// atomically into local disk so local files never revert to stale pre-switch state.
	// If the remote store is unreachable while returning to Local, allow escaping back
	// to Local instead of trapping the user in a broken remote backend.
	if rs, ok := prevRepo.(*RemoteStore); ok && norm.Mode != domain.StorageModeRemote {
		if err := exportRemoteToLocal(ctx, rs, m.dataDir); err != nil && norm.Mode == domain.StorageModeBackup {
			return m.Status(), fmt.Errorf("sync remote board before switching to backup: %w", err)
		}
	}

	// When switching from Local or Backup to Remote, seed an empty remote prefix from
	// the current local board (with ifGenerationMatch=0). Existing remote boards are
	// never overwritten.
	var seedFrom store.Repository
	if norm.Mode == domain.StorageModeRemote {
		if _, isRemote := prevRepo.(*RemoteStore); !isRemote {
			if bs, ok := prevRepo.(*BackupStore); ok && bs.async {
				_ = bs.Flush(ctx)
			}
			seedFrom = prevRepo
		}
	}

	// Open and synchronously validate the new repository first so a bad bucket,
	// unreachable endpoint, or missing credentials never disrupt the active store.
	nextRepo, err := m.openRepo(ctx, norm, false, seedFrom)
	if err != nil {
		return m.Status(), err
	}
	if bs, ok := nextRepo.(*BackupStore); ok && bs.async {
		if err := bs.Flush(ctx); err != nil {
			_ = bs.Close()
			return m.Status(), fmt.Errorf("verify GCS backup connectivity: %w", err)
		}
	}

	// Preserve existing Theme / ShowPrompts / EnableGCSStorage; fall back to local
	// settings.json if the previous store is unreachable.
	curSettings, err := prevRepo.GetSettings(ctx)
	if err != nil {
		curSettings = readLocalSettings(m.settingsPath)
	} else if _, wasRemote := prevRepo.(*RemoteStore); wasRemote {
		// Remote settings.json strips host-local EnableGCSStorage, so preserve
		// the local flag when leaving Remote mode.
		curSettings.EnableGCSStorage = readLocalSettings(m.settingsPath).EnableGCSStorage
	}
	if norm.Mode != domain.StorageModeLocal {
		curSettings.EnableGCSStorage = true
	}
	cfgCopy := norm
	curSettings.Storage = &cfgCopy

	m.mu.Lock()
	prev := m.repo
	m.repo = nextRepo
	m.cfg = norm
	m.mu.Unlock()

	if closer, ok := prev.(io.Closer); ok {
		_ = closer.Close()
	}

	if norm.Mode == domain.StorageModeRemote {
		if err := writeLocalSettings(m.settingsPath, curSettings); err != nil {
			return m.Status(), fmt.Errorf("save storage settings: %w", err)
		}
	} else {
		if err := nextRepo.SaveSettings(ctx, curSettings); err != nil {
			return m.Status(), fmt.Errorf("save storage settings: %w", err)
		}
		if bs, ok := nextRepo.(*BackupStore); ok && bs.async {
			if err := bs.Flush(ctx); err != nil {
				return m.Status(), fmt.Errorf("backup storage settings: %w", err)
			}
		}
	}
	return m.Status(), nil
}

func readLocalSettings(settingsPath string) domain.Settings {
	if strings.TrimSpace(settingsPath) == "" {
		return domain.Settings{Theme: "system"}
	}
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		return domain.Settings{Theme: "system"}
	}
	var s domain.Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return domain.Settings{Theme: "system"}
	}
	if strings.TrimSpace(s.Theme) == "" {
		s.Theme = "system"
	}
	return s
}

func writeLocalSettings(settingsPath string, s domain.Settings) error {
	if strings.TrimSpace(settingsPath) == "" {
		return nil
	}
	if strings.TrimSpace(s.Theme) == "" {
		s.Theme = "system"
	}
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return pathguard.WriteFileAtomic(settingsPath, append(raw, '\n'), 0o600)
}

// BackupNow runs an immediate synchronous GCS backup when active mode is backup.
func (m *Manager) BackupNow(ctx context.Context) (domain.StorageStatus, error) {
	bs, ok := m.current().(*BackupStore)
	if !ok {
		return m.Status(), fmt.Errorf("%w: manual backup is only available in GCS backup mode", store.ErrInvalidInput)
	}
	if err := bs.Backup(ctx); err != nil {
		return m.Status(), err
	}
	return m.Status(), nil
}

// RestoreBackup restores local Tabby state from GCS when active mode is backup.
func (m *Manager) RestoreBackup(ctx context.Context) (domain.StorageStatus, error) {
	bs, ok := m.current().(*BackupStore)
	if !ok {
		return m.Status(), fmt.Errorf("%w: restore from GCS is only available in GCS backup mode", store.ErrInvalidInput)
	}
	if err := bs.Restore(ctx); err != nil {
		return m.Status(), err
	}
	return m.Status(), nil
}

// Close closes the active repository if it implements io.Closer.
func (m *Manager) Close() error {
	m.configMu.Lock()
	defer m.configMu.Unlock()
	m.mu.RLock()
	r := m.repo
	m.mu.RUnlock()
	if closer, ok := r.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// --- store.Repository delegation ---

func (m *Manager) Revision(ctx context.Context) (uint64, error) {
	return m.current().Revision(ctx)
}

func (m *Manager) GetSettings(ctx context.Context) (domain.Settings, error) {
	s, err := m.current().GetSettings(ctx)
	if err != nil {
		return domain.Settings{}, err
	}
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()
	if cfg.Mode != domain.StorageModeLocal {
		s.EnableGCSStorage = true
	}
	s.Storage = &cfg
	return s, nil
}

func (m *Manager) SaveSettings(ctx context.Context, s domain.Settings) error {
	m.mu.RLock()
	cfg := m.cfg
	r := m.repo
	m.mu.RUnlock()

	if cfg.Mode == domain.StorageModeRemote {
		// Strip host-local StorageConfig and feature flag before writing shared remote settings.json.
		remoteSettings := s
		remoteSettings.Storage = nil
		remoteSettings.EnableGCSStorage = false
		if err := r.SaveSettings(ctx, remoteSettings); err != nil {
			return err
		}
		localSettings := s
		cfgCopy := cfg
		localSettings.Storage = &cfgCopy
		if err := writeLocalSettings(m.settingsPath, localSettings); err != nil && !errors.Is(err, os.ErrPermission) {
			return err
		}
		return nil
	}

	if s.Storage == nil {
		cfgCopy := cfg
		s.Storage = &cfgCopy
	}
	return r.SaveSettings(ctx, s)
}

func (m *Manager) GetBoard(ctx context.Context) (domain.Board, error) {
	return m.current().GetBoard(ctx)
}

func (m *Manager) SaveBoard(ctx context.Context, b domain.Board) (domain.Board, error) {
	return m.current().SaveBoard(ctx, b)
}

func (m *Manager) ListWorkflows(ctx context.Context) ([]domain.Workflow, error) {
	return m.current().ListWorkflows(ctx)
}

func (m *Manager) SaveWorkflow(ctx context.Context, w domain.Workflow) (domain.Workflow, error) {
	return m.current().SaveWorkflow(ctx, w)
}

func (m *Manager) DeleteWorkflow(ctx context.Context, name string) error {
	return m.current().DeleteWorkflow(ctx, name)
}

func (m *Manager) ListTags(ctx context.Context) ([]domain.TagDef, error) {
	return m.current().ListTags(ctx)
}

func (m *Manager) SaveTag(ctx context.Context, t domain.TagDef) (domain.TagDef, error) {
	return m.current().SaveTag(ctx, t)
}

func (m *Manager) DeleteTag(ctx context.Context, name string) error {
	return m.current().DeleteTag(ctx, name)
}

func (m *Manager) ListPrompts(ctx context.Context) ([]domain.Prompt, error) {
	return m.current().ListPrompts(ctx)
}

func (m *Manager) SavePrompt(ctx context.Context, p domain.Prompt, previousName string) (domain.Prompt, error) {
	return m.current().SavePrompt(ctx, p, previousName)
}

func (m *Manager) DeletePrompt(ctx context.Context, name string) error {
	return m.current().DeletePrompt(ctx, name)
}

func (m *Manager) ListCards(ctx context.Context, f domain.CardFilter) ([]domain.CardSummary, error) {
	return m.current().ListCards(ctx, f)
}

func (m *Manager) ListFullCards(ctx context.Context) ([]domain.Card, error) {
	return m.current().ListFullCards(ctx)
}

func (m *Manager) ListArchivedFullCards(ctx context.Context) ([]domain.Card, error) {
	return m.current().ListArchivedFullCards(ctx)
}

func (m *Manager) GetCard(ctx context.Context, cardID string) (domain.Card, error) {
	return m.current().GetCard(ctx, cardID)
}

func (m *Manager) CreateCard(ctx context.Context, in domain.CreateCard) (domain.Card, error) {
	return m.current().CreateCard(ctx, in)
}

func (m *Manager) UpdateCard(ctx context.Context, in domain.UpdateCard) (domain.Card, error) {
	return m.current().UpdateCard(ctx, in)
}

func (m *Manager) MoveCards(ctx context.Context, in domain.MoveCards) ([]domain.Card, error) {
	return m.current().MoveCards(ctx, in)
}

func (m *Manager) ReorderColumn(ctx context.Context, colID string, cardIDs []string) error {
	return m.current().ReorderColumn(ctx, colID, cardIDs)
}

func (m *Manager) ArchiveCard(ctx context.Context, cardID string, outcome domain.ArchiveOutcome, reason string, author domain.Author) (domain.Card, error) {
	return m.current().ArchiveCard(ctx, cardID, outcome, reason, author)
}

func (m *Manager) UnarchiveCard(ctx context.Context, cardID, toColumn string, author domain.Author) (domain.Card, error) {
	return m.current().UnarchiveCard(ctx, cardID, toColumn, author)
}

func (m *Manager) ArchiveColumn(ctx context.Context, colID string, author domain.Author) (int, error) {
	return m.current().ArchiveColumn(ctx, colID, author)
}

func (m *Manager) DeleteCard(ctx context.Context, cardID string) error {
	return m.current().DeleteCard(ctx, cardID)
}

func (m *Manager) ClearColumn(ctx context.Context, colID string) (int, error) {
	return m.current().ClearColumn(ctx, colID)
}

func (m *Manager) RemoveCardMedia(ctx context.Context, cardID string, blobIDs []string, author domain.Author, overrideLease bool) (domain.Card, int, error) {
	return m.current().RemoveCardMedia(ctx, cardID, blobIDs, author, overrideLease)
}

func (m *Manager) AppendEvent(ctx context.Context, cardID string, ev domain.Event) (domain.Event, error) {
	return m.current().AppendEvent(ctx, cardID, ev)
}

func (m *Manager) ClaimCard(ctx context.Context, cardID string, lease domain.RunLease) (domain.Card, error) {
	return m.current().ClaimCard(ctx, cardID, lease)
}

func (m *Manager) SetLeaseBackendRunID(ctx context.Context, cardID, leaseRunID, backendRunID string) error {
	return m.current().SetLeaseBackendRunID(ctx, cardID, leaseRunID, backendRunID)
}

func (m *Manager) ReleaseClaim(ctx context.Context, cardID, runID string) (domain.Card, error) {
	return m.current().ReleaseClaim(ctx, cardID, runID)
}

func (m *Manager) SaveRunDetail(ctx context.Context, detail domain.RunDetail) error {
	return m.current().SaveRunDetail(ctx, detail)
}

func (m *Manager) GetRunDetail(ctx context.Context, cardID string) (domain.RunDetail, error) {
	return m.current().GetRunDetail(ctx, cardID)
}

func (m *Manager) PutBlob(ctx context.Context, fileName string, r io.Reader) (domain.MediaRef, error) {
	return m.current().PutBlob(ctx, fileName, r)
}

func (m *Manager) StatBlob(ctx context.Context, blobID string) (domain.MediaRef, error) {
	return m.current().StatBlob(ctx, blobID)
}

func (m *Manager) OpenBlob(ctx context.Context, blobID string) (io.ReadSeekCloser, string, error) {
	return m.current().OpenBlob(ctx, blobID)
}

// LocalBlobPath delegates to the active repository when it is backed by a local
// filesystem blob directory, returning ("", false) for remote-only stores.
func (m *Manager) LocalBlobPath(blobID string) (string, bool) {
	if resolver, ok := m.current().(store.LocalBlobPathResolver); ok {
		return resolver.LocalBlobPath(blobID)
	}
	return "", false
}

func (m *Manager) SweepOrphanBlobs(ctx context.Context, graceWindow time.Duration) (domain.BlobGCResult, error) {
	return m.current().SweepOrphanBlobs(ctx, graceWindow)
}

func (m *Manager) DiscoverWorkspaces(ctx context.Context) ([]domain.DiscoveredWorkspace, error) {
	return m.current().DiscoverWorkspaces(ctx)
}

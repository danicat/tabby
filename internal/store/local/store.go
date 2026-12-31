// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	"gopkg.in/yaml.v3"
)

var _ store.Repository = (*Store)(nil)

// Store implements store.Repository over flat YAML/Markdown/NDJSON files under dataDir.
type Store struct {
	dataDir, settingsPath string
	mu, settingsMu        sync.RWMutex
	onMutate              func(context.Context) error
}

// SetOnMutate registers a hook invoked after any local state mutation commits
// (once internal locks are released). Returning a non-nil error propagates it
// to the caller of the mutating method.
func (s *Store) SetOnMutate(fn func(context.Context) error) {
	s.mu.Lock()
	s.onMutate = fn
	s.mu.Unlock()
}

func (s *Store) notifyMutated(ctx context.Context) error {
	s.mu.RLock()
	fn := s.onMutate
	s.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(ctx)
}

// New opens or initializes a flat single-board Tabby store under dataDir.
// settingsPath holds host-local UI prefs and defaults to filepath.Join(dataDir, "settings.json").
func New(dataDir, settingsPath string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("%w: dataDir must not be empty", store.ErrInvalidInput)
	}
	absData, err := domain.ExpandAbsPath(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve dataDir: %w", err)
	}
	for _, sub := range []string{"cards", "blobs", "runs"} {
		if err := os.MkdirAll(filepath.Join(absData, sub), 0o755); err != nil {
			return nil, fmt.Errorf("create %s directory: %w", sub, err)
		}
	}
	if strings.TrimSpace(settingsPath) == "" {
		settingsPath = filepath.Join(absData, "settings.json")
	} else if settingsPath, err = domain.ExpandAbsPath(settingsPath); err != nil {
		return nil, fmt.Errorf("resolve settingsPath: %w", err)
	}
	s := &Store{dataDir: absData, settingsPath: settingsPath}
	err = s.withLock(context.Background(), true, func() error {
		if _, err := os.Stat(filepath.Join(s.dataDir, "board.yaml")); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		return s.writeBoardLocked(domain.Board{
			Columns: domain.DefaultColumns(), ColumnOrder: map[string][]string{}, Revision: 1, UpdatedAt: time.Now().UTC(),
		})
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) withLock(ctx context.Context, exclusive bool, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if exclusive {
		s.mu.Lock()
		defer s.mu.Unlock()
	} else {
		s.mu.RLock()
		defer s.mu.RUnlock()
	}
	lf, err := os.OpenFile(filepath.Join(s.dataDir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open store lock: %w", err)
	}
	defer func() { _ = lf.Close() }()
	if exclusive {
		err = lockFileExclusive(lf)
	} else {
		err = lockFileShared(lf)
	}
	if err != nil {
		return fmt.Errorf("acquire store lock: %w", err)
	}
	defer func() { _ = unlockFile(lf) }()
	return fn()
}

// WithReadLock executes fn while holding both the board/card shared lock and the
// settings read lock so callers (such as BackupStore) can capture a consistent
// point-in-time snapshot without racing concurrent local writes.
func (s *Store) WithReadLock(ctx context.Context, fn func() error) error {
	return s.withLock(ctx, false, func() error {
		s.settingsMu.RLock()
		defer s.settingsMu.RUnlock()
		return fn()
	})
}

// WithWriteLock executes fn while holding both the board/card exclusive lock and
// the settings write lock (used by Restore to replace local state safely).
func (s *Store) WithWriteLock(ctx context.Context, fn func() error) error {
	return s.withLock(ctx, true, func() error {
		s.settingsMu.Lock()
		defer s.settingsMu.Unlock()
		return fn()
	})
}

func (s *Store) withMutate(ctx context.Context, fn func(b *domain.Board, now time.Time) (bool, error)) error {
	mutated := false
	err := s.withLock(ctx, true, func() error {
		b, err := s.readBoardLocked()
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		b.Revision++
		b.UpdatedAt = now
		dirty, err := fn(&b, now)
		if err != nil || !dirty {
			return err
		}
		if err := s.writeBoardLocked(b); err != nil {
			return err
		}
		mutated = true
		return nil
	})
	if err != nil || !mutated {
		return err
	}
	return s.notifyMutated(ctx)
}

func (s *Store) readBoardLocked() (domain.Board, error) {
	raw, err := os.ReadFile(filepath.Join(s.dataDir, "board.yaml"))
	if err != nil {
		if os.IsNotExist(err) {
			return domain.Board{}, fmt.Errorf("%w: board.yaml", store.ErrNotFound)
		}
		return domain.Board{}, err
	}
	var b domain.Board
	if err := yaml.Unmarshal(raw, &b); err != nil {
		return domain.Board{}, fmt.Errorf("parse board.yaml: %w", err)
	}
	if b.ColumnOrder == nil {
		b.ColumnOrder = make(map[string][]string)
	}
	return b, nil
}

func (s *Store) writeBoardLocked(b domain.Board) error {
	raw, err := yaml.Marshal(b)
	if err != nil {
		return err
	}
	return pathguard.WriteFileAtomic(filepath.Join(s.dataDir, "board.yaml"), raw, 0o644)
}

func (s *Store) Revision(ctx context.Context) (uint64, error) {
	b, err := s.GetBoard(ctx)
	return b.Revision, err
}

func (s *Store) GetSettings(ctx context.Context) (domain.Settings, error) {
	if err := ctx.Err(); err != nil {
		return domain.Settings{}, err
	}
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	raw, err := os.ReadFile(s.settingsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return domain.NormalizeSettings(domain.Settings{Theme: "system"}), nil
		}
		return domain.Settings{}, err
	}
	var out domain.Settings
	if err := json.Unmarshal(raw, &out); err != nil {
		return domain.Settings{}, fmt.Errorf("parse settings: %w", err)
	}
	return domain.NormalizeSettings(out), nil
}

func (s *Store) SaveSettings(ctx context.Context, in domain.Settings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := domain.ValidateSettings(in); err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	in = domain.NormalizeSettings(in)
	s.settingsMu.Lock()
	raw, err := json.MarshalIndent(in, "", "  ")
	if err == nil {
		err = pathguard.WriteFileAtomic(s.settingsPath, append(raw, '\n'), 0o600)
	}
	s.settingsMu.Unlock()
	if err != nil {
		return err
	}
	return s.notifyMutated(ctx)
}

func (s *Store) GetBoard(ctx context.Context) (domain.Board, error) {
	var out domain.Board
	err := s.withLock(ctx, false, func() error {
		var err error
		out, err = s.readBoardLocked()
		return err
	})
	return out, err
}

func (s *Store) SaveBoard(ctx context.Context, in domain.Board) (domain.Board, error) {
	in, err := store.NormalizeAndValidateBoard(in)
	if err != nil {
		return domain.Board{}, err
	}
	var saved domain.Board
	err = s.withLock(ctx, true, func() error {
		existing, err := s.readBoardLocked()
		if err != nil {
			return err
		}
		cards, err := s.loadAllCardsLocked(false)
		if err != nil {
			return err
		}
		next, err := store.ApplySaveBoard(existing, in, cards, time.Now().UTC())
		if err != nil {
			return err
		}
		saved = next
		return s.writeBoardLocked(next)
	})
	if err != nil {
		return saved, err
	}
	return saved, s.notifyMutated(ctx)
}

func (s *Store) DiscoverWorkspaces(ctx context.Context) ([]domain.DiscoveredWorkspace, error) {
	b, err := s.GetBoard(ctx)
	if err != nil {
		return nil, err
	}
	return DiscoverWorkspaces(b.WorkspaceRoots)
}

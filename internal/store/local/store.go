// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

func (s *Store) withMutate(ctx context.Context, fn func(b *domain.Board, now time.Time) (bool, error)) error {
	return s.withLock(ctx, true, func() error {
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
		return s.writeBoardLocked(b)
	})
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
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
			return domain.Settings{Theme: "system"}, nil
		}
		return domain.Settings{}, err
	}
	var out domain.Settings
	if err := json.Unmarshal(raw, &out); err != nil {
		return domain.Settings{}, fmt.Errorf("parse settings: %w", err)
	}
	if out.Theme == "" {
		out.Theme = "system"
	}
	return out, nil
}

func (s *Store) SaveSettings(ctx context.Context, in domain.Settings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := domain.ValidateSettings(in); err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	if strings.TrimSpace(in.Theme) == "" {
		in.Theme = "system"
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	raw, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return err
	}
	return pathguard.WriteFileAtomic(s.settingsPath, append(raw, '\n'), 0o600)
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
	for i := range in.Columns {
		if in.Columns[i].State == "" {
			in.Columns[i].State = domain.ColumnStatePlay
		}
		if wf := strings.TrimSpace(in.Columns[i].Workflow); wf != "" {
			norm, err := domain.NormalizeWorkflowName(wf)
			if err != nil {
				return domain.Board{}, fmt.Errorf("%w: column %q has %v", store.ErrInvalidInput, in.Columns[i].ID, err)
			}
			in.Columns[i].Workflow = norm
		} else {
			in.Columns[i].Workflow = ""
		}
	}
	in.WorkspaceRoots = domain.DedupeStrings(in.WorkspaceRoots)
	in.DefaultModel = strings.TrimSpace(in.DefaultModel)
	if err := domain.ValidateBoard(in); err != nil {
		return domain.Board{}, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	var saved domain.Board
	err := s.withLock(ctx, true, func() error {
		existing, err := s.readBoardLocked()
		if err != nil {
			return err
		}
		if in.Revision > 0 && in.Revision != existing.Revision {
			return fmt.Errorf("%w: board is at revision %d, want %d", store.ErrRevisionConflict, existing.Revision, in.Revision)
		}
		newCols := make(map[string]bool, len(in.Columns))
		for _, c := range in.Columns {
			newCols[c.ID] = true
		}
		cards, err := s.loadAllCardsLocked(false)
		if err != nil {
			return err
		}
		for _, c := range cards {
			if c.Archived {
				continue
			}
			if !newCols[c.Column] {
				return fmt.Errorf("%w: cannot remove column %q with active card %s", store.ErrInvalidInput, c.Column, c.ID)
			}
		}
		order := make(map[string][]string, len(in.Columns))
		for _, c := range in.Columns {
			if ids := existing.ColumnOrder[c.ID]; len(ids) > 0 {
				order[c.ID] = ids
			}
		}
		in.ColumnOrder, in.NextCardNum, in.Revision, in.UpdatedAt = order, existing.NextCardNum, existing.Revision+1, time.Now().UTC()
		saved = in
		return s.writeBoardLocked(in)
	})
	return saved, err
}

func (s *Store) DiscoverWorkspaces(ctx context.Context) ([]domain.DiscoveredWorkspace, error) {
	b, err := s.GetBoard(ctx)
	if err != nil {
		return nil, err
	}
	return DiscoverWorkspaces(b.WorkspaceRoots)
}

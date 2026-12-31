// SPDX-License-Identifier: Apache-2.0

package gcs

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	localstore "github.com/danicat/tabby/internal/store/local"
)

const (
	defaultPrefix     = "tabby"
	defaultMaxRetries = 64
	baseRetryBackoff  = 2 * time.Millisecond
	maxRetryBackoff   = 100 * time.Millisecond
)

var _ store.Repository = (*RemoteStore)(nil)

// RemoteConfig configures a GCS-backed RemoteStore.
type RemoteConfig struct {
	Objects ObjectStore
	Prefix  string
	// SeedFrom optionally seeds a brand-new remote state.json from an existing
	// repository (using ifGenerationMatch=0) when no remote state exists yet.
	SeedFrom store.Repository
}

// RemoteStore implements store.Repository directly on Google Cloud Storage.
// All mutable board state (board metadata, cards, events, workflows, tags, prompts)
// is stored in a single atomic state object updated with GCS ifGenerationMatch
// preconditions so concurrent agents never observe dirty reads or corrupt state.
// Content-addressed blobs and per-card run details are stored as separate objects.
type RemoteStore struct {
	obj    ObjectStore
	prefix string
	mu     sync.Mutex

	statusMu     sync.RWMutex
	lastSyncedAt *time.Time
	lastError    string
}

type boardState struct {
	Board     domain.Board           `json:"board"`
	Cards     map[string]domain.Card `json:"cards"`
	Workflows *[]domain.Workflow     `json:"workflows,omitempty"`
	Tags      *[]domain.TagDef       `json:"tags,omitempty"`
	Prompts   []domain.Prompt        `json:"prompts,omitempty"`
}

// NewRemoteStore opens or initializes a RemoteStore against cfg.Objects.
func NewRemoteStore(ctx context.Context, cfg RemoteConfig) (*RemoteStore, error) {
	if cfg.Objects == nil {
		return nil, fmt.Errorf("%w: gcs ObjectStore is required", store.ErrInvalidInput)
	}
	prefix := normalizePrefix(cfg.Prefix)
	if prefix == "" {
		prefix = defaultPrefix
	}
	s := &RemoteStore{
		obj:    cfg.Objects,
		prefix: prefix,
	}
	if err := s.ensureInitialized(ctx, cfg.SeedFrom); err != nil {
		return nil, err
	}
	s.recordSync(nil)
	return s, nil
}

func (s *RemoteStore) recordSync(err error) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if err != nil {
		s.lastError = err.Error()
		return
	}
	now := time.Now().UTC()
	s.lastSyncedAt = &now
	s.lastError = ""
}

// Status reports the active remote GCS storage configuration and live connection state.
func (s *RemoteStore) Status() domain.StorageStatus {
	s.statusMu.RLock()
	defer s.statusMu.RUnlock()
	state := "connected"
	if s.lastError != "" {
		state = "error"
	}
	var last *time.Time
	if s.lastSyncedAt != nil {
		t := *s.lastSyncedAt
		last = &t
	}
	return domain.StorageStatus{
		Mode:         domain.StorageModeRemote,
		Prefix:       s.prefix,
		SyncState:    state,
		LastSyncedAt: last,
		LastError:    s.lastError,
	}
}

func (s *RemoteStore) stateObject() string {
	return joinObject(s.prefix, "state.json")
}

func (s *RemoteStore) settingsObject() string {
	return joinObject(s.prefix, "settings.json")
}

func (s *RemoteStore) runDetailObject(cardID string) string {
	return joinObject(s.prefix, "runs/"+cardID+".json")
}

func (s *RemoteStore) blobDataObject(blobID string) string {
	return joinObject(s.prefix, "blobs/"+blobID)
}

func (s *RemoteStore) blobMetaObject(blobID string) string {
	return joinObject(s.prefix, "blobs/"+blobID+".json")
}

func newDefaultState(now time.Time) boardState {
	return boardState{
		Board: domain.Board{
			Columns:     domain.DefaultColumns(),
			ColumnOrder: map[string][]string{},
			Revision:    1,
			UpdatedAt:   now,
		},
		Cards: map[string]domain.Card{},
	}
}

func (s *RemoteStore) ensureInitialized(ctx context.Context, seedFrom store.Repository) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if seedFrom != nil {
		if _, _, err := s.obj.Get(ctx, s.stateObject()); err == nil {
			// Remote board already exists; join it without overwriting.
			return nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("check remote state: %w", err)
		}
		return seedRemoteFromRepo(ctx, seedFrom, s)
	}
	raw, err := json.Marshal(newDefaultState(time.Now().UTC()))
	if err != nil {
		return err
	}
	_, err = s.obj.Put(ctx, s.stateObject(), "application/json", raw, int64Ptr(0))
	if err != nil && !errors.Is(err, ErrPreconditionFailed) {
		return fmt.Errorf("initialize remote state: %w", err)
	}
	return nil
}

func (s *RemoteStore) loadState(ctx context.Context) (boardState, int64, error) {
	if err := ctx.Err(); err != nil {
		return boardState{}, 0, err
	}
	raw, gen, err := s.obj.Get(ctx, s.stateObject())
	if err != nil {
		s.recordSync(err)
		return boardState{}, 0, err
	}
	var st boardState
	if err := json.Unmarshal(raw, &st); err != nil {
		s.recordSync(err)
		return boardState{}, 0, fmt.Errorf("parse remote state.json: %w", err)
	}
	if st.Board.ColumnOrder == nil {
		st.Board.ColumnOrder = make(map[string][]string)
	}
	if st.Cards == nil {
		st.Cards = make(map[string]domain.Card)
	}
	s.recordSync(nil)
	return st, gen, nil
}

func (s *RemoteStore) mutate(ctx context.Context, bumpRevision bool, fn func(st *boardState, now time.Time) (bool, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	for attempt := range defaultMaxRetries {
		st, gen, err := s.loadState(ctx)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		if bumpRevision {
			st.Board.Revision++
			st.Board.UpdatedAt = now
		}
		dirty, err := fn(&st, now)
		if err != nil || !dirty {
			return err
		}
		raw, err := json.Marshal(st)
		if err != nil {
			return fmt.Errorf("marshal remote state: %w", err)
		}
		_, err = s.obj.Put(ctx, s.stateObject(), "application/json", raw, int64Ptr(gen))
		if err == nil {
			s.recordSync(nil)
			return nil
		}
		if !errors.Is(err, ErrPreconditionFailed) {
			s.recordSync(err)
			return err
		}
		if attempt+1 >= defaultMaxRetries {
			conflictErr := fmt.Errorf("%w: remote state contention after %d attempts", store.ErrRevisionConflict, defaultMaxRetries)
			s.recordSync(conflictErr)
			return conflictErr
		}
		if err := sleepBackoff(ctx, attempt); err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: remote state contention", store.ErrRevisionConflict)
}

func sleepBackoff(ctx context.Context, attempt int) error {
	shift := min(attempt, 6)
	capDelay := min(baseRetryBackoff<<shift, maxRetryBackoff)
	var b [8]byte
	_, _ = rand.Read(b[:])
	jitter := time.Duration(binary.LittleEndian.Uint64(b[:]) % uint64(capDelay))
	delay := baseRetryBackoff + jitter
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *RemoteStore) Revision(ctx context.Context) (uint64, error) {
	b, err := s.GetBoard(ctx)
	return b.Revision, err
}

func (s *RemoteStore) GetSettings(ctx context.Context) (domain.Settings, error) {
	if err := ctx.Err(); err != nil {
		return domain.Settings{}, err
	}
	raw, _, err := s.obj.Get(ctx, s.settingsObject())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.Settings{Theme: "system"}, nil
		}
		return domain.Settings{}, err
	}
	var out domain.Settings
	if err := json.Unmarshal(raw, &out); err != nil {
		return domain.Settings{}, fmt.Errorf("parse remote settings: %w", err)
	}
	if out.Theme == "" {
		out.Theme = "system"
	}
	return out, nil
}

func (s *RemoteStore) SaveSettings(ctx context.Context, in domain.Settings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := domain.ValidateSettings(in); err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	if strings.TrimSpace(in.Theme) == "" {
		in.Theme = "system"
	}
	in.Storage = nil
	raw, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return err
	}
	_, err = s.obj.Put(ctx, s.settingsObject(), "application/json", append(raw, '\n'), nil)
	return err
}

func (s *RemoteStore) GetBoard(ctx context.Context) (domain.Board, error) {
	st, _, err := s.loadState(ctx)
	if err != nil {
		return domain.Board{}, err
	}
	return st.Board, nil
}

func (s *RemoteStore) SaveBoard(ctx context.Context, in domain.Board) (domain.Board, error) {
	in, err := store.NormalizeAndValidateBoard(in)
	if err != nil {
		return domain.Board{}, err
	}
	var saved domain.Board
	err = s.mutate(ctx, false, func(st *boardState, now time.Time) (bool, error) {
		cards := make([]domain.Card, 0, len(st.Cards))
		for _, c := range st.Cards {
			cards = append(cards, c)
		}
		next, err := store.ApplySaveBoard(st.Board, in, cards, now)
		if err != nil {
			return false, err
		}
		st.Board = next
		saved = next
		return true, nil
	})
	return saved, err
}

func (s *RemoteStore) DiscoverWorkspaces(ctx context.Context) ([]domain.DiscoveredWorkspace, error) {
	b, err := s.GetBoard(ctx)
	if err != nil {
		return nil, err
	}
	return localstore.DiscoverWorkspaces(b.WorkspaceRoots)
}

// --- Workflows ---

func effectiveWorkflows(st boardState) []domain.Workflow {
	if st.Workflows == nil {
		defs := domain.DefaultWorkflows()
		store.SortWorkflows(defs)
		return defs
	}
	out := make([]domain.Workflow, len(*st.Workflows))
	copy(out, *st.Workflows)
	store.SortWorkflows(out)
	return out
}

func (s *RemoteStore) ListWorkflows(ctx context.Context) ([]domain.Workflow, error) {
	st, _, err := s.loadState(ctx)
	if err != nil {
		return nil, err
	}
	return effectiveWorkflows(st), nil
}

func (s *RemoteStore) SaveWorkflow(ctx context.Context, w domain.Workflow) (domain.Workflow, error) {
	w, err := store.NormalizeWorkflow(w)
	if err != nil {
		return domain.Workflow{}, err
	}
	var saved domain.Workflow
	err = s.mutate(ctx, true, func(st *boardState, now time.Time) (bool, error) {
		next, entry := store.UpsertWorkflow(effectiveWorkflows(*st), w, now)
		st.Workflows = &next
		saved = entry
		return true, nil
	})
	return saved, err
}

func (s *RemoteStore) DeleteWorkflow(ctx context.Context, name string) error {
	clean, err := domain.NormalizeWorkflowName(name)
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	return s.mutate(ctx, true, func(st *boardState, _ time.Time) (bool, error) {
		next, err := store.RemoveWorkflow(effectiveWorkflows(*st), &st.Board, clean)
		if err != nil {
			return false, err
		}
		st.Workflows = &next
		return true, nil
	})
}

// --- Tags ---

func effectiveTags(st boardState) []domain.TagDef {
	if st.Tags == nil {
		defs := domain.DefaultTags()
		store.SortTags(defs)
		return defs
	}
	out := make([]domain.TagDef, len(*st.Tags))
	copy(out, *st.Tags)
	store.SortTags(out)
	return out
}

func (s *RemoteStore) ListTags(ctx context.Context) ([]domain.TagDef, error) {
	st, _, err := s.loadState(ctx)
	if err != nil {
		return nil, err
	}
	return effectiveTags(st), nil
}

func (s *RemoteStore) SaveTag(ctx context.Context, t domain.TagDef) (domain.TagDef, error) {
	t, err := store.NormalizeTag(t)
	if err != nil {
		return domain.TagDef{}, err
	}
	var saved domain.TagDef
	err = s.mutate(ctx, true, func(st *boardState, now time.Time) (bool, error) {
		next, entry := store.UpsertTag(effectiveTags(*st), t, now)
		st.Tags = &next
		saved = entry
		return true, nil
	})
	return saved, err
}

func (s *RemoteStore) DeleteTag(ctx context.Context, name string) error {
	clean, err := domain.NormalizeTagName(name)
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	return s.mutate(ctx, true, func(st *boardState, _ time.Time) (bool, error) {
		next, err := store.RemoveTag(effectiveTags(*st), clean)
		if err != nil {
			return false, err
		}
		st.Tags = &next
		return true, nil
	})
}

// --- Prompts ---

func (s *RemoteStore) ListPrompts(ctx context.Context) ([]domain.Prompt, error) {
	st, _, err := s.loadState(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Prompt, len(st.Prompts))
	copy(out, st.Prompts)
	store.SortPrompts(out)
	return out, nil
}

func (s *RemoteStore) SavePrompt(ctx context.Context, p domain.Prompt, previousName string) (domain.Prompt, error) {
	p, prev, err := store.NormalizePrompt(p, previousName)
	if err != nil {
		return domain.Prompt{}, err
	}
	var saved domain.Prompt
	err = s.mutate(ctx, true, func(st *boardState, now time.Time) (bool, error) {
		list := make([]domain.Prompt, len(st.Prompts))
		copy(list, st.Prompts)
		next, entry, err := store.UpsertPrompt(list, p, prev, now)
		if err != nil {
			return false, err
		}
		st.Prompts = next
		saved = entry
		return true, nil
	})
	return saved, err
}

func (s *RemoteStore) DeletePrompt(ctx context.Context, name string) error {
	clean, err := domain.NormalizePromptName(name)
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	return s.mutate(ctx, true, func(st *boardState, _ time.Time) (bool, error) {
		next, err := store.RemovePrompt(st.Prompts, clean)
		if err != nil {
			return false, err
		}
		st.Prompts = next
		return true, nil
	})
}

// --- Run Details ---

func (s *RemoteStore) SaveRunDetail(ctx context.Context, detail domain.RunDetail) error {
	cardID := strings.TrimSpace(detail.CardID)
	if !domain.IsSafePathSegment(cardID) {
		return fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, detail.CardID)
	}
	detail.CardID = cardID
	raw, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("marshal run detail: %w", err)
	}
	_, err = s.obj.Put(ctx, s.runDetailObject(cardID), "application/json", raw, nil)
	return err
}

func (s *RemoteStore) GetRunDetail(ctx context.Context, cardID string) (domain.RunDetail, error) {
	id := strings.TrimSpace(cardID)
	if !domain.IsSafePathSegment(id) {
		return domain.RunDetail{}, fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, cardID)
	}
	raw, _, err := s.obj.Get(ctx, s.runDetailObject(id))
	if err != nil {
		return domain.RunDetail{}, err
	}
	var out domain.RunDetail
	if err := json.Unmarshal(raw, &out); err != nil {
		return domain.RunDetail{}, fmt.Errorf("parse run detail for %s: %w", id, err)
	}
	return out, nil
}

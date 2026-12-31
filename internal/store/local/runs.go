// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
)

func (s *Store) runDetailPath(cardID string) string {
	return filepath.Join(s.dataDir, "runs", cardID+".json")
}

// SaveRunDetail persists the latest automated run's prompt, log, and conversation
// transcript for detail.CardID so diagnostics survive Tabby restarts.
func (s *Store) SaveRunDetail(ctx context.Context, detail domain.RunDetail) error {
	cardID := strings.TrimSpace(detail.CardID)
	if !domain.IsSafePathSegment(cardID) {
		return fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, detail.CardID)
	}
	detail.CardID = cardID
	raw, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("marshal run detail: %w", err)
	}
	err = s.withLock(ctx, true, func() error {
		if err := os.MkdirAll(filepath.Join(s.dataDir, "runs"), 0o755); err != nil {
			return fmt.Errorf("create runs directory: %w", err)
		}
		return pathguard.WriteFileAtomic(s.runDetailPath(cardID), raw, 0o644)
	})
	if err != nil {
		return err
	}
	return s.notifyMutated(ctx)
}

// GetRunDetail loads the persisted latest run detail for cardID.
func (s *Store) GetRunDetail(ctx context.Context, cardID string) (domain.RunDetail, error) {
	id := strings.TrimSpace(cardID)
	if !domain.IsSafePathSegment(id) {
		return domain.RunDetail{}, fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, cardID)
	}
	var out domain.RunDetail
	err := s.withLock(ctx, false, func() error {
		raw, err := os.ReadFile(s.runDetailPath(id))
		if err != nil {
			if os.IsNotExist(err) {
				return store.ErrNotFound
			}
			return err
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return fmt.Errorf("parse run detail for %s: %w", id, err)
		}
		return nil
	})
	return out, err
}

// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	"gopkg.in/yaml.v3"
)

func (s *Store) promptsPath() string {
	return filepath.Join(s.dataDir, "prompts.yaml")
}

func (s *Store) readPromptsLocked() ([]domain.Prompt, error) {
	raw, err := os.ReadFile(s.promptsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return []domain.Prompt{}, nil
		}
		return nil, err
	}
	var list []domain.Prompt
	if err := yaml.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("parse prompts.yaml: %w", err)
	}
	out := make([]domain.Prompt, 0, len(list))
	for _, p := range list {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		p.Name = name
		p.Body = strings.TrimSpace(p.Body)
		out = append(out, p)
	}
	store.SortPrompts(out)
	return out, nil
}

func (s *Store) writePromptsLocked(list []domain.Prompt) error {
	store.SortPrompts(list)
	raw, err := yaml.Marshal(list)
	if err != nil {
		return err
	}
	return pathguard.WriteFileAtomic(s.promptsPath(), raw, 0o644)
}

func (s *Store) ListPrompts(ctx context.Context) ([]domain.Prompt, error) {
	var out []domain.Prompt
	err := s.withLock(ctx, false, func() error {
		var err error
		out, err = s.readPromptsLocked()
		return err
	})
	return out, err
}

func (s *Store) SavePrompt(ctx context.Context, p domain.Prompt, previousName string) (domain.Prompt, error) {
	p, prev, err := store.NormalizePrompt(p, previousName)
	if err != nil {
		return domain.Prompt{}, err
	}
	var saved domain.Prompt
	err = s.withMutate(ctx, func(_ *domain.Board, now time.Time) (bool, error) {
		list, err := s.readPromptsLocked()
		if err != nil {
			return false, err
		}
		next, entry, err := store.UpsertPrompt(list, p, prev, now)
		if err != nil {
			return false, err
		}
		if err := s.writePromptsLocked(next); err != nil {
			return false, err
		}
		saved = entry
		return true, nil
	})
	return saved, err
}

func (s *Store) DeletePrompt(ctx context.Context, name string) error {
	clean, err := domain.NormalizePromptName(name)
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	return s.withMutate(ctx, func(_ *domain.Board, _ time.Time) (bool, error) {
		list, err := s.readPromptsLocked()
		if err != nil {
			return false, err
		}
		next, err := store.RemovePrompt(list, clean)
		if err != nil {
			return false, err
		}
		return true, s.writePromptsLocked(next)
	})
}

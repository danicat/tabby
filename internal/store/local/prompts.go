// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	"gopkg.in/yaml.v3"
)

func sortPrompts(list []domain.Prompt) {
	sort.Slice(list, func(i, j int) bool {
		li, lj := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		if li != lj {
			return li < lj
		}
		return list[i].Name < list[j].Name
	})
}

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
	sortPrompts(out)
	return out, nil
}

func (s *Store) writePromptsLocked(list []domain.Prompt) error {
	sortPrompts(list)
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
	name, err := domain.NormalizePromptName(p.Name)
	if err != nil {
		return domain.Prompt{}, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	p.Name = name
	p.Body = strings.TrimSpace(p.Body)
	if err := domain.ValidatePrompt(p); err != nil {
		return domain.Prompt{}, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	prev := strings.TrimSpace(previousName)
	if prev != "" {
		normPrev, err := domain.NormalizePromptName(prev)
		if err != nil {
			return domain.Prompt{}, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
		}
		prev = normPrev
	}
	isRename := prev != "" && !strings.EqualFold(prev, p.Name)

	var saved domain.Prompt
	err = s.withMutate(ctx, func(_ *domain.Board, now time.Time) (bool, error) {
		list, err := s.readPromptsLocked()
		if err != nil {
			return false, err
		}
		if isRename {
			for _, existing := range list {
				if strings.EqualFold(existing.Name, p.Name) {
					return false, fmt.Errorf("%w: prompt %q already exists", store.ErrAlreadyExists, p.Name)
				}
			}
		}

		entry := p
		entry.UpdatedAt = now
		replaced := false
		matchName := entry.Name
		if prev != "" {
			matchName = prev
		}
		for i := range list {
			if strings.EqualFold(list[i].Name, matchName) {
				list[i] = entry
				replaced = true
				break
			}
		}
		if !replaced {
			if prev != "" {
				return false, fmt.Errorf("%w: prompt %q", store.ErrNotFound, prev)
			}
			list = append(list, entry)
		}
		if err := s.writePromptsLocked(list); err != nil {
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
		next := make([]domain.Prompt, 0, len(list))
		found := false
		for _, p := range list {
			if strings.EqualFold(p.Name, clean) {
				found = true
				continue
			}
			next = append(next, p)
		}
		if !found {
			return false, fmt.Errorf("%w: prompt %q", store.ErrNotFound, clean)
		}
		if err := s.writePromptsLocked(next); err != nil {
			return false, err
		}
		return true, nil
	})
}

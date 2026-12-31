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

func sortTags(list []domain.TagDef) {
	sort.Slice(list, func(i, j int) bool {
		li, lj := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		if li != lj {
			return li < lj
		}
		return list[i].Name < list[j].Name
	})
}

func (s *Store) tagsPath() string {
	return filepath.Join(s.dataDir, "tags.yaml")
}

type storedTagDef struct {
	Name         string    `yaml:"name"`
	Color        string    `yaml:"color,omitempty"`
	Background   string    `yaml:"background,omitempty"`
	Description  string    `yaml:"description,omitempty"`
	SkipGitGates *bool     `yaml:"skip_git_gates,omitempty"`
	UpdatedAt    time.Time `yaml:"updated_at,omitempty"`
}

func (s *Store) readTagsLocked() ([]domain.TagDef, error) {
	raw, err := os.ReadFile(s.tagsPath())
	if err != nil {
		if os.IsNotExist(err) {
			defs := domain.DefaultTags()
			sortTags(defs)
			return defs, nil
		}
		return nil, err
	}
	var list []storedTagDef
	if err := yaml.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("parse tags.yaml: %w", err)
	}
	out := make([]domain.TagDef, 0, len(list))
	for _, st := range list {
		name := strings.TrimSpace(st.Name)
		if name == "" {
			continue
		}
		skipGitGates := false
		if st.SkipGitGates != nil {
			skipGitGates = *st.SkipGitGates
		} else if strings.EqualFold(name, "no-code") {
			skipGitGates = true
		}
		out = append(out, domain.TagDef{
			Name:         name,
			Color:        strings.ToLower(strings.TrimSpace(st.Color)),
			Background:   strings.ToLower(strings.TrimSpace(st.Background)),
			Description:  strings.TrimSpace(st.Description),
			SkipGitGates: skipGitGates,
			UpdatedAt:    st.UpdatedAt,
		})
	}
	sortTags(out)
	return out, nil
}

func (s *Store) writeTagsLocked(list []domain.TagDef) error {
	sortTags(list)
	stored := make([]storedTagDef, 0, len(list))
	for _, t := range list {
		var skip *bool
		if t.SkipGitGates || strings.EqualFold(t.Name, "no-code") {
			v := t.SkipGitGates
			skip = &v
		}
		stored = append(stored, storedTagDef{
			Name:         t.Name,
			Color:        t.Color,
			Background:   t.Background,
			Description:  t.Description,
			SkipGitGates: skip,
			UpdatedAt:    t.UpdatedAt,
		})
	}
	raw, err := yaml.Marshal(stored)
	if err != nil {
		return err
	}
	return pathguard.WriteFileAtomic(s.tagsPath(), raw, 0o644)
}

func (s *Store) ListTags(ctx context.Context) ([]domain.TagDef, error) {
	var out []domain.TagDef
	err := s.withLock(ctx, false, func() error {
		var err error
		out, err = s.readTagsLocked()
		return err
	})
	return out, err
}

func (s *Store) SaveTag(ctx context.Context, t domain.TagDef) (domain.TagDef, error) {
	name, err := domain.NormalizeTagName(t.Name)
	if err != nil {
		return domain.TagDef{}, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	color, err := domain.NormalizeHexColor(t.Color)
	if err != nil {
		return domain.TagDef{}, fmt.Errorf("%w: tag color: %v", store.ErrInvalidInput, err)
	}
	bg, err := domain.NormalizeHexColor(t.Background)
	if err != nil {
		return domain.TagDef{}, fmt.Errorf("%w: tag background: %v", store.ErrInvalidInput, err)
	}
	t.Name = name
	t.Color = color
	t.Background = bg
	t.Description = strings.TrimSpace(t.Description)
	if err := domain.ValidateTagDef(t); err != nil {
		return domain.TagDef{}, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	var saved domain.TagDef
	err = s.withMutate(ctx, func(_ *domain.Board, now time.Time) (bool, error) {
		list, err := s.readTagsLocked()
		if err != nil {
			return false, err
		}
		entry := t
		entry.UpdatedAt = now
		replaced := false
		for i := range list {
			if strings.EqualFold(list[i].Name, entry.Name) {
				list[i] = entry
				replaced = true
				break
			}
		}
		if !replaced {
			list = append(list, entry)
		}
		if err := s.writeTagsLocked(list); err != nil {
			return false, err
		}
		saved = entry
		return true, nil
	})
	return saved, err
}

func (s *Store) DeleteTag(ctx context.Context, name string) error {
	clean, err := domain.NormalizeTagName(name)
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	return s.withMutate(ctx, func(_ *domain.Board, _ time.Time) (bool, error) {
		list, err := s.readTagsLocked()
		if err != nil {
			return false, err
		}
		next := make([]domain.TagDef, 0, len(list))
		found := false
		for _, t := range list {
			if strings.EqualFold(t.Name, clean) {
				found = true
				continue
			}
			next = append(next, t)
		}
		if !found {
			return false, fmt.Errorf("%w: tag %q", store.ErrNotFound, clean)
		}
		if err := s.writeTagsLocked(next); err != nil {
			return false, err
		}
		return true, nil
	})
}

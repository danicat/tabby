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

var defaultWorkflowOrder = map[string]int{
	"backlog":     0,
	"in_progress": 1,
	"qa":          2,
	"approval":    3,
	"deploy":      4,
	"done":        5,
}

func sortWorkflows(list []domain.Workflow) {
	sort.Slice(list, func(i, j int) bool {
		oi, hasI := defaultWorkflowOrder[list[i].Name]
		oj, hasJ := defaultWorkflowOrder[list[j].Name]
		switch {
		case hasI && hasJ:
			return oi < oj
		case hasI:
			return true
		case hasJ:
			return false
		default:
			return list[i].Name < list[j].Name
		}
	})
}

func (s *Store) workflowsPath() string {
	return filepath.Join(s.dataDir, "workflows.yaml")
}

func (s *Store) readWorkflowsLocked() ([]domain.Workflow, error) {
	raw, err := os.ReadFile(s.workflowsPath())
	if err != nil {
		if os.IsNotExist(err) {
			defs := domain.DefaultWorkflows()
			sortWorkflows(defs)
			return defs, nil
		}
		return nil, err
	}
	var list []domain.Workflow
	if err := yaml.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("parse workflows.yaml: %w", err)
	}
	out := make([]domain.Workflow, 0, len(list))
	for _, w := range list {
		name := strings.ToLower(strings.TrimSpace(w.Name))
		if name == "" {
			continue
		}
		w.Name = name
		w.Title = strings.TrimSpace(w.Title)
		out = append(out, w)
	}
	sortWorkflows(out)
	return out, nil
}

func (s *Store) writeWorkflowsLocked(list []domain.Workflow) error {
	sortWorkflows(list)
	raw, err := yaml.Marshal(list)
	if err != nil {
		return err
	}
	return pathguard.WriteFileAtomic(s.workflowsPath(), raw, 0o644)
}

func (s *Store) ListWorkflows(ctx context.Context) ([]domain.Workflow, error) {
	var out []domain.Workflow
	err := s.withLock(ctx, false, func() error {
		var err error
		out, err = s.readWorkflowsLocked()
		return err
	})
	return out, err
}

func (s *Store) SaveWorkflow(ctx context.Context, w domain.Workflow) (domain.Workflow, error) {
	name, err := domain.NormalizeWorkflowName(w.Name)
	if err != nil {
		return domain.Workflow{}, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	w.Name = name
	w.Title = strings.TrimSpace(w.Title)
	w.Body = strings.TrimSpace(w.Body)
	if err := domain.ValidateWorkflow(w); err != nil {
		return domain.Workflow{}, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	var saved domain.Workflow
	err = s.withMutate(ctx, func(_ *domain.Board, now time.Time) (bool, error) {
		list, err := s.readWorkflowsLocked()
		if err != nil {
			return false, err
		}
		entry := w
		entry.UpdatedAt = now
		replaced := false
		for i := range list {
			if list[i].Name == entry.Name {
				if entry.Title == "" {
					entry.Title = list[i].Title
				}
				list[i] = entry
				replaced = true
				break
			}
		}
		if !replaced {
			list = append(list, entry)
		}
		if err := s.writeWorkflowsLocked(list); err != nil {
			return false, err
		}
		saved = entry
		return true, nil
	})
	return saved, err
}

func (s *Store) DeleteWorkflow(ctx context.Context, name string) error {
	clean, err := domain.NormalizeWorkflowName(name)
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}
	return s.withMutate(ctx, func(b *domain.Board, _ time.Time) (bool, error) {
		list, err := s.readWorkflowsLocked()
		if err != nil {
			return false, err
		}
		next := make([]domain.Workflow, 0, len(list))
		found := false
		for _, w := range list {
			if w.Name == clean {
				found = true
				continue
			}
			next = append(next, w)
		}
		if !found {
			return false, fmt.Errorf("%w: workflow %q", store.ErrNotFound, clean)
		}
		if err := s.writeWorkflowsLocked(next); err != nil {
			return false, err
		}
		for i := range b.Columns {
			if strings.EqualFold(strings.TrimSpace(b.Columns[i].Workflow), clean) {
				b.Columns[i].Workflow = ""
			}
		}
		return true, nil
	})
}

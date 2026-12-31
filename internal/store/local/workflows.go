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

func (s *Store) workflowsPath() string {
	return filepath.Join(s.dataDir, "workflows.yaml")
}

func (s *Store) readWorkflowsLocked() ([]domain.Workflow, error) {
	raw, err := os.ReadFile(s.workflowsPath())
	if err != nil {
		if os.IsNotExist(err) {
			defs := domain.DefaultWorkflows()
			store.SortWorkflows(defs)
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
	store.SortWorkflows(out)
	return out, nil
}

func (s *Store) writeWorkflowsLocked(list []domain.Workflow) error {
	store.SortWorkflows(list)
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
	w, err := store.NormalizeWorkflow(w)
	if err != nil {
		return domain.Workflow{}, err
	}
	var saved domain.Workflow
	err = s.withMutate(ctx, func(_ *domain.Board, now time.Time) (bool, error) {
		list, err := s.readWorkflowsLocked()
		if err != nil {
			return false, err
		}
		next, entry := store.UpsertWorkflow(list, w, now)
		if err := s.writeWorkflowsLocked(next); err != nil {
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
		next, err := store.RemoveWorkflow(list, b, clean)
		if err != nil {
			return false, err
		}
		return true, s.writeWorkflowsLocked(next)
	})
}

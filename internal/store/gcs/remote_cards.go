// SPDX-License-Identifier: Apache-2.0

package gcs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
)

func prepareEvent(ev domain.Event) (domain.Event, error) {
	out, _, err := store.PrepareEventLine(ev)
	return out, err
}

func hydrateBlockedBy(b domain.Board, byID map[string]domain.Card, c *domain.Card) {
	if len(c.DependsOn) == 0 {
		c.BlockedBy = nil
		return
	}
	c.BlockedBy = domain.ComputeBlockedBy(*c, b.MarksDoneSet(), byID)
}

func commitCard(st *boardState, c *domain.Card, events ...domain.Event) error {
	for _, ev := range events {
		ev.CardID = c.ID
		prepared, err := prepareEvent(ev)
		if err != nil {
			return err
		}
		c.Events = append(c.Events, prepared)
	}
	domain.HydrateCard(c)
	st.Cards[c.ID] = *c
	c.Position = store.CardPosition(st.Board, c.Column, c.ID)
	hydrateBlockedBy(st.Board, st.Cards, c)
	return nil
}

func (s *RemoteStore) mutateCard(
	ctx context.Context,
	cardID string,
	bumpRevision bool,
	fn func(st *boardState, c *domain.Card, now time.Time) (bool, []domain.Event, error),
) (domain.Card, error) {
	if !domain.IsSafePathSegment(cardID) {
		return domain.Card{}, fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, cardID)
	}
	var out domain.Card
	err := s.mutate(ctx, bumpRevision, func(st *boardState, now time.Time) (bool, error) {
		c, ok := st.Cards[cardID]
		if !ok {
			return false, fmt.Errorf("%w: card %s", store.ErrNotFound, cardID)
		}
		dirty, events, err := fn(st, &c, now)
		if err != nil {
			return false, err
		}
		if !dirty {
			domain.HydrateCard(&c)
			c.Position = store.CardPosition(st.Board, c.Column, c.ID)
			hydrateBlockedBy(st.Board, st.Cards, &c)
			out = c
			return false, nil
		}
		if err := commitCard(st, &c, events...); err != nil {
			return false, err
		}
		out = c
		return true, nil
	})
	return out, err
}

func allCardsSlice(st boardState) []domain.Card {
	out := make([]domain.Card, 0, len(st.Cards))
	for _, c := range st.Cards {
		domain.HydrateCard(&c)
		out = append(out, c)
	}
	return out
}

func (s *RemoteStore) ListCards(ctx context.Context, f domain.CardFilter) ([]domain.CardSummary, error) {
	if f.Limit < 0 || f.Offset < 0 {
		return nil, fmt.Errorf("%w: limit and offset must be non-negative", store.ErrInvalidInput)
	}
	st, _, err := s.loadState(ctx)
	if err != nil {
		return nil, err
	}
	cards := allCardsSlice(st)
	store.OrderBoardCards(st.Board, cards)
	marksDone := st.Board.MarksDoneSet()
	for i := range cards {
		if len(cards[i].DependsOn) > 0 {
			cards[i].BlockedBy = domain.ComputeBlockedBy(cards[i], marksDone, st.Cards)
		}
	}
	return store.FilterCardSummaries(cards, f), nil
}

func (s *RemoteStore) ListFullCards(ctx context.Context) ([]domain.Card, error) {
	st, _, err := s.loadState(ctx)
	if err != nil {
		return nil, err
	}
	active := make([]domain.Card, 0, len(st.Cards))
	for _, c := range st.Cards {
		if !c.Archived {
			domain.HydrateCard(&c)
			active = append(active, c)
		}
	}
	store.OrderBoardCards(st.Board, active)
	marksDone := st.Board.MarksDoneSet()
	for i := range active {
		if len(active[i].DependsOn) > 0 {
			active[i].BlockedBy = domain.ComputeBlockedBy(active[i], marksDone, st.Cards)
		}
	}
	return active, nil
}

func (s *RemoteStore) ListArchivedFullCards(ctx context.Context) ([]domain.Card, error) {
	st, _, err := s.loadState(ctx)
	if err != nil {
		return nil, err
	}
	archived := make([]domain.Card, 0)
	for _, c := range st.Cards {
		if c.Archived {
			domain.HydrateCard(&c)
			archived = append(archived, c)
		}
	}
	store.SortArchivedCards(archived)
	return archived, nil
}

func (s *RemoteStore) GetCard(ctx context.Context, cardID string) (domain.Card, error) {
	if !domain.IsSafePathSegment(cardID) {
		return domain.Card{}, fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, cardID)
	}
	st, _, err := s.loadState(ctx)
	if err != nil {
		return domain.Card{}, err
	}
	c, ok := st.Cards[cardID]
	if !ok {
		return domain.Card{}, fmt.Errorf("%w: card %s", store.ErrNotFound, cardID)
	}
	domain.HydrateCard(&c)
	c.Position = store.CardPosition(st.Board, c.Column, c.ID)
	hydrateBlockedBy(st.Board, st.Cards, &c)
	return c, nil
}

func (s *RemoteStore) CreateCard(ctx context.Context, in domain.CreateCard) (domain.Card, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return domain.Card{}, fmt.Errorf("%w: title is required", store.ErrInvalidInput)
	}
	author, err := store.NormalizeAuthor(in.Author)
	if err != nil {
		return domain.Card{}, err
	}

	var created domain.Card
	err = s.mutate(ctx, true, func(st *boardState, now time.Time) (bool, error) {
		b := &st.Board
		colID := strings.TrimSpace(in.Column)
		if colID == "" {
			colID = b.Columns[0].ID
		}
		col := b.FindColumn(colID)
		if col == nil {
			return false, fmt.Errorf("%w: column %q not found", store.ErrInvalidInput, colID)
		}
		if col.RequiresApproval && author == domain.AuthorAgent && !in.Approved {
			return false, fmt.Errorf("%w: column %q requires approved=true for agent moves", store.ErrApprovalRequired, col.ID)
		}
		env, err := store.ValidateCardEnvironment(in.Environment, b.WorkspaceRoots)
		if err != nil {
			return false, err
		}
		deps := domain.NormalizeCardIDs(in.DependsOn)
		nextID := fmt.Sprintf("T-%04d", b.NextCardNum+1)
		if len(deps) > 0 {
			if err := domain.ValidateDependencies(nextID, deps, st.Cards); err != nil {
				return false, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
			}
		}
		b.NextCardNum++
		c := domain.Card{
			ID: nextID, Title: title, Description: strings.TrimSpace(in.Description),
			Column: col.ID, Environment: env, Tags: domain.DedupeStrings(in.Tags), DependsOn: deps,
			Paired: in.Paired, Media: in.Media,
			Revision: b.Revision, CreatedAt: now, UpdatedAt: now,
		}
		store.InsertIntoOrder(b.ColumnOrder, c.Column, c.ID, in.Position)
		if err := commitCard(st, &c, domain.Event{Author: author, Kind: "created", Timestamp: now, ToCol: c.Column}); err != nil {
			return false, err
		}
		created = c
		return true, nil
	})
	return created, err
}

func (s *RemoteStore) UpdateCard(ctx context.Context, in domain.UpdateCard) (domain.Card, error) {
	author, err := store.NormalizeAuthor(in.Author)
	if err != nil {
		return domain.Card{}, err
	}
	return s.mutateCard(ctx, in.ID, true, func(st *boardState, c *domain.Card, now time.Time) (bool, []domain.Event, error) {
		if err := store.CheckLeaseGuard(*c, in.OverrideLease, now); err != nil {
			return false, nil, err
		}
		if in.BaseRevision != nil && *in.BaseRevision != c.Revision {
			return false, nil, fmt.Errorf("%w: card %s is at revision %d, want %d", store.ErrRevisionConflict, c.ID, c.Revision, *in.BaseRevision)
		}
		if in.Title != nil {
			if c.Title = strings.TrimSpace(*in.Title); c.Title == "" {
				return false, nil, fmt.Errorf("%w: title cannot be empty", store.ErrInvalidInput)
			}
		}
		if in.Description != nil {
			c.Description = strings.TrimSpace(*in.Description)
		}
		if in.Environment != nil {
			env, err := store.ValidateCardEnvironment(in.Environment, st.Board.WorkspaceRoots)
			if err != nil {
				return false, nil, err
			}
			c.Environment = env
		}
		if in.Tags != nil {
			c.Tags = domain.DedupeStrings(*in.Tags)
		}
		if in.DependsOn != nil {
			deps := domain.NormalizeCardIDs(*in.DependsOn)
			if len(deps) > 0 {
				if err := domain.ValidateDependencies(c.ID, deps, st.Cards); err != nil {
					return false, nil, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
				}
			}
			c.DependsOn = deps
		}
		if in.Paired != nil {
			c.Paired = *in.Paired
		}
		if in.Media != nil {
			c.Media = *in.Media
		}
		if in.FactStrip != nil {
			c.FactStrip = in.FactStrip
		}
		c.Revision, c.UpdatedAt = st.Board.Revision, now
		return true, []domain.Event{{Author: author, Kind: "updated", Timestamp: now, FactStrip: in.FactStrip}}, nil
	})
}

func (s *RemoteStore) MoveCards(ctx context.Context, in domain.MoveCards) ([]domain.Card, error) {
	ids := domain.DedupeStrings(in.CardIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: card_ids is required", store.ErrInvalidInput)
	}
	for _, id := range ids {
		if !domain.IsSafePathSegment(id) {
			return nil, fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, id)
		}
	}
	author, err := store.NormalizeAuthor(in.Author)
	if err != nil {
		return nil, err
	}

	var moved []domain.Card
	err = s.mutate(ctx, true, func(st *boardState, now time.Time) (bool, error) {
		b := &st.Board
		target := b.FindColumn(in.ToColumn)
		if target == nil {
			return false, fmt.Errorf("%w: column %q not found", store.ErrInvalidInput, in.ToColumn)
		}
		if target.RequiresApproval && author == domain.AuthorAgent && !in.Approved {
			return false, fmt.Errorf("%w: column %q requires approved=true for agent moves", store.ErrApprovalRequired, target.ID)
		}
		toIdx := b.ColumnIndex(target.ID)
		loaded := make([]domain.Card, 0, len(ids))
		for _, id := range ids {
			c, ok := st.Cards[id]
			if !ok {
				return false, fmt.Errorf("%w: card %s", store.ErrNotFound, id)
			}
			if err := store.CheckLeaseGuard(c, in.OverrideLease, now); err != nil {
				return false, err
			}
			loaded = append(loaded, c)
		}
		reason := strings.TrimSpace(in.Reason)
		for i := range loaded {
			c := &loaded[i]
			fromCol, fromIdx, fromDef := c.Column, b.ColumnIndex(c.Column), b.FindColumn(c.Column)
			if in.OverrideLease {
				c.ActiveRun = nil
			}
			c.Column, c.Revision, c.UpdatedAt = target.ID, b.Revision, now
			if c.Archived {
				c.Archived = false
				c.ArchivedAt = nil
			}
			if in.FactStrip != nil {
				c.FactStrip = in.FactStrip
			}
			var evs []domain.Event
			if in.ResetBounces {
				evs = append(evs, domain.Event{Author: author, Kind: "bounces_reset", Timestamp: now})
			}
			kind := "moved"
			if fromCol != target.ID && author == domain.AuthorAgent && (fromIdx > toIdx || (fromDef != nil && fromDef.RejectTo == target.ID)) {
				kind = "bounced"
			}
			evs = append(evs, domain.Event{
				Author: author, Kind: kind, Timestamp: now, FromCol: fromCol, ToCol: target.ID,
				Body: reason, Media: in.Media, RunURI: strings.TrimSpace(in.RunURI), FactStrip: in.FactStrip,
			})
			pos := in.Position
			if pos > 0 {
				pos += i
			}
			store.InsertIntoOrder(b.ColumnOrder, target.ID, c.ID, pos)
			if err := commitCard(st, c, evs...); err != nil {
				return false, err
			}
		}
		for i := range loaded {
			loaded[i].Position = store.CardPosition(*b, loaded[i].Column, loaded[i].ID)
			hydrateBlockedBy(*b, st.Cards, &loaded[i])
		}
		moved = loaded
		return true, nil
	})
	return moved, err
}

func (s *RemoteStore) ReorderColumn(ctx context.Context, colID string, cardIDs []string) error {
	return s.mutate(ctx, true, func(st *boardState, _ time.Time) (bool, error) {
		inCol := make(map[string]bool)
		for _, c := range st.Cards {
			if !c.Archived && c.Column == colID {
				inCol[c.ID] = true
			}
		}
		return true, store.ReorderColumnOrder(&st.Board, colID, inCol, cardIDs)
	})
}

func (s *RemoteStore) ArchiveCard(ctx context.Context, cardID string, outcome domain.ArchiveOutcome, reason string, author domain.Author) (domain.Card, error) {
	normAuthor, err := store.NormalizeAuthor(author)
	if err != nil {
		return domain.Card{}, err
	}
	return s.mutateCard(ctx, cardID, true, func(st *boardState, c *domain.Card, now time.Time) (bool, []domain.Event, error) {
		if err := store.CheckLeaseGuard(*c, false, now); err != nil {
			return false, nil, err
		}
		col := st.Board.FindColumn(c.Column)
		normOutcome, err := domain.NormalizeArchiveOutcome(outcome, col != nil && col.MarksDone)
		if err != nil {
			return false, nil, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
		}
		if c.Archived && c.ArchiveOutcome == normOutcome {
			return false, nil, nil
		}
		ts := now
		c.Archived = true
		c.ArchivedAt = &ts
		c.ArchiveOutcome = normOutcome
		c.Revision = st.Board.Revision
		c.UpdatedAt = now
		store.RemoveFromOrder(st.Board.ColumnOrder, c.ID)
		body := fmt.Sprintf("Archived as %s.", normOutcome)
		if trimmed := strings.TrimSpace(reason); trimmed != "" {
			body = fmt.Sprintf("Archived as %s: %s", normOutcome, trimmed)
		}
		return true, []domain.Event{{Author: normAuthor, Kind: "archived", FromCol: c.Column, Body: body, Timestamp: now}}, nil
	})
}

func (s *RemoteStore) UnarchiveCard(ctx context.Context, cardID, toColumn string, author domain.Author) (domain.Card, error) {
	normAuthor, err := store.NormalizeAuthor(author)
	if err != nil {
		return domain.Card{}, err
	}
	return s.mutateCard(ctx, cardID, true, func(st *boardState, c *domain.Card, now time.Time) (bool, []domain.Event, error) {
		b := &st.Board
		targetID := strings.TrimSpace(toColumn)
		if targetID == "" {
			targetID = c.Column
		}
		target := b.FindColumn(targetID)
		if target == nil {
			if strings.TrimSpace(toColumn) != "" {
				return false, nil, fmt.Errorf("%w: column %q not found", store.ErrInvalidInput, targetID)
			}
			if len(b.Columns) == 0 {
				return false, nil, fmt.Errorf("%w: board has no columns", store.ErrInvalidInput)
			}
			target = &b.Columns[0]
		}
		if !c.Archived && c.Column == target.ID {
			return false, nil, nil
		}
		c.Archived = false
		c.ArchivedAt = nil
		c.ArchiveOutcome = ""
		c.Column = target.ID
		c.Revision = b.Revision
		c.UpdatedAt = now
		store.InsertIntoOrder(b.ColumnOrder, target.ID, c.ID, 0)
		return true, []domain.Event{{Author: normAuthor, Kind: "unarchived", ToCol: target.ID, Timestamp: now}}, nil
	})
}

func (s *RemoteStore) ArchiveColumn(ctx context.Context, colID string, author domain.Author) (int, error) {
	normAuthor, err := store.NormalizeAuthor(author)
	if err != nil {
		return 0, err
	}
	archived := 0
	err = s.mutate(ctx, true, func(st *boardState, now time.Time) (bool, error) {
		b := &st.Board
		col := b.FindColumn(colID)
		if col == nil || !col.MarksDone {
			return false, fmt.Errorf("%w: column %q must exist and have marks_done=true", store.ErrInvalidInput, colID)
		}
		count := 0
		for _, c := range st.Cards {
			if c.Archived || c.Column != colID || c.ActiveRun.IsActive(now) {
				continue
			}
			ts := now
			c.Archived = true
			c.ArchivedAt = &ts
			c.ArchiveOutcome = domain.ArchiveCompleted
			c.Revision = b.Revision
			c.UpdatedAt = now
			store.RemoveFromOrder(b.ColumnOrder, c.ID)
			if err := commitCard(st, &c, domain.Event{
				Author: normAuthor, Kind: "archived", FromCol: colID, Body: "Archived as completed.", Timestamp: now,
			}); err != nil {
				return false, err
			}
			count++
		}
		archived = count
		return count > 0, nil
	})
	return archived, err
}

func (s *RemoteStore) DeleteCard(ctx context.Context, cardID string) error {
	if !domain.IsSafePathSegment(cardID) {
		return fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, cardID)
	}
	err := s.mutate(ctx, true, func(st *boardState, now time.Time) (bool, error) {
		c, ok := st.Cards[cardID]
		if !ok {
			return false, fmt.Errorf("%w: card %s", store.ErrNotFound, cardID)
		}
		if err := store.CheckLeaseGuard(c, false, now); err != nil {
			return false, err
		}
		delete(st.Cards, cardID)
		store.RemoveFromOrder(st.Board.ColumnOrder, cardID)
		return true, nil
	})
	if err != nil {
		return err
	}
	_ = s.obj.Delete(ctx, s.runDetailObject(cardID))
	return nil
}

func (s *RemoteStore) ClearColumn(ctx context.Context, colID string) (int, error) {
	var deletedIDs []string
	err := s.mutate(ctx, true, func(st *boardState, now time.Time) (bool, error) {
		b := &st.Board
		col := b.FindColumn(colID)
		if col == nil || !col.MarksDone {
			return false, fmt.Errorf("%w: column %q must exist and have marks_done=true", store.ErrInvalidInput, colID)
		}
		ids := make([]string, 0)
		for id, c := range st.Cards {
			if c.Archived || c.Column != colID || c.ActiveRun.IsActive(now) {
				continue
			}
			delete(st.Cards, id)
			store.RemoveFromOrder(b.ColumnOrder, id)
			ids = append(ids, id)
		}
		deletedIDs = ids
		return len(ids) > 0, nil
	})
	if err != nil {
		return 0, err
	}
	for _, id := range deletedIDs {
		_ = s.obj.Delete(ctx, s.runDetailObject(id))
	}
	return len(deletedIDs), nil
}

func (s *RemoteStore) RemoveCardMedia(ctx context.Context, cardID string, blobIDs []string, author domain.Author, overrideLease bool) (domain.Card, int, error) {
	normAuthor, err := store.NormalizeAuthor(author)
	if err != nil {
		return domain.Card{}, 0, err
	}
	targets := domain.DedupeStrings(blobIDs)
	if len(targets) == 0 {
		return domain.Card{}, 0, fmt.Errorf("%w: at least one media blob_id is required", store.ErrInvalidInput)
	}
	var removedCount int
	updated, err := s.mutateCard(ctx, cardID, true, func(st *boardState, c *domain.Card, now time.Time) (bool, []domain.Event, error) {
		if err := store.CheckLeaseGuard(*c, overrideLease, now); err != nil {
			return false, nil, err
		}
		auditEv, count, err := store.RemoveCardMediaEntries(c, targets, normAuthor, now)
		if err != nil {
			return false, nil, err
		}
		c.Events = append(c.Events, auditEv)
		c.Revision = st.Board.Revision
		c.UpdatedAt = now
		removedCount = count
		return true, nil, nil
	})
	return updated, removedCount, err
}

func (s *RemoteStore) AppendEvent(ctx context.Context, cardID string, ev domain.Event) (domain.Event, error) {
	author, err := store.NormalizeAuthor(ev.Author)
	if err != nil {
		return domain.Event{}, err
	}
	ev.Author = author
	var written domain.Event
	_, err = s.mutateCard(ctx, cardID, true, func(st *boardState, c *domain.Card, _ time.Time) (bool, []domain.Event, error) {
		nextEv := ev
		nextEv.CardID = cardID
		if strings.TrimSpace(nextEv.Kind) == "" {
			nextEv.Kind = "commented"
		}
		prepared, err := prepareEvent(nextEv)
		if err != nil {
			return false, nil, err
		}
		c.Events = append(c.Events, prepared)
		st.Board.UpdatedAt = prepared.Timestamp
		written = prepared
		return true, nil, nil
	})
	return written, err
}

func (s *RemoteStore) ClaimCard(ctx context.Context, cardID string, lease domain.RunLease) (domain.Card, error) {
	if strings.TrimSpace(lease.RunID) == "" || strings.TrimSpace(lease.ColumnID) == "" {
		return domain.Card{}, fmt.Errorf("%w: lease requires run_id and column_id", store.ErrInvalidInput)
	}
	return s.mutateCard(ctx, cardID, true, func(st *boardState, c *domain.Card, now time.Time) (bool, []domain.Event, error) {
		if c.Column != lease.ColumnID {
			return false, nil, fmt.Errorf("%w: card %s is in %q, not %q", store.ErrLeaseMismatch, cardID, c.Column, lease.ColumnID)
		}
		if c.ActiveRun.IsActive(now) && c.ActiveRun.RunID != lease.RunID {
			return false, nil, fmt.Errorf("%w: card %s claimed by %s", store.ErrLeaseActive, cardID, c.ActiveRun.RunID)
		}
		l := lease
		if l.ClaimedAt.IsZero() {
			l.ClaimedAt = now
		}
		c.ActiveRun = &l
		c.Revision = st.Board.Revision
		c.UpdatedAt = now
		return true, []domain.Event{{Author: domain.AuthorAgent, Kind: "claimed", Timestamp: now, ToCol: c.Column, Body: l.RunID}}, nil
	})
}

func (s *RemoteStore) SetLeaseBackendRunID(ctx context.Context, cardID, leaseRunID, backendRunID string) error {
	if strings.TrimSpace(leaseRunID) == "" || strings.TrimSpace(backendRunID) == "" {
		return fmt.Errorf("%w: lease_run_id and backend_run_id are required", store.ErrInvalidInput)
	}
	_, err := s.mutateCard(ctx, cardID, false, func(_ *boardState, c *domain.Card, _ time.Time) (bool, []domain.Event, error) {
		if c.ActiveRun == nil || c.ActiveRun.RunID != leaseRunID {
			return false, nil, fmt.Errorf("%w: card %s is not claimed by %s", store.ErrLeaseMismatch, cardID, leaseRunID)
		}
		c.ActiveRun.BackendRunID = backendRunID
		return true, nil, nil
	})
	return err
}

func (s *RemoteStore) ReleaseClaim(ctx context.Context, cardID, runID string) (domain.Card, error) {
	return s.mutateCard(ctx, cardID, true, func(st *boardState, c *domain.Card, now time.Time) (bool, []domain.Event, error) {
		if c.ActiveRun == nil {
			return false, nil, nil
		}
		if runID != "" && c.ActiveRun.RunID != runID {
			return false, nil, fmt.Errorf("%w: card %s claimed by %s, not %s", store.ErrLeaseMismatch, cardID, c.ActiveRun.RunID, runID)
		}
		prevRun := c.ActiveRun.RunID
		c.ActiveRun = nil
		c.Revision = st.Board.Revision
		c.UpdatedAt = now
		return true, []domain.Event{{Author: domain.AuthorAgent, Kind: "released", Timestamp: now, FromCol: c.Column, Body: prevRun}}, nil
	})
}

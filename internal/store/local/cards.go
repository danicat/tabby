// SPDX-License-Identifier: Apache-2.0

package local

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/danicat/mcp-app-kit/pathguard"
	"github.com/danicat/tabby/internal/domain"
	"github.com/danicat/tabby/internal/store"
	"gopkg.in/yaml.v3"
)

func normalizeAuthor(a domain.Author) (domain.Author, error) {
	if a == "" {
		return domain.AuthorHuman, nil
	}
	if !domain.IsValidAuthor(a) {
		return "", fmt.Errorf("%w: invalid author %q (must be human or agent)", store.ErrInvalidInput, a)
	}
	return a, nil
}

func (s *Store) safeCardPaths(cardID string) (mdPath, evPath string, err error) {
	if !domain.IsSafePathSegment(cardID) {
		return "", "", fmt.Errorf("%w: invalid card id %q", store.ErrInvalidInput, cardID)
	}
	root := filepath.Join(s.dataDir, "cards")
	mdPath = filepath.Clean(filepath.Join(root, cardID+".md"))
	if err := pathguard.EnsureConfined([]string{root}, mdPath); err != nil {
		return "", "", fmt.Errorf("%w: card path outside root", store.ErrInvalidInput)
	}
	return mdPath, filepath.Clean(filepath.Join(root, cardID+".events.jsonl")), nil
}

func serializeCard(c domain.Card) ([]byte, error) {
	fm, err := yaml.Marshal(c)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(fm)
	buf.WriteString("---\n")
	if desc := strings.TrimSpace(c.Description); desc != "" {
		buf.WriteByte('\n')
		buf.WriteString(desc)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

func parseCard(raw []byte) (domain.Card, error) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return domain.Card{}, errors.New("missing YAML frontmatter opening delimiter")
	}
	fmText, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		if fmText, ok = strings.CutSuffix(rest, "\n---"); !ok {
			return domain.Card{}, errors.New("missing YAML frontmatter closing delimiter")
		}
		body = ""
	}
	var c domain.Card
	if err := yaml.Unmarshal([]byte(fmText), &c); err != nil {
		return domain.Card{}, fmt.Errorf("parse card frontmatter: %w", err)
	}
	if !domain.IsSafePathSegment(c.ID) {
		return domain.Card{}, fmt.Errorf("invalid card id %q", c.ID)
	}
	c.Description = strings.TrimSpace(body)
	return c, nil
}

const maxEventLineBytes = 4 << 20 // 4 MiB max serialized JSONL event line

func readEvents(evPath string) ([]domain.Event, error) {
	f, err := os.Open(evPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []domain.Event
	r := bufio.NewReaderSize(f, 64*1024)
	for {
		raw, err := r.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if line := bytes.TrimSpace(raw); len(line) > 0 {
			var ev domain.Event
			if err := json.Unmarshal(line, &ev); err != nil {
				return nil, fmt.Errorf("parse event line: %w", err)
			}
			out = append(out, ev)
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	return out, nil
}

func prepareEventLine(ev domain.Event) (domain.Event, []byte, error) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("%s-EV-%d-%s", ev.CardID, ev.Timestamp.UnixMicro(), randHex(3))
	}
	if !domain.IsValidAuthor(ev.Author) {
		ev.Author = domain.AuthorHuman
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return domain.Event{}, nil, err
	}
	if len(line) > maxEventLineBytes {
		return domain.Event{}, nil, fmt.Errorf("%w: event exceeds %d byte limit", store.ErrInvalidInput, maxEventLineBytes)
	}
	return ev, line, nil
}

func writeEventLine(evPath string, line []byte) error {
	f, err := os.OpenFile(evPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func appendEventFile(evPath string, ev domain.Event) (domain.Event, error) {
	ev, line, err := prepareEventLine(ev)
	if err != nil {
		return domain.Event{}, err
	}
	if err := writeEventLine(evPath, line); err != nil {
		return domain.Event{}, err
	}
	return ev, nil
}

func (s *Store) writeCardFileLocked(c domain.Card) (string, error) {
	mdPath, evPath, err := s.safeCardPaths(c.ID)
	if err != nil {
		return "", err
	}
	raw, err := serializeCard(c)
	if err != nil {
		return "", err
	}
	return evPath, pathguard.WriteFileAtomic(mdPath, raw, 0o644)
}

func (s *Store) writeCardAndEvent(c *domain.Card, ev domain.Event) error {
	ev.CardID = c.ID
	written, line, err := prepareEventLine(ev)
	if err != nil {
		return err
	}
	evPath, err := s.writeCardFileLocked(*c)
	if err != nil {
		return err
	}
	if err := writeEventLine(evPath, line); err != nil {
		return err
	}
	c.Events = append(c.Events, written)
	domain.HydrateCard(c)
	return nil
}

func (s *Store) removeCardLocked(b *domain.Board, cardID string) error {
	mdPath, evPath, err := s.safeCardPaths(cardID)
	if err != nil {
		return err
	}
	if err := os.Remove(mdPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.Remove(evPath)
	_ = os.Remove(s.runDetailPath(cardID))
	removeFromOrder(b.ColumnOrder, cardID)
	return nil
}

func (s *Store) readCardLocked(cardID string, withEvents bool) (domain.Card, error) {
	mdPath, evPath, err := s.safeCardPaths(cardID)
	if err != nil {
		return domain.Card{}, err
	}
	raw, err := os.ReadFile(mdPath)
	if err != nil {
		if os.IsNotExist(err) {
			return domain.Card{}, fmt.Errorf("%w: card %s", store.ErrNotFound, cardID)
		}
		return domain.Card{}, err
	}
	c, err := parseCard(raw)
	if err != nil {
		return domain.Card{}, fmt.Errorf("parse card %s: %w", cardID, err)
	}
	if withEvents {
		if c.Events, err = readEvents(evPath); err != nil {
			return domain.Card{}, err
		}
		domain.HydrateCard(&c)
	}
	return c, nil
}

func (s *Store) loadAllCardsLocked(withEvents bool) ([]domain.Card, error) {
	entries, err := os.ReadDir(filepath.Join(s.dataDir, "cards"))
	if err != nil {
		return nil, err
	}
	out := make([]domain.Card, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			c, err := s.readCardLocked(strings.TrimSuffix(e.Name(), ".md"), withEvents)
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
	}
	return out, nil
}

func orderBoardCards(b domain.Board, cards []domain.Card) {
	colPos := make(map[string]map[string]int, len(b.ColumnOrder))
	for col, ids := range b.ColumnOrder {
		m := make(map[string]int, len(ids))
		for i, id := range ids {
			m[id] = i + 1
		}
		colPos[col] = m
	}
	sort.Slice(cards, func(i, j int) bool {
		if ci, cj := b.ColumnIndex(cards[i].Column), b.ColumnIndex(cards[j].Column); ci != cj {
			return ci < cj
		}
		pi, pj := colPos[cards[i].Column][cards[i].ID], colPos[cards[j].Column][cards[j].ID]
		if pi > 0 && pj > 0 && pi != pj {
			return pi < pj
		}
		if (pi > 0) != (pj > 0) {
			return pi > 0
		}
		return cards[i].ID < cards[j].ID
	})
	posByCol := make(map[string]int)
	for i := range cards {
		posByCol[cards[i].Column]++
		cards[i].Position = posByCol[cards[i].Column]
	}
}

func cardPosition(b domain.Board, col, cardID string) int {
	if idx := slices.Index(b.ColumnOrder[col], cardID); idx >= 0 {
		return idx + 1
	}
	return 0
}

func removeFromOrder(order map[string][]string, cardID string) {
	for col, ids := range order {
		if idx := slices.Index(ids, cardID); idx >= 0 {
			order[col] = slices.Delete(ids, idx, idx+1)
		}
	}
}

func insertIntoOrder(order map[string][]string, col, cardID string, pos int) {
	removeFromOrder(order, cardID)
	ids := order[col]
	if pos <= 0 || pos > len(ids)+1 {
		order[col] = append(ids, cardID)
		return
	}
	order[col] = slices.Insert(ids, pos-1, cardID)
}

func checkLeaseGuard(c domain.Card, override bool, now time.Time) error {
	if !override && c.ActiveRun.IsActive(now) {
		return fmt.Errorf("%w: card %s is claimed by run %s", store.ErrLeaseActive, c.ID, c.ActiveRun.RunID)
	}
	return nil
}

func matchesQuery(c domain.Card, q string) bool {
	if q == "" {
		return true
	}
	for _, field := range []string{c.ID, c.Title, c.Description, c.EnvPath()} {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	for _, t := range c.Tags {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	return false
}

func hydrateBlockedBySlice(b domain.Board, all []domain.Card, target []domain.Card) {
	marksDone := b.MarksDoneSet()
	byID := make(map[string]domain.Card, len(all))
	for _, c := range all {
		byID[c.ID] = c
	}
	for i := range target {
		if len(target[i].DependsOn) > 0 {
			target[i].BlockedBy = domain.ComputeBlockedBy(target[i], marksDone, byID)
		}
	}
}

func (s *Store) hydrateSingleBlockedByLocked(b domain.Board, c *domain.Card) {
	if len(c.DependsOn) == 0 {
		c.BlockedBy = nil
		return
	}
	marksDone := b.MarksDoneSet()
	byID := make(map[string]domain.Card, len(c.DependsOn))
	for _, depID := range domain.NormalizeCardIDs(c.DependsOn) {
		if dep, err := s.readCardLocked(depID, false); err == nil {
			byID[dep.ID] = dep
		}
	}
	c.BlockedBy = domain.ComputeBlockedBy(*c, marksDone, byID)
}

func (s *Store) ListCards(ctx context.Context, f domain.CardFilter) ([]domain.CardSummary, error) {
	if f.Limit < 0 || f.Offset < 0 {
		return nil, fmt.Errorf("%w: limit and offset must be non-negative", store.ErrInvalidInput)
	}
	out := []domain.CardSummary{}
	err := s.withLock(ctx, false, func() error {
		b, err := s.readBoardLocked()
		if err != nil {
			return err
		}
		cards, err := s.loadAllCardsLocked(true)
		if err != nil {
			return err
		}
		orderBoardCards(b, cards)
		hydrateBlockedBySlice(b, cards, cards)
		q := strings.ToLower(strings.TrimSpace(f.Query))
		archMode := strings.ToLower(strings.TrimSpace(f.Archived))
		if archMode == "" {
			archMode = "exclude"
		}
		var matched []domain.Card
		for _, c := range cards {
			switch archMode {
			case "only":
				if !c.Archived {
					continue
				}
			case "include":
			default:
				if c.Archived {
					continue
				}
			}
			if (f.Column != "" && c.Column != f.Column) || (f.Tag != "" && !domain.HasTag(c.Tags, f.Tag)) || !matchesQuery(c, q) {
				continue
			}
			matched = append(matched, c)
		}
		if archMode == "only" {
			sort.Slice(matched, func(i, j int) bool {
				ti, tj := matched[i].UpdatedAt, matched[j].UpdatedAt
				if matched[i].ArchivedAt != nil {
					ti = *matched[i].ArchivedAt
				}
				if matched[j].ArchivedAt != nil {
					tj = *matched[j].ArchivedAt
				}
				if !ti.Equal(tj) {
					return ti.After(tj)
				}
				return matched[i].ID > matched[j].ID
			})
		}
		for _, c := range matched {
			out = append(out, c.Summary())
		}
		if f.Offset > 0 {
			if f.Offset >= len(out) {
				out = []domain.CardSummary{}
				return nil
			}
			out = out[f.Offset:]
		}
		if f.Limit > 0 && f.Limit < len(out) {
			out = out[:f.Limit]
		}
		return nil
	})
	return out, err
}

func (s *Store) ListFullCards(ctx context.Context) ([]domain.Card, error) {
	out := []domain.Card{}
	err := s.withLock(ctx, false, func() error {
		b, err := s.readBoardLocked()
		if err != nil {
			return err
		}
		all, err := s.loadAllCardsLocked(true)
		if err != nil {
			return err
		}
		active := make([]domain.Card, 0, len(all))
		for _, c := range all {
			if !c.Archived {
				active = append(active, c)
			}
		}
		orderBoardCards(b, active)
		hydrateBlockedBySlice(b, all, active)
		out = active
		return nil
	})
	return out, err
}

func (s *Store) ListArchivedFullCards(ctx context.Context) ([]domain.Card, error) {
	out := []domain.Card{}
	err := s.withLock(ctx, false, func() error {
		all, err := s.loadAllCardsLocked(true)
		if err != nil {
			return err
		}
		archived := make([]domain.Card, 0)
		for _, c := range all {
			if c.Archived {
				archived = append(archived, c)
			}
		}
		sort.Slice(archived, func(i, j int) bool {
			ti, tj := archived[i].UpdatedAt, archived[j].UpdatedAt
			if archived[i].ArchivedAt != nil {
				ti = *archived[i].ArchivedAt
			}
			if archived[j].ArchivedAt != nil {
				tj = *archived[j].ArchivedAt
			}
			if !ti.Equal(tj) {
				return ti.After(tj)
			}
			return archived[i].ID > archived[j].ID
		})
		out = archived
		return nil
	})
	return out, err
}

func (s *Store) GetCard(ctx context.Context, cardID string) (domain.Card, error) {
	var out domain.Card
	err := s.withLock(ctx, false, func() error {
		b, err := s.readBoardLocked()
		if err != nil {
			return err
		}
		c, err := s.readCardLocked(cardID, true)
		if err != nil {
			return err
		}
		c.Position = cardPosition(b, c.Column, c.ID)
		s.hydrateSingleBlockedByLocked(b, &c)
		out = c
		return nil
	})
	return out, err
}

func (s *Store) CreateCard(ctx context.Context, in domain.CreateCard) (domain.Card, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return domain.Card{}, fmt.Errorf("%w: title is required", store.ErrInvalidInput)
	}
	author, err := normalizeAuthor(in.Author)
	if err != nil {
		return domain.Card{}, err
	}
	var created domain.Card
	err = s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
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
		env, err := domain.NormalizeEnvironment(in.Environment)
		if err != nil {
			return false, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
		}
		if env != nil && !domain.IsWorkspaceAllowed(env.Path, b.WorkspaceRoots) {
			if len(b.WorkspaceRoots) == 0 {
				return false, fmt.Errorf("%w: cannot assign environment %q because no workspace roots are configured yet; add a workspace root in Settings first", store.ErrInvalidInput, env.Path)
			}
			return false, fmt.Errorf("%w: environment path %q is outside configured workspace_roots", store.ErrInvalidInput, env.Path)
		}
		deps := domain.NormalizeCardIDs(in.DependsOn)
		nextID := fmt.Sprintf("T-%04d", b.NextCardNum+1)
		if len(deps) > 0 {
			all, err := s.loadAllCardsLocked(false)
			if err != nil {
				return false, err
			}
			byID := make(map[string]domain.Card, len(all))
			for _, existing := range all {
				byID[existing.ID] = existing
			}
			if err := domain.ValidateDependencies(nextID, deps, byID); err != nil {
				return false, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
			}
		}
		b.NextCardNum++
		c := domain.Card{
			ID: nextID, Title: title, Description: strings.TrimSpace(in.Description),
			Column: col.ID, Environment: env, Tags: domain.DedupeStrings(in.Tags), DependsOn: deps,
			Paired:   in.Paired,
			Media:    in.Media,
			Revision: b.Revision, CreatedAt: now, UpdatedAt: now,
		}
		if err := s.writeCardAndEvent(&c, domain.Event{Author: author, Kind: "created", Timestamp: now, ToCol: c.Column}); err != nil {
			return false, err
		}
		insertIntoOrder(b.ColumnOrder, c.Column, c.ID, in.Position)
		c.Position = cardPosition(*b, c.Column, c.ID)
		s.hydrateSingleBlockedByLocked(*b, &c)
		created = c
		return true, nil
	})
	return created, err
}

func (s *Store) UpdateCard(ctx context.Context, in domain.UpdateCard) (domain.Card, error) {
	author, err := normalizeAuthor(in.Author)
	if err != nil {
		return domain.Card{}, err
	}
	var updated domain.Card
	err = s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		c, err := s.readCardLocked(in.ID, true)
		if err != nil {
			return false, err
		}
		if err := checkLeaseGuard(c, in.OverrideLease, now); err != nil {
			return false, err
		}
		if in.BaseRevision != nil && *in.BaseRevision != c.Revision {
			return false, fmt.Errorf("%w: card %s is at revision %d, want %d", store.ErrRevisionConflict, c.ID, c.Revision, *in.BaseRevision)
		}
		if in.Title != nil {
			if c.Title = strings.TrimSpace(*in.Title); c.Title == "" {
				return false, fmt.Errorf("%w: title cannot be empty", store.ErrInvalidInput)
			}
		}
		if in.Description != nil {
			c.Description = strings.TrimSpace(*in.Description)
		}
		if in.Environment != nil {
			env, err := domain.NormalizeEnvironment(in.Environment)
			if err != nil {
				return false, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
			}
			if env != nil && !domain.IsWorkspaceAllowed(env.Path, b.WorkspaceRoots) {
				if len(b.WorkspaceRoots) == 0 {
					return false, fmt.Errorf("%w: cannot assign environment %q because no workspace roots are configured yet; add a workspace root in Settings first", store.ErrInvalidInput, env.Path)
				}
				return false, fmt.Errorf("%w: environment path %q is outside configured workspace_roots", store.ErrInvalidInput, env.Path)
			}
			c.Environment = env
		}
		if in.Tags != nil {
			c.Tags = domain.DedupeStrings(*in.Tags)
		}
		if in.DependsOn != nil {
			deps := domain.NormalizeCardIDs(*in.DependsOn)
			if len(deps) > 0 {
				all, err := s.loadAllCardsLocked(false)
				if err != nil {
					return false, err
				}
				byID := make(map[string]domain.Card, len(all))
				for _, existing := range all {
					byID[existing.ID] = existing
				}
				if err := domain.ValidateDependencies(c.ID, deps, byID); err != nil {
					return false, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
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
		c.Revision, c.UpdatedAt = b.Revision, now
		if err := s.writeCardAndEvent(&c, domain.Event{Author: author, Kind: "updated", Timestamp: now, FactStrip: in.FactStrip}); err != nil {
			return false, err
		}
		c.Position = cardPosition(*b, c.Column, c.ID)
		s.hydrateSingleBlockedByLocked(*b, &c)
		updated = c
		return true, nil
	})
	return updated, err
}

func (s *Store) MoveCards(ctx context.Context, in domain.MoveCards) ([]domain.Card, error) {
	ids := domain.DedupeStrings(in.CardIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: card_ids is required", store.ErrInvalidInput)
	}
	author, err := normalizeAuthor(in.Author)
	if err != nil {
		return nil, err
	}
	var moved []domain.Card
	err = s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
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
			c, err := s.readCardLocked(id, true)
			if err != nil {
				return false, err
			}
			if err := checkLeaseGuard(c, in.OverrideLease, now); err != nil {
				return false, err
			}
			loaded = append(loaded, c)
		}
		reason := strings.TrimSpace(in.Reason)
		for i := range loaded {
			c := &loaded[i]
			fromCol, fromIdx, fromDef := c.Column, b.ColumnIndex(c.Column), b.FindColumn(c.Column)
			kind := "moved"
			if fromCol != target.ID && author == domain.AuthorAgent && (fromIdx > toIdx || (fromDef != nil && fromDef.RejectTo == target.ID)) {
				kind = "bounced"
			}
			if _, _, err := prepareEventLine(domain.Event{
				CardID: c.ID, Author: author, Kind: kind, Timestamp: now, FromCol: fromCol, ToCol: target.ID,
				Body: reason, Media: in.Media, FactStrip: in.FactStrip,
			}); err != nil {
				return false, err
			}
		}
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
			if in.ResetBounces {
				_, evPath, _ := s.safeCardPaths(c.ID)
				ev, err := appendEventFile(evPath, domain.Event{CardID: c.ID, Author: author, Kind: "bounces_reset", Timestamp: now})
				if err != nil {
					return false, err
				}
				c.Events = append(c.Events, ev)
			}
			kind := "moved"
			if fromCol != target.ID && author == domain.AuthorAgent && (fromIdx > toIdx || (fromDef != nil && fromDef.RejectTo == target.ID)) {
				kind = "bounced"
			}
			if err := s.writeCardAndEvent(c, domain.Event{
				Author: author, Kind: kind, Timestamp: now, FromCol: fromCol, ToCol: target.ID,
				Body: reason, Media: in.Media, RunURI: strings.TrimSpace(in.RunURI), FactStrip: in.FactStrip,
			}); err != nil {
				return false, err
			}
			pos := in.Position
			if pos > 0 {
				pos += i
			}
			insertIntoOrder(b.ColumnOrder, target.ID, c.ID, pos)
		}
		for i := range loaded {
			loaded[i].Position = cardPosition(*b, loaded[i].Column, loaded[i].ID)
		}
		moved = loaded
		return true, nil
	})
	return moved, err
}

func (s *Store) ReorderColumn(ctx context.Context, colID string, cardIDs []string) error {
	return s.withMutate(ctx, func(b *domain.Board, _ time.Time) (bool, error) {
		if b.FindColumn(colID) == nil {
			return false, fmt.Errorf("%w: column %q not found", store.ErrInvalidInput, colID)
		}
		cards, err := s.loadAllCardsLocked(false)
		if err != nil {
			return false, err
		}
		inCol := make(map[string]bool)
		for _, c := range cards {
			if c.Column == colID {
				inCol[c.ID] = true
			}
		}
		ordered := make([]string, 0, len(inCol))
		seen := make(map[string]bool, len(cardIDs))
		for _, id := range cardIDs {
			if !inCol[id] {
				return false, fmt.Errorf("%w: card %s not in column %q", store.ErrInvalidInput, id, colID)
			}
			if !seen[id] {
				seen[id] = true
				ordered = append(ordered, id)
			}
		}
		for _, id := range b.ColumnOrder[colID] {
			if inCol[id] && !seen[id] {
				seen[id] = true
				ordered = append(ordered, id)
			}
		}
		var rest []string
		for id := range inCol {
			if !seen[id] {
				rest = append(rest, id)
			}
		}
		sort.Strings(rest)
		b.ColumnOrder[colID] = append(ordered, rest...)
		return true, nil
	})
}

func rewriteEventsFile(evPath string, events []domain.Event) error {
	var buf bytes.Buffer
	for _, ev := range events {
		line, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return pathguard.WriteFileAtomic(evPath, buf.Bytes(), 0o644)
}

func (s *Store) RemoveCardMedia(ctx context.Context, cardID string, blobIDs []string, author domain.Author, overrideLease bool) (domain.Card, int, error) {
	normAuthor, err := normalizeAuthor(author)
	if err != nil {
		return domain.Card{}, 0, err
	}
	targets := domain.DedupeStrings(blobIDs)
	if len(targets) == 0 {
		return domain.Card{}, 0, fmt.Errorf("%w: at least one media blob_id is required", store.ErrInvalidInput)
	}
	targetSet := make(map[string]struct{}, len(targets))
	for _, id := range targets {
		targetSet[id] = struct{}{}
	}

	var updated domain.Card
	var removedCount int
	err = s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		c, err := s.readCardLocked(cardID, true)
		if err != nil {
			return false, err
		}
		if err := checkLeaseGuard(c, overrideLease, now); err != nil {
			return false, err
		}

		removedBlobs := make(map[string]string)
		nextCardMedia := make([]domain.MediaRef, 0, len(c.Media))
		for _, m := range c.Media {
			if _, drop := targetSet[m.BlobID]; drop {
				if _, seen := removedBlobs[m.BlobID]; !seen {
					name := strings.TrimSpace(m.FileName)
					if name == "" {
						name = m.BlobID
					}
					removedBlobs[m.BlobID] = name
				}
				continue
			}
			nextCardMedia = append(nextCardMedia, m)
		}

		for i := range c.Events {
			if len(c.Events[i].Media) == 0 {
				continue
			}
			filtered := make([]domain.MediaRef, 0, len(c.Events[i].Media))
			for _, m := range c.Events[i].Media {
				if _, drop := targetSet[m.BlobID]; drop {
					if _, seen := removedBlobs[m.BlobID]; !seen {
						name := strings.TrimSpace(m.FileName)
						if name == "" {
							name = m.BlobID
						}
						removedBlobs[m.BlobID] = name
					}
					continue
				}
				filtered = append(filtered, m)
			}
			if len(filtered) != len(c.Events[i].Media) {
				c.Events[i].Media = filtered
			}
		}

		if len(removedBlobs) == 0 {
			return false, fmt.Errorf("%w: none of the specified attachments exist on card %s", store.ErrNotFound, cardID)
		}

		removedNames := make([]string, 0, len(removedBlobs))
		for _, id := range targets {
			if name, ok := removedBlobs[id]; ok {
				removedNames = append(removedNames, name)
			}
		}
		auditEv, _, err := prepareEventLine(domain.Event{
			CardID:    c.ID,
			Author:    normAuthor,
			Kind:      "media_removed",
			Timestamp: now,
			Body:      fmt.Sprintf("Removed %d attachment(s): %s", len(removedBlobs), strings.Join(removedNames, ", ")),
		})
		if err != nil {
			return false, err
		}
		c.Events = append(c.Events, auditEv)

		c.Media = nextCardMedia
		c.Revision = b.Revision
		c.UpdatedAt = now
		evPath, err := s.writeCardFileLocked(c)
		if err != nil {
			return false, err
		}
		if err := rewriteEventsFile(evPath, c.Events); err != nil {
			return false, err
		}
		domain.HydrateCard(&c)
		c.Position = cardPosition(*b, c.Column, c.ID)
		s.hydrateSingleBlockedByLocked(*b, &c)
		updated = c
		removedCount = len(removedBlobs)
		return true, nil
	})
	return updated, removedCount, err
}

func (s *Store) ArchiveCard(ctx context.Context, cardID string, outcome domain.ArchiveOutcome, reason string, author domain.Author) (domain.Card, error) {
	normAuthor, err := normalizeAuthor(author)
	if err != nil {
		return domain.Card{}, err
	}
	var archived domain.Card
	err = s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		c, err := s.readCardLocked(cardID, true)
		if err != nil {
			return false, err
		}
		if err := checkLeaseGuard(c, false, now); err != nil {
			return false, err
		}
		col := b.FindColumn(c.Column)
		normOutcome, err := domain.NormalizeArchiveOutcome(outcome, col != nil && col.MarksDone)
		if err != nil {
			return false, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
		}
		if c.Archived && c.ArchiveOutcome == normOutcome {
			archived = c
			return false, nil
		}
		ts := now
		c.Archived = true
		c.ArchivedAt = &ts
		c.ArchiveOutcome = normOutcome
		c.Revision = b.Revision
		c.UpdatedAt = now
		removeFromOrder(b.ColumnOrder, c.ID)
		body := strings.TrimSpace(reason)
		if body == "" {
			body = fmt.Sprintf("Archived as %s.", normOutcome)
		} else {
			body = fmt.Sprintf("Archived as %s: %s", normOutcome, body)
		}
		if err := s.writeCardAndEvent(&c, domain.Event{
			Author:    normAuthor,
			Kind:      "archived",
			FromCol:   c.Column,
			Body:      body,
			Timestamp: now,
		}); err != nil {
			return false, err
		}
		archived = c
		return true, nil
	})
	return archived, err
}

func (s *Store) UnarchiveCard(ctx context.Context, cardID, toColumn string, author domain.Author) (domain.Card, error) {
	normAuthor, err := normalizeAuthor(author)
	if err != nil {
		return domain.Card{}, err
	}
	var restored domain.Card
	err = s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		c, err := s.readCardLocked(cardID, true)
		if err != nil {
			return false, err
		}
		targetID := strings.TrimSpace(toColumn)
		if targetID == "" {
			targetID = c.Column
		}
		target := b.FindColumn(targetID)
		if target == nil {
			if strings.TrimSpace(toColumn) != "" {
				return false, fmt.Errorf("%w: column %q not found", store.ErrInvalidInput, targetID)
			}
			if len(b.Columns) == 0 {
				return false, fmt.Errorf("%w: board has no columns", store.ErrInvalidInput)
			}
			target = &b.Columns[0]
		}
		if !c.Archived && c.Column == target.ID {
			restored = c
			return false, nil
		}
		c.Archived = false
		c.ArchivedAt = nil
		c.ArchiveOutcome = ""
		c.Column = target.ID
		c.Revision = b.Revision
		c.UpdatedAt = now
		insertIntoOrder(b.ColumnOrder, target.ID, c.ID, 0)
		if err := s.writeCardAndEvent(&c, domain.Event{
			Author:    normAuthor,
			Kind:      "unarchived",
			ToCol:     target.ID,
			Timestamp: now,
		}); err != nil {
			return false, err
		}
		c.Position = cardPosition(*b, target.ID, c.ID)
		s.hydrateSingleBlockedByLocked(*b, &c)
		restored = c
		return true, nil
	})
	return restored, err
}

func (s *Store) ArchiveColumn(ctx context.Context, colID string, author domain.Author) (int, error) {
	normAuthor, err := normalizeAuthor(author)
	if err != nil {
		return 0, err
	}
	archived := 0
	err = s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		col := b.FindColumn(colID)
		if col == nil || !col.MarksDone {
			return false, fmt.Errorf("%w: column %q must exist and have marks_done=true", store.ErrInvalidInput, colID)
		}
		cards, err := s.loadAllCardsLocked(true)
		if err != nil {
			return false, err
		}
		for i := range cards {
			c := &cards[i]
			if c.Archived || c.Column != colID || c.ActiveRun.IsActive(now) {
				continue
			}
			ts := now
			c.Archived = true
			c.ArchivedAt = &ts
			c.ArchiveOutcome = domain.ArchiveCompleted
			c.Revision = b.Revision
			c.UpdatedAt = now
			removeFromOrder(b.ColumnOrder, c.ID)
			if err := s.writeCardAndEvent(c, domain.Event{
				Author:    normAuthor,
				Kind:      "archived",
				FromCol:   colID,
				Body:      "Archived as completed.",
				Timestamp: now,
			}); err != nil {
				return false, err
			}
			archived++
		}
		return archived > 0, nil
	})
	return archived, err
}

func (s *Store) DeleteCard(ctx context.Context, cardID string) error {
	return s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		c, err := s.readCardLocked(cardID, false)
		if err != nil {
			return false, err
		}
		if err := checkLeaseGuard(c, false, now); err != nil {
			return false, err
		}
		return true, s.removeCardLocked(b, cardID)
	})
}

func (s *Store) ClearColumn(ctx context.Context, colID string) (int, error) {
	deleted := 0
	err := s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		col := b.FindColumn(colID)
		if col == nil || !col.MarksDone {
			return false, fmt.Errorf("%w: column %q must exist and have marks_done=true", store.ErrInvalidInput, colID)
		}
		cards, err := s.loadAllCardsLocked(false)
		if err != nil {
			return false, err
		}
		for _, c := range cards {
			if c.Archived || c.Column != colID || c.ActiveRun.IsActive(now) {
				continue
			}
			if err := s.removeCardLocked(b, c.ID); err != nil {
				return false, err
			}
			deleted++
		}
		return deleted > 0, nil
	})
	return deleted, err
}

func (s *Store) AppendEvent(ctx context.Context, cardID string, ev domain.Event) (domain.Event, error) {
	author, err := normalizeAuthor(ev.Author)
	if err != nil {
		return domain.Event{}, err
	}
	ev.Author = author
	var written domain.Event
	err = s.withMutate(ctx, func(b *domain.Board, _ time.Time) (bool, error) {
		mdPath, evPath, err := s.safeCardPaths(cardID)
		if err != nil {
			return false, err
		}
		if _, err := os.Stat(mdPath); err != nil {
			if os.IsNotExist(err) {
				return false, fmt.Errorf("%w: card %s", store.ErrNotFound, cardID)
			}
			return false, err
		}
		ev.CardID = cardID
		if strings.TrimSpace(ev.Kind) == "" {
			ev.Kind = "commented"
		}
		if written, err = appendEventFile(evPath, ev); err != nil {
			return false, err
		}
		b.UpdatedAt = written.Timestamp
		return true, nil
	})
	return written, err
}

func (s *Store) ClaimCard(ctx context.Context, cardID string, lease domain.RunLease) (domain.Card, error) {
	if strings.TrimSpace(lease.RunID) == "" || strings.TrimSpace(lease.ColumnID) == "" {
		return domain.Card{}, fmt.Errorf("%w: lease requires run_id and column_id", store.ErrInvalidInput)
	}
	var out domain.Card
	err := s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		c, err := s.readCardLocked(cardID, true)
		if err != nil {
			return false, err
		}
		if c.Column != lease.ColumnID {
			return false, fmt.Errorf("%w: card %s is in %q, not %q", store.ErrLeaseMismatch, cardID, c.Column, lease.ColumnID)
		}
		if c.ActiveRun.IsActive(now) && c.ActiveRun.RunID != lease.RunID {
			return false, fmt.Errorf("%w: card %s claimed by %s", store.ErrLeaseActive, cardID, c.ActiveRun.RunID)
		}
		if lease.ClaimedAt.IsZero() {
			lease.ClaimedAt = now
		}
		c.ActiveRun, c.Revision, c.UpdatedAt = &lease, b.Revision, now
		if err := s.writeCardAndEvent(&c, domain.Event{
			Author: domain.AuthorAgent, Kind: "claimed", Timestamp: now, ToCol: c.Column, Body: lease.RunID,
		}); err != nil {
			return false, err
		}
		c.Position = cardPosition(*b, c.Column, c.ID)
		out = c
		return true, nil
	})
	return out, err
}

func (s *Store) SetLeaseBackendRunID(ctx context.Context, cardID, leaseRunID, backendRunID string) error {
	if strings.TrimSpace(leaseRunID) == "" || strings.TrimSpace(backendRunID) == "" {
		return fmt.Errorf("%w: lease_run_id and backend_run_id are required", store.ErrInvalidInput)
	}
	return s.withLock(ctx, true, func() error {
		c, err := s.readCardLocked(cardID, false)
		if err != nil {
			return err
		}
		if c.ActiveRun == nil || c.ActiveRun.RunID != leaseRunID {
			return fmt.Errorf("%w: card %s is not claimed by %s", store.ErrLeaseMismatch, cardID, leaseRunID)
		}
		c.ActiveRun.BackendRunID = backendRunID
		_, err = s.writeCardFileLocked(c)
		return err
	})
}

func (s *Store) ReleaseClaim(ctx context.Context, cardID, runID string) (domain.Card, error) {
	var out domain.Card
	err := s.withMutate(ctx, func(b *domain.Board, now time.Time) (bool, error) {
		c, err := s.readCardLocked(cardID, true)
		if err != nil {
			return false, err
		}
		if c.ActiveRun == nil {
			c.Position = cardPosition(*b, c.Column, c.ID)
			out = c
			return false, nil
		}
		if runID != "" && c.ActiveRun.RunID != runID {
			return false, fmt.Errorf("%w: card %s claimed by %s, not %s", store.ErrLeaseMismatch, cardID, c.ActiveRun.RunID, runID)
		}
		prevRun := c.ActiveRun.RunID
		c.ActiveRun, c.Revision, c.UpdatedAt = nil, b.Revision, now
		if err := s.writeCardAndEvent(&c, domain.Event{
			Author: domain.AuthorAgent, Kind: "released", Timestamp: now, FromCol: c.Column, Body: prevRun,
		}); err != nil {
			return false, err
		}
		c.Position = cardPosition(*b, c.Column, c.ID)
		out = c
		return true, nil
	})
	return out, err
}

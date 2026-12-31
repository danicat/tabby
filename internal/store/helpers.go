// SPDX-License-Identifier: Apache-2.0

package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/danicat/tabby/internal/domain"
)

// MaxEventLineBytes is the maximum serialized JSON size for a single card event.
const MaxEventLineBytes = 4 << 20 // 4 MiB

// RandHex returns n random bytes encoded as lowercase hexadecimal.
func RandHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NormalizeAuthor validates and defaults an event/action author.
func NormalizeAuthor(a domain.Author) (domain.Author, error) {
	if a == "" {
		return domain.AuthorHuman, nil
	}
	if !domain.IsValidAuthor(a) {
		return "", fmt.Errorf("%w: invalid author %q (must be human or agent)", ErrInvalidInput, a)
	}
	return a, nil
}

// PrepareEventLine populates defaults, validates size limits, and marshals ev to JSON.
func PrepareEventLine(ev domain.Event) (domain.Event, []byte, error) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("%s-EV-%d-%s", ev.CardID, ev.Timestamp.UnixMicro(), RandHex(3))
	}
	if !domain.IsValidAuthor(ev.Author) {
		ev.Author = domain.AuthorHuman
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return domain.Event{}, nil, err
	}
	if len(line) > MaxEventLineBytes {
		return domain.Event{}, nil, fmt.Errorf("%w: event exceeds %d byte limit", ErrInvalidInput, MaxEventLineBytes)
	}
	return ev, line, nil
}

// CheckLeaseGuard returns ErrLeaseActive when c has an active run lease and override is false.
func CheckLeaseGuard(c domain.Card, override bool, now time.Time) error {
	if !override && c.ActiveRun.IsActive(now) {
		return fmt.Errorf("%w: card %s is claimed by run %s", ErrLeaseActive, c.ID, c.ActiveRun.RunID)
	}
	return nil
}

// ValidateCardEnvironment normalizes env and checks it against workspaceRoots.
func ValidateCardEnvironment(env *domain.Environment, workspaceRoots []string) (*domain.Environment, error) {
	norm, err := domain.NormalizeEnvironment(env)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if norm != nil && !domain.IsWorkspaceAllowed(norm.Path, workspaceRoots) {
		if len(workspaceRoots) == 0 {
			return nil, fmt.Errorf("%w: cannot assign environment %q because no workspace roots are configured yet; add a workspace root in Settings first", ErrInvalidInput, norm.Path)
		}
		return nil, fmt.Errorf("%w: environment path %q is outside configured workspace_roots", ErrInvalidInput, norm.Path)
	}
	return norm, nil
}

// CardPosition returns the 1-based position of cardID within col, or 0 if absent.
func CardPosition(b domain.Board, col, cardID string) int {
	if idx := slices.Index(b.ColumnOrder[col], cardID); idx >= 0 {
		return idx + 1
	}
	return 0
}

// RemoveFromOrder removes cardID from every column order slice.
func RemoveFromOrder(order map[string][]string, cardID string) {
	for col, ids := range order {
		if idx := slices.Index(ids, cardID); idx >= 0 {
			order[col] = slices.Delete(ids, idx, idx+1)
		}
	}
}

// InsertIntoOrder inserts cardID into col at 1-based pos (or appends if pos <= 0 or out of bounds).
func InsertIntoOrder(order map[string][]string, col, cardID string, pos int) {
	RemoveFromOrder(order, cardID)
	ids := order[col]
	if pos <= 0 || pos > len(ids)+1 {
		order[col] = append(ids, cardID)
		return
	}
	order[col] = slices.Insert(ids, pos-1, cardID)
}

// OrderBoardCards sorts cards by board column order and populates each card's 1-based Position.
func OrderBoardCards(b domain.Board, cards []domain.Card) {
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

// SortArchivedCards orders archived cards newest-first by ArchivedAt (falling back to UpdatedAt, then ID).
func SortArchivedCards(cards []domain.Card) {
	sort.Slice(cards, func(i, j int) bool {
		ti, tj := cards[i].UpdatedAt, cards[j].UpdatedAt
		if cards[i].ArchivedAt != nil {
			ti = *cards[i].ArchivedAt
		}
		if cards[j].ArchivedAt != nil {
			tj = *cards[j].ArchivedAt
		}
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return cards[i].ID > cards[j].ID
	})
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

// FilterCardSummaries applies CardFilter (archive mode, column, tag, query, sorting, pagination)
// to an already ordered and blocked_by-hydrated card slice.
func FilterCardSummaries(cards []domain.Card, f domain.CardFilter) []domain.CardSummary {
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
		SortArchivedCards(matched)
	}
	out := make([]domain.CardSummary, 0, len(matched))
	for _, c := range matched {
		out = append(out, c.Summary())
	}
	if f.Offset > 0 {
		if f.Offset >= len(out) {
			return []domain.CardSummary{}
		}
		out = out[f.Offset:]
	}
	if f.Limit > 0 && f.Limit < len(out) {
		out = out[:f.Limit]
	}
	return out
}

// ReorderColumnOrder validates cardIDs against inCol and updates b.ColumnOrder[colID].
func ReorderColumnOrder(b *domain.Board, colID string, inCol map[string]bool, cardIDs []string) error {
	if b.FindColumn(colID) == nil {
		return fmt.Errorf("%w: column %q not found", ErrInvalidInput, colID)
	}
	ordered := make([]string, 0, len(inCol))
	seen := make(map[string]bool, len(cardIDs))
	for _, id := range cardIDs {
		if !inCol[id] {
			return fmt.Errorf("%w: card %s not in column %q", ErrInvalidInput, id, colID)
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
	return nil
}

// NormalizeAndValidateBoard cleans fields and validates a Board before persistence.
func NormalizeAndValidateBoard(in domain.Board) (domain.Board, error) {
	for i := range in.Columns {
		if in.Columns[i].State == "" {
			in.Columns[i].State = domain.ColumnStatePlay
		}
		if wf := strings.TrimSpace(in.Columns[i].Workflow); wf != "" {
			norm, err := domain.NormalizeWorkflowName(wf)
			if err != nil {
				return domain.Board{}, fmt.Errorf("%w: column %q has %v", ErrInvalidInput, in.Columns[i].ID, err)
			}
			in.Columns[i].Workflow = norm
		} else {
			in.Columns[i].Workflow = ""
		}
	}
	in.WorkspaceRoots = domain.DedupeStrings(in.WorkspaceRoots)
	in.DefaultModel = strings.TrimSpace(in.DefaultModel)
	if err := domain.ValidateBoard(in); err != nil {
		return domain.Board{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return in, nil
}

// ApplySaveBoard checks optimistic revision and column occupancy invariants and returns the next Board state.
func ApplySaveBoard(existing, in domain.Board, cards []domain.Card, now time.Time) (domain.Board, error) {
	if in.Revision > 0 && in.Revision != existing.Revision {
		return domain.Board{}, fmt.Errorf("%w: board is at revision %d, want %d", ErrRevisionConflict, existing.Revision, in.Revision)
	}
	newCols := make(map[string]bool, len(in.Columns))
	for _, c := range in.Columns {
		newCols[c.ID] = true
	}
	for _, c := range cards {
		if c.Archived {
			continue
		}
		if !newCols[c.Column] {
			return domain.Board{}, fmt.Errorf("%w: cannot remove column %q with active card %s", ErrInvalidInput, c.Column, c.ID)
		}
	}
	order := make(map[string][]string, len(in.Columns))
	for _, c := range in.Columns {
		if ids := existing.ColumnOrder[c.ID]; len(ids) > 0 {
			order[c.ID] = ids
		}
	}
	next := in
	next.ColumnOrder = order
	next.NextCardNum = existing.NextCardNum
	next.Revision = existing.Revision + 1
	next.UpdatedAt = now
	return next, nil
}

// --- Workflows, Tags, Prompts ---

var defaultWorkflowOrder = map[string]int{
	"backlog":     0,
	"in_progress": 1,
	"qa":          2,
	"approval":    3,
	"deploy":      4,
	"done":        5,
}

// SortWorkflows sorts workflows with built-in stages first, then alphabetically.
func SortWorkflows(list []domain.Workflow) {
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

// NormalizeWorkflow validates and normalizes a Workflow before upsert.
func NormalizeWorkflow(w domain.Workflow) (domain.Workflow, error) {
	name, err := domain.NormalizeWorkflowName(w.Name)
	if err != nil {
		return domain.Workflow{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	w.Name = name
	w.Title = strings.TrimSpace(w.Title)
	w.Body = strings.TrimSpace(w.Body)
	if err := domain.ValidateWorkflow(w); err != nil {
		return domain.Workflow{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return w, nil
}

// UpsertWorkflow updates or appends w in list and sorts the result.
func UpsertWorkflow(list []domain.Workflow, w domain.Workflow, now time.Time) ([]domain.Workflow, domain.Workflow) {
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
	SortWorkflows(list)
	return list, entry
}

// RemoveWorkflow deletes clean from list and clears matching column workflow bindings on b.
func RemoveWorkflow(list []domain.Workflow, b *domain.Board, clean string) ([]domain.Workflow, error) {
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
		return nil, fmt.Errorf("%w: workflow %q", ErrNotFound, clean)
	}
	SortWorkflows(next)
	for i := range b.Columns {
		if strings.EqualFold(strings.TrimSpace(b.Columns[i].Workflow), clean) {
			b.Columns[i].Workflow = ""
		}
	}
	return next, nil
}

// SortTags sorts tags case-insensitively by name.
func SortTags(list []domain.TagDef) {
	sort.Slice(list, func(i, j int) bool {
		li, lj := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		if li != lj {
			return li < lj
		}
		return list[i].Name < list[j].Name
	})
}

// NormalizeTag validates and normalizes a TagDef before upsert.
func NormalizeTag(t domain.TagDef) (domain.TagDef, error) {
	name, err := domain.NormalizeTagName(t.Name)
	if err != nil {
		return domain.TagDef{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	color, err := domain.NormalizeHexColor(t.Color)
	if err != nil {
		return domain.TagDef{}, fmt.Errorf("%w: tag color: %v", ErrInvalidInput, err)
	}
	bg, err := domain.NormalizeHexColor(t.Background)
	if err != nil {
		return domain.TagDef{}, fmt.Errorf("%w: tag background: %v", ErrInvalidInput, err)
	}
	t.Name = name
	t.Color = color
	t.Background = bg
	t.Description = strings.TrimSpace(t.Description)
	if err := domain.ValidateTagDef(t); err != nil {
		return domain.TagDef{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return t, nil
}

// UpsertTag updates or appends t in list and sorts the result.
func UpsertTag(list []domain.TagDef, t domain.TagDef, now time.Time) ([]domain.TagDef, domain.TagDef) {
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
	SortTags(list)
	return list, entry
}

// RemoveTag deletes clean from list (case-insensitive).
func RemoveTag(list []domain.TagDef, clean string) ([]domain.TagDef, error) {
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
		return nil, fmt.Errorf("%w: tag %q", ErrNotFound, clean)
	}
	SortTags(next)
	return next, nil
}

// SortPrompts sorts prompts case-insensitively by name.
func SortPrompts(list []domain.Prompt) {
	sort.Slice(list, func(i, j int) bool {
		li, lj := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		if li != lj {
			return li < lj
		}
		return list[i].Name < list[j].Name
	})
}

// NormalizePrompt validates and normalizes a Prompt and optional previousName.
func NormalizePrompt(p domain.Prompt, previousName string) (domain.Prompt, string, error) {
	name, err := domain.NormalizePromptName(p.Name)
	if err != nil {
		return domain.Prompt{}, "", fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	p.Name = name
	p.Body = strings.TrimSpace(p.Body)
	if err := domain.ValidatePrompt(p); err != nil {
		return domain.Prompt{}, "", fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	prev := strings.TrimSpace(previousName)
	if prev != "" {
		normPrev, err := domain.NormalizePromptName(prev)
		if err != nil {
			return domain.Prompt{}, "", fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		prev = normPrev
	}
	return p, prev, nil
}

// UpsertPrompt updates, renames, or appends p in list and sorts the result.
func UpsertPrompt(list []domain.Prompt, p domain.Prompt, prev string, now time.Time) ([]domain.Prompt, domain.Prompt, error) {
	isRename := prev != "" && !strings.EqualFold(prev, p.Name)
	if isRename {
		for _, existing := range list {
			if strings.EqualFold(existing.Name, p.Name) {
				return nil, domain.Prompt{}, fmt.Errorf("%w: prompt %q already exists", ErrAlreadyExists, p.Name)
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
			return nil, domain.Prompt{}, fmt.Errorf("%w: prompt %q", ErrNotFound, prev)
		}
		list = append(list, entry)
	}
	SortPrompts(list)
	return list, entry, nil
}

// RemovePrompt deletes clean from list (case-insensitive).
func RemovePrompt(list []domain.Prompt, clean string) ([]domain.Prompt, error) {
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
		return nil, fmt.Errorf("%w: prompt %q", ErrNotFound, clean)
	}
	SortPrompts(next)
	return next, nil
}

// RemoveCardMediaEntries strips target blob IDs from c.Media and c.Events, returning
// an audit event and the number of unique attachments removed.
func RemoveCardMediaEntries(c *domain.Card, targets []string, author domain.Author, now time.Time) (domain.Event, int, error) {
	targetSet := make(map[string]struct{}, len(targets))
	for _, id := range targets {
		targetSet[id] = struct{}{}
	}
	removedBlobs := make(map[string]string)
	filterMedia := func(items []domain.MediaRef) []domain.MediaRef {
		out := make([]domain.MediaRef, 0, len(items))
		for _, m := range items {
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
			out = append(out, m)
		}
		return out
	}

	nextCardMedia := filterMedia(c.Media)
	for i := range c.Events {
		if len(c.Events[i].Media) == 0 {
			continue
		}
		if filtered := filterMedia(c.Events[i].Media); len(filtered) != len(c.Events[i].Media) {
			c.Events[i].Media = filtered
		}
	}
	if len(removedBlobs) == 0 {
		return domain.Event{}, 0, fmt.Errorf("%w: none of the specified attachments exist on card %s", ErrNotFound, c.ID)
	}
	removedNames := make([]string, 0, len(removedBlobs))
	for _, id := range targets {
		if name, ok := removedBlobs[id]; ok {
			removedNames = append(removedNames, name)
		}
	}
	auditEv, _, err := PrepareEventLine(domain.Event{
		CardID:    c.ID,
		Author:    author,
		Kind:      "media_removed",
		Timestamp: now,
		Body:      fmt.Sprintf("Removed %d attachment(s): %s", len(removedBlobs), strings.Join(removedNames, ", ")),
	})
	if err != nil {
		return domain.Event{}, 0, err
	}
	c.Media = nextCardMedia
	return auditEv, len(removedBlobs), nil
}

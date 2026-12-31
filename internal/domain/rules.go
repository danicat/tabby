// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxTagNameRunes = 64
)

var (
	workflowNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	hexColorPattern     = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	gcsBucketPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,61}[a-z0-9]$`)
)

// NormalizeWorkflowName trims and lowercases a workflow name and validates its format.
func NormalizeWorkflowName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if !workflowNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid workflow name %q (use 1 to 48 lowercase letters, digits, hyphens, or underscores)", raw)
	}
	return name, nil
}

// ValidateWorkflow validates a workflow's name and ensures its body is non-empty.
func ValidateWorkflow(w Workflow) error {
	if _, err := NormalizeWorkflowName(w.Name); err != nil {
		return err
	}
	if strings.TrimSpace(w.Body) == "" {
		return errors.New("workflow body is required")
	}
	return nil
}

// NormalizeTagName trims whitespace and validates that a tag name is non-empty,
// single-line, and free of control characters without restricting characters or emojis.
func NormalizeTagName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("tag name is required")
	}
	if utf8.RuneCountInString(name) > maxTagNameRunes {
		return "", fmt.Errorf("tag name exceeds %d characters", maxTagNameRunes)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("tag name %q cannot contain line breaks or control characters", raw)
		}
	}
	return name, nil
}

// NormalizeHexColor trims and lowercases an optional 6-digit hex color (#rrggbb).
func NormalizeHexColor(raw string) (string, error) {
	c := strings.TrimSpace(raw)
	if c == "" {
		return "", nil
	}
	if !hexColorPattern.MatchString(c) {
		return "", fmt.Errorf("invalid hex color %q (use #RRGGBB)", raw)
	}
	return strings.ToLower(c), nil
}

// ValidateTagDef validates a tag definition's name and optional hex colors.
func ValidateTagDef(t TagDef) error {
	if _, err := NormalizeTagName(t.Name); err != nil {
		return err
	}
	if _, err := NormalizeHexColor(t.Color); err != nil {
		return fmt.Errorf("tag color: %w", err)
	}
	if _, err := NormalizeHexColor(t.Background); err != nil {
		return fmt.Errorf("tag background: %w", err)
	}
	return nil
}

// NormalizePromptName trims whitespace and validates that a prompt name is non-empty,
// single-line, and free of control characters.
func NormalizePromptName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("prompt name is required")
	}
	if utf8.RuneCountInString(name) > maxTagNameRunes {
		return "", fmt.Errorf("prompt name exceeds %d characters", maxTagNameRunes)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("prompt name %q cannot contain line breaks or control characters", raw)
		}
	}
	return name, nil
}

// ValidatePrompt validates a reusable prompt's name and non-empty body.
func ValidatePrompt(p Prompt) error {
	if _, err := NormalizePromptName(p.Name); err != nil {
		return err
	}
	if strings.TrimSpace(p.Body) == "" {
		return errors.New("prompt body is required")
	}
	return nil
}

func DedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func IsSafePathSegment(id string) bool {
	if id == "" || id == "." || id == ".." || strings.Contains(id, "..") {
		return false
	}
	for _, r := range id {
		if r == '/' || r == '\\' || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func IsValidColumnID(id string) bool {
	if len(id) == 0 || len(id) > 64 || id == "all" || !IsSafePathSegment(id) {
		return false
	}
	for i, r := range id {
		alnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if (i == 0 && !alnum) || (!alnum && r != '-' && r != '_') {
			return false
		}
	}
	return true
}

func IsValidColumnMode(m ColumnMode) bool { return m == ColumnModeManual || m == ColumnModeAutomatic }
func IsValidColumnState(s ColumnState) bool {
	return s == ColumnStatePlay || s == ColumnStatePaused || s == ColumnStateStopped
}
func IsValidAuthor(a Author) bool { return a == AuthorHuman || a == AuthorAgent }

func IsValidMiniAppID(id string) bool {
	for _, def := range RegisteredMiniApps() {
		if def.ID == id {
			return true
		}
	}
	return false
}

func ValidateSettings(s Settings) error {
	switch strings.TrimSpace(s.Theme) {
	case "", "system", "light", "dark":
	default:
		return fmt.Errorf("invalid theme %q: must be system, light, or dark", s.Theme)
	}
	if s.Storage != nil {
		if _, err := NormalizeStorageConfig(*s.Storage); err != nil {
			return err
		}
	}
	if s.MiniApps != nil {
		for id := range s.MiniApps.Apps {
			if !IsValidMiniAppID(id) {
				defs := RegisteredMiniApps()
				valid := make([]string, 0, len(defs))
				for _, def := range defs {
					valid = append(valid, def.ID)
				}
				return fmt.Errorf("unknown inline mini-app %q: valid options are %s", id, strings.Join(valid, ", "))
			}
		}
	}
	return nil
}

// ValidateGCSBucket validates a Google Cloud Storage bucket name.
func ValidateGCSBucket(raw string) error {
	bucket := strings.TrimSpace(raw)
	if bucket == "" {
		return errors.New("storage bucket is required")
	}
	if bucket == "." || bucket == ".." || strings.Contains(bucket, "..") || !gcsBucketPattern.MatchString(bucket) {
		return fmt.Errorf("invalid storage bucket %q: use 3 to 63 lowercase letters, digits, hyphens, underscores, or dots (starting and ending with a letter or digit)", raw)
	}
	return nil
}

// ValidateGCSEndpoint restricts custom GCS API endpoints to official Google API
// HTTPS hosts or localhost/loopback emulator addresses to prevent SSRF.
func ValidateGCSEndpoint(raw string) error {
	endpoint := strings.TrimSpace(raw)
	if endpoint == "" {
		return nil
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("invalid storage endpoint %q: %w", raw, err)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("invalid storage endpoint %q: userinfo, query, and fragment are not allowed", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("invalid storage endpoint %q: host is required", raw)
	}
	switch scheme {
	case "https":
		if host == "storage.googleapis.com" || isValidGoogleAPISubdomain(host) {
			return nil
		}
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	case "http":
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("invalid storage endpoint %q: must be an https://*.googleapis.com URL or a localhost/loopback emulator URL", raw)
}

func isValidGoogleAPISubdomain(host string) bool {
	if !strings.HasSuffix(host, ".googleapis.com") {
		return false
	}
	sub := strings.TrimSuffix(host, ".googleapis.com")
	if sub == "" || strings.HasPrefix(sub, ".") || strings.HasSuffix(sub, ".") || strings.Contains(sub, "..") {
		return false
	}
	for _, r := range sub {
		isLower := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		if !isLower && !isDigit && r != '-' && r != '.' {
			return false
		}
	}
	return true
}

// NormalizeStorageConfig trims, normalizes, and validates a StorageConfig.
func NormalizeStorageConfig(in StorageConfig) (StorageConfig, error) {
	mode := StorageMode(strings.ToLower(strings.TrimSpace(string(in.Mode))))
	if mode == "" {
		mode = StorageModeLocal
	}
	bucket := strings.TrimSpace(in.Bucket)
	prefix := strings.Trim(strings.TrimSpace(in.Prefix), "/")
	endpoint := strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")

	if endpoint != "" {
		if err := ValidateGCSEndpoint(endpoint); err != nil {
			return StorageConfig{}, err
		}
	}

	switch mode {
	case StorageModeLocal:
		if bucket != "" {
			if err := ValidateGCSBucket(bucket); err != nil {
				return StorageConfig{}, err
			}
		}
		return StorageConfig{
			Mode:     StorageModeLocal,
			Bucket:   bucket,
			Prefix:   prefix,
			Endpoint: endpoint,
		}, nil
	case StorageModeBackup, StorageModeRemote:
		if bucket == "" {
			return StorageConfig{}, fmt.Errorf("storage bucket is required for %s mode", mode)
		}
		if err := ValidateGCSBucket(bucket); err != nil {
			return StorageConfig{}, err
		}
		if prefix == "" {
			prefix = "tabby"
		}
		return StorageConfig{
			Mode:     mode,
			Bucket:   bucket,
			Prefix:   prefix,
			Endpoint: endpoint,
		}, nil
	default:
		return StorageConfig{}, fmt.Errorf("invalid storage mode %q: must be local, backup, or remote", in.Mode)
	}
}

func ValidateColumns(cols []Column) error {
	if len(cols) == 0 {
		return errors.New("board must define at least one column")
	}
	seen := make(map[string]bool, len(cols))
	for i, c := range cols {
		if !IsValidColumnID(c.ID) {
			return fmt.Errorf("column[%d] has invalid id %q", i, c.ID)
		}
		if seen[c.ID] {
			return fmt.Errorf("duplicate column id %q", c.ID)
		}
		seen[c.ID] = true
		if strings.TrimSpace(c.Label) == "" || !IsValidColumnMode(c.Mode) || (c.State != "" && !IsValidColumnState(c.State)) || c.MaxRetries < 0 || c.MaxParallel < 0 || c.IdleTimeoutSec < 0 || c.HardTimeoutSec < 0 {
			return fmt.Errorf("column %q has invalid label, mode, state, retries, parallelism, or timeout", c.ID)
		}
		if c.IdleTimeoutSec > 0 && c.HardTimeoutSec > 0 && c.HardTimeoutSec < c.IdleTimeoutSec {
			return fmt.Errorf("column %q hard_timeout_sec (%d) cannot be less than idle_timeout_sec (%d)", c.ID, c.HardTimeoutSec, c.IdleTimeoutSec)
		}
		if strings.TrimSpace(c.Workflow) != "" {
			if _, err := NormalizeWorkflowName(c.Workflow); err != nil {
				return fmt.Errorf("column %q has %w", c.ID, err)
			}
		}
		for _, g := range c.Gates {
			if strings.TrimSpace(g.Name) == "" || strings.TrimSpace(g.Command) == "" || g.Timeout < 0 {
				return fmt.Errorf("column %q has invalid gate %q", c.ID, g.Name)
			}
		}
	}
	for _, c := range cols {
		if c.RejectTo != "" && (c.RejectTo == c.ID || !seen[c.RejectTo]) {
			return fmt.Errorf("column %q has invalid reject_to %q", c.ID, c.RejectTo)
		}
	}
	return nil
}

func ValidateBoard(b Board) error { return ValidateColumns(b.Columns) }

func ComputeBounceCounts(events []Event) map[string]int {
	var counts map[string]int
	for _, ev := range events {
		if ev.Kind == "bounces_reset" {
			counts = nil
		} else if ev.Kind == "bounced" && ev.Author == AuthorAgent && ev.FromCol != "" {
			if counts == nil {
				counts = make(map[string]int)
			}
			counts[ev.FromCol]++
		}
	}
	return counts
}

func ComputeBounces(events []Event) int {
	total := 0
	for _, n := range ComputeBounceCounts(events) {
		total += n
	}
	return total
}

func ShouldEscalate(col Column, events []Event) bool {
	return col.MaxRetries > 0 && ComputeBounceCounts(events)[col.ID] >= col.MaxRetries
}

// EscalatedRetryTarget returns the reject_to column for card c when it is
// currently escalated in an automatic column due to hitting max_retries on
// stage rejections. It fails closed for non-rejection escalations (blocked,
// approval, workspace, environment, or unknown reasons) and ignores missing or
// self-referential reject_to targets.
func EscalatedRetryTarget(board Board, c Card) *Column {
	col := board.FindColumn(c.Column)
	if col == nil || col.Mode != ColumnModeAutomatic || col.RejectTo == "" || col.RejectTo == col.ID {
		return nil
	}
	if !ShouldEscalate(*col, c.Events) {
		return nil
	}
	kind, reason, _ := CardStageStatus(c, col.ID)
	if kind != "escalated" {
		return nil
	}
	if !isRetryLimitEscalation(*col, c.Events, reason) {
		return nil
	}
	return board.FindColumn(col.RejectTo)
}

func isRetryLimitEscalation(col Column, events []Event, reason string) bool {
	seenEscalated := false
	for _, ev := range slices.Backward(events) {
		if !seenEscalated {
			if ev.Kind == "escalated" && (ev.FromCol == "" || ev.FromCol == col.ID) {
				seenEscalated = true
			}
			continue
		}
		switch ev.Kind {
		case "rejected":
			if ev.FromCol == "" || ev.FromCol == col.ID {
				return true
			}
		case "claimed", "moved", "bounced", "bounces_reset", "env_error":
			return isRetryLimitReason(reason)
		case "updated", "commented":
			if ev.Author == AuthorHuman {
				return isRetryLimitReason(reason)
			}
		}
	}
	return isRetryLimitReason(reason)
}

func isRetryLimitReason(reason string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(reason)), "retry limit")
}

// CardStageStatus returns the latest terminal stage status ("escalated" or "completed")
// for card c in colID, cleared by any subsequent move, bounces_reset, or human edit/comment.
func CardStageStatus(c Card, colID string) (kind, reason string, ts time.Time) {
	for _, ev := range slices.Backward(c.Events) {

		switch ev.Kind {
		case "moved", "bounces_reset":
			return "", "", time.Time{}
		case "updated", "commented":
			if ev.Author == AuthorHuman {
				return "", "", time.Time{}
			}
		case "escalated", "completed":
			if ev.FromCol == "" || ev.FromCol == colID {
				return ev.Kind, strings.TrimSpace(ev.Body), ev.Timestamp
			}
		}
	}
	return "", "", time.Time{}
}

// HydrateCard populates derived fields on c from its Events slice.
func HydrateCard(c *Card) {
	c.EventCount = len(c.Events)
	c.Bounces = ComputeBounces(c.Events)
	kind, _, _ := CardStageStatus(*c, c.Column)
	c.Escalated = kind == "escalated"
}

func HasTag(tags []string, target string) bool {
	want := strings.TrimSpace(target)
	if want == "" {
		return false
	}
	for _, t := range tags {
		if strings.EqualFold(strings.TrimSpace(t), want) {
			return true
		}
	}
	return false
}

// CardSkipsGitGates reports whether any tag on cardTags matches a TagDef with SkipGitGates enabled.
func CardSkipsGitGates(cardTags []string, tagDefs []TagDef) bool {
	if len(cardTags) == 0 || len(tagDefs) == 0 {
		return false
	}
	skipKeys := make(map[string]bool, len(tagDefs))
	for _, td := range tagDefs {
		if td.SkipGitGates {
			if key := strings.ToLower(strings.TrimSpace(td.Name)); key != "" {
				skipKeys[key] = true
			}
		}
	}
	if len(skipKeys) == 0 {
		return false
	}
	for _, raw := range cardTags {
		if skipKeys[strings.ToLower(strings.TrimSpace(raw))] {
			return true
		}
	}
	return false
}

// NormalizeArchiveOutcome validates an archive outcome ("completed" or "aborted").
// When omitted, cards in a marks_done column default to "completed"; others default to "aborted".
func NormalizeArchiveOutcome(raw ArchiveOutcome, marksDone bool) (ArchiveOutcome, error) {
	v := ArchiveOutcome(strings.ToLower(strings.TrimSpace(string(raw))))
	if v == "" {
		if marksDone {
			return ArchiveCompleted, nil
		}
		return ArchiveAborted, nil
	}
	if v != ArchiveCompleted && v != ArchiveAborted {
		return "", fmt.Errorf("invalid archive outcome %q: must be completed or aborted", raw)
	}
	return v, nil
}

// NormalizeCardIDs trims, uppercases, and deduplicates card ID references.
func NormalizeCardIDs(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		id := strings.ToUpper(strings.TrimSpace(raw))
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ValidateDependencies verifies that every dependency exists and introduces no cycle.
func ValidateDependencies(cardID string, deps []string, allCards map[string]Card) error {
	self := strings.ToUpper(strings.TrimSpace(cardID))
	for _, dep := range deps {
		if dep == self {
			return fmt.Errorf("card %s cannot depend on itself", self)
		}
		if _, ok := allCards[dep]; !ok {
			return fmt.Errorf("dependency card %s not found", dep)
		}
	}
	// DFS from each dependency to ensure none reaches cardID.
	visited := make(map[string]bool)
	var reachesSelf func(id string) bool
	reachesSelf = func(id string) bool {
		if id == self {
			return true
		}
		if visited[id] {
			return false
		}
		visited[id] = true
		c, ok := allCards[id]
		if !ok {
			return false
		}
		for _, next := range NormalizeCardIDs(c.DependsOn) {
			if reachesSelf(next) {
				return true
			}
		}
		return false
	}
	for _, dep := range deps {
		clear(visited)
		if reachesSelf(dep) {
			return fmt.Errorf("dependency cycle detected involving %s and %s", self, dep)
		}
	}
	return nil
}

// ComputeBlockedBy returns the subset of card.DependsOn that have not yet finished.
// A dependency is satisfied when it sits in a marks_done column or is archived as completed.
func ComputeBlockedBy(card Card, marksDone map[string]bool, allCards map[string]Card) []string {
	if len(card.DependsOn) == 0 {
		return nil
	}
	var blocked []string
	for _, depID := range NormalizeCardIDs(card.DependsOn) {
		dep, ok := allCards[depID]
		if !ok {
			// Deleted prerequisite no longer blocks.
			continue
		}
		if dep.Archived {
			if dep.ArchiveOutcome == ArchiveCompleted || (dep.ArchiveOutcome == "" && marksDone[dep.Column]) {
				continue
			}
			blocked = append(blocked, depID)
			continue
		}
		if marksDone[dep.Column] {
			continue
		}
		blocked = append(blocked, depID)
	}
	return blocked
}

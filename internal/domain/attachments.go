// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// CanonicalShowcaseFileName is the standard filename for card showcase videos.
// Re-recordings reuse this exact filename so Tabby stacks revisions into one lineage tile.
const CanonicalShowcaseFileName = "showcase.mp4"

const revisionTokenPattern = `(?:v\d+|rev\d+|qa|final|verified|fixed|updated|latest|rerun|retest|review|approval)`

var (
	trailingRevisionSuffixRe = regexp.MustCompile(`(?i)[_\-\s]+` + revisionTokenPattern + `$`)
	showcaseInfixTokenRe     = regexp.MustCompile(`(?i)^(.+)[_\-\s]+` + revisionTokenPattern + `([_\-\s]+showcase)$`)
	showcaseLeadingTokenRe   = regexp.MustCompile(`(?i)^` + revisionTokenPattern + `[_\-\s]+(showcase)$`)
)

// NormalizeAttachmentFileName strips ad-hoc version and stage suffixes
// (such as _v2, _qa, _final, _verified, _fixed) and showcase stage infixes
// (such as _qa_showcase) while preserving the base filename and extension.
func NormalizeAttachmentFileName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	ext := filepath.Ext(trimmed)
	stem := strings.TrimSuffix(trimmed, ext)
	if stem == "" {
		return trimmed
	}

	for {
		next := trailingRevisionSuffixRe.ReplaceAllString(stem, "")
		if next == stem || strings.TrimSpace(next) == "" {
			break
		}
		stem = next
	}

	for {
		if m := showcaseInfixTokenRe.FindStringSubmatch(stem); len(m) == 3 && strings.TrimSpace(m[1]) != "" {
			stem = m[1] + m[2]
			continue
		}
		if m := showcaseLeadingTokenRe.FindStringSubmatch(stem); len(m) == 2 {
			stem = m[1]
			continue
		}
		break
	}

	return stem + ext
}

// CanonicalAttachmentKey returns the lowercased canonical lineage key used to
// stack revisions of the same attachment into one group.
func CanonicalAttachmentKey(raw string) string {
	return strings.ToLower(NormalizeAttachmentFileName(raw))
}

// ResolveCanonicalAttachmentName resolves an incoming attachment filename against
// existing card attachments so updates reuse the canonical filename and stack
// cleanly into versioned lineage instead of spawning suffixed duplicates.
// When normalization occurs, it returns a concise plain-English note.
func ResolveCanonicalAttachmentName(fileName string, existing []MediaRef) (resolved string, note string) {
	trimmed := strings.TrimSpace(fileName)
	if trimmed == "" {
		return "", ""
	}
	key := CanonicalAttachmentKey(trimmed)

	// Prefer an existing exact case-insensitive match, then an existing canonical match,
	// then any existing attachment sharing the same canonical lineage key.
	var exactMatch, canonicalMatch, lineageMatch string
	for _, prev := range existing {
		prevName := strings.TrimSpace(prev.FileName)
		if prevName == "" {
			continue
		}
		if exactMatch == "" && strings.EqualFold(prevName, trimmed) {
			exactMatch = prevName
			break
		}
		if CanonicalAttachmentKey(prevName) == key {
			if canonicalMatch == "" && strings.ToLower(prevName) == key {
				canonicalMatch = prevName
			}
			if lineageMatch == "" {
				lineageMatch = prevName
			}
		}
	}

	if exactMatch != "" {
		return exactMatch, ""
	}
	if canonicalMatch != "" {
		return canonicalMatch, fmt.Sprintf("Normalized %q to existing canonical filename %q to preserve version lineage.", trimmed, canonicalMatch)
	}
	if lineageMatch != "" {
		return lineageMatch, fmt.Sprintf("Normalized %q to existing attachment %q to preserve version lineage.", trimmed, lineageMatch)
	}

	normalized := NormalizeAttachmentFileName(trimmed)
	if !strings.EqualFold(normalized, trimmed) {
		return normalized, fmt.Sprintf("Normalized %q to canonical filename %q to preserve version lineage (reuse exact filenames without _v2, _qa, _final, or _verified suffixes).", trimmed, normalized)
	}
	return trimmed, ""
}

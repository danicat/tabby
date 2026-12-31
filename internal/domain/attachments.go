// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const revisionTokenPattern = `(?:v\d+|rev\d+|qa|final|verified|fixed|updated|latest|rerun|retest|review|approval)`

var (
	trailingRevisionSuffixRe = regexp.MustCompile(`(?i)[_\-\s]+` + revisionTokenPattern + `$`)
	showcaseInfixTokenRe     = regexp.MustCompile(`(?i)^(.+)[_\-\s]+` + revisionTokenPattern + `([_\-\s]+showcase)$`)
	showcaseLeadingTokenRe   = regexp.MustCompile(`(?i)^` + revisionTokenPattern + `[_\-\s]+(showcase)$`)
)

// NormalizeAttachmentFileName strips ad-hoc version and stage suffixes
// (such as _v2, _qa, _final, _verified, _fixed) and showcase stage infixes
// (such as _qa_showcase) from showcase filenames (stems containing "showcase")
// while preserving the base filename and extension. Non-showcase filenames are
// returned unchanged so deliverables like design_review.md, bug_fixed.png, or
// api_v2.json are never silently renamed or collapsed.
func NormalizeAttachmentFileName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	ext := filepath.Ext(trimmed)
	stem := strings.TrimSuffix(trimmed, ext)
	if stem == "" || !strings.Contains(strings.ToLower(stem), "showcase") {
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
// existing card attachments so showcase updates reuse the canonical filename and
// stack cleanly into versioned lineage instead of spawning suffixed duplicates.
// Canonical matches are checked before exact matches so legacy cards with
// suffixed showcases (such as showcase_qa.mp4) normalize back to showcase.mp4.
// When normalization occurs, it returns a concise plain-English note.
func ResolveCanonicalAttachmentName(fileName string, existing []MediaRef) (resolved string, note string) {
	trimmed := strings.TrimSpace(fileName)
	if trimmed == "" {
		return "", ""
	}
	normalized := NormalizeAttachmentFileName(trimmed)
	key := strings.ToLower(normalized)

	var canonicalMatch string
	for _, prev := range existing {
		prevName := strings.TrimSpace(prev.FileName)
		if prevName == "" {
			continue
		}
		if strings.ToLower(prevName) == key {
			canonicalMatch = prevName
			break
		}
	}

	if canonicalMatch != "" {
		if strings.EqualFold(trimmed, canonicalMatch) {
			return canonicalMatch, ""
		}
		return canonicalMatch, fmt.Sprintf("Normalized %q to existing canonical filename %q to preserve version lineage.", trimmed, canonicalMatch)
	}

	if !strings.EqualFold(normalized, trimmed) {
		return normalized, fmt.Sprintf("Normalized %q to canonical filename %q to preserve version lineage (reuse exact filenames without _v2, _qa, _final, or _verified suffixes).", trimmed, normalized)
	}
	return trimmed, ""
}

/**
 * Copyright 2026 Daniela Petruzalek
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import type { Card, MediaRef } from './types';

export const CANONICAL_SHOWCASE_FILENAME = 'showcase.mp4';

export interface AttachmentGroup {
  key: string;
  fileName: string;
  latest: MediaRef;
  revisions: MediaRef[];
  allBlobIds: string[];
}

export interface OlderRevisionItem {
  ref: MediaRef;
  versionNumber: number;
  legacyName?: string;
}

const REVISION_TOKEN =
  '(?:v\\d+|rev\\d+|qa|final|verified|fixed|updated|latest|rerun|retest|review|approval)';

const TRAILING_REVISION_RE = new RegExp(`[_\\-\\s]+${REVISION_TOKEN}$`, 'i');
const SHOWCASE_INFIX_RE = new RegExp(
  `^(.+)[_\\-\\s]+${REVISION_TOKEN}([_\\-\\s]+showcase)$`,
  'i',
);
const SHOWCASE_LEADING_RE = new RegExp(`^${REVISION_TOKEN}[_\\-\\s]+(showcase)$`, 'i');

/**
 * Strips ad-hoc revision and stage suffixes (such as _v2, _qa, _final,
 * _verified, _fixed) and showcase stage infixes (such as _qa_showcase)
 * while preserving the base filename and extension.
 */
export function normalizeAttachmentFileName(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  const dotIdx = trimmed.lastIndexOf('.');
  const hasExt = dotIdx > 0;
  const ext = hasExt ? trimmed.slice(dotIdx) : '';
  let stem = hasExt ? trimmed.slice(0, dotIdx) : trimmed;
  if (!stem) return trimmed;

  for (;;) {
    const next = stem.replace(TRAILING_REVISION_RE, '');
    if (next === stem || !next.trim()) break;
    stem = next;
  }

  for (;;) {
    const infix = stem.match(SHOWCASE_INFIX_RE);
    if (infix && infix[1].trim()) {
      stem = infix[1] + infix[2];
      continue;
    }
    const leading = stem.match(SHOWCASE_LEADING_RE);
    if (leading) {
      stem = leading[1];
      continue;
    }
    break;
  }

  return stem + ext;
}

/**
 * Returns the lowercased canonical lineage key used to stack revisions
 * of the same attachment into a single UI tile.
 */
export function canonicalAttachmentKey(raw: string): string {
  return normalizeAttachmentFileName(raw).toLowerCase();
}

/**
 * Groups card attachments by canonical lineage key (newest revision first),
 * collapsing both same-name updates and legacy suffixed showcase duplicates
 * into one tile that defaults to Latest.
 */
export function groupCardAttachments(card: Card | null): AttachmentGroup[] {
  if (!card) return [];
  const ordered: MediaRef[] = [];
  const seenBlobs = new Set<string>();
  const push = (refs?: MediaRef[]) => {
    if (!refs) return;
    for (let i = refs.length - 1; i >= 0; i--) {
      const r = refs[i];
      if (!r?.blob_id || seenBlobs.has(r.blob_id)) continue;
      seenBlobs.add(r.blob_id);
      ordered.push(r);
    }
  };
  const events = card.events ?? [];
  for (let i = events.length - 1; i >= 0; i--) {
    push(events[i].media);
  }
  push(card.media);

  const byKey = new Map<string, AttachmentGroup>();
  const groups: AttachmentGroup[] = [];
  for (const ref of ordered) {
    const rawName = ref.file_name || ref.blob_id;
    const key = canonicalAttachmentKey(rawName) || rawName.trim().toLowerCase();
    const existing = byKey.get(key);
    if (!existing) {
      const displayName = ref.file_name
        ? normalizeAttachmentFileName(ref.file_name) || ref.file_name
        : ref.blob_id;
      const grp: AttachmentGroup = {
        key,
        fileName: displayName,
        latest: ref,
        revisions: [ref],
        allBlobIds: [ref.blob_id],
      };
      byKey.set(key, grp);
      groups.push(grp);
    } else {
      existing.allBlobIds.push(ref.blob_id);
      existing.revisions.push(ref);
      // Prefer an exact canonical filename if an older revision used it directly.
      if (
        ref.file_name &&
        ref.file_name.trim().toLowerCase() === key &&
        existing.fileName.trim().toLowerCase() !== key
      ) {
        existing.fileName = ref.file_name.trim();
      }
    }
  }
  return groups;
}

/**
 * Returns older revisions (excluding Latest at index 0) with 1-based version numbers.
 */
export function getOlderRevisions(group: AttachmentGroup): OlderRevisionItem[] {
  const total = group.revisions.length;
  if (total <= 1) return [];
  const canonicalLower = group.fileName.trim().toLowerCase();
  return group.revisions.slice(1).map((ref, idx) => {
    const rawName = (ref.file_name || '').trim();
    const legacyName =
      rawName && rawName.toLowerCase() !== canonicalLower ? rawName : undefined;
    return {
      ref,
      versionNumber: total - (idx + 1),
      legacyName,
    };
  });
}

/**
 * Formats a revision label for dropdown pickers (Latest first, then Rev N).
 */
export function formatRevisionLabel(
  ref: MediaRef,
  index: number,
  total: number,
  canonicalName: string,
  formatSize: (bytes: number) => string,
): string {
  const size = formatSize(ref.size_bytes);
  const rawName = (ref.file_name || '').trim();
  const suffix =
    rawName && rawName.toLowerCase() !== canonicalName.trim().toLowerCase()
      ? ` · ${rawName}`
      : '';
  if (index === 0) {
    return `Latest (${size})${suffix}`;
  }
  return `Rev ${total - index} (${size})${suffix}`;
}

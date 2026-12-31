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

import type { CardEnvironment, TagDef } from './types';

export interface GitGateStatus {
  state: 'active' | 'skipped' | 'none';
  headline: string;
  detail: string;
  bypassTags: string[];
}

function normalizeKey(name: string): string {
  return name.trim().toLowerCase();
}

/**
 * Returns the card tags whose TagDef enables `skip_git_gates`.
 */
export function findSkipGitGateTags(
  cardTags: readonly string[] | undefined,
  tagDefs: readonly TagDef[],
): string[] {
  if (!cardTags || cardTags.length === 0 || tagDefs.length === 0) return [];
  const skipByKey = new Map<string, string>();
  for (const td of tagDefs) {
    if (!td.skip_git_gates) continue;
    const key = normalizeKey(td.name);
    if (key) skipByKey.set(key, td.name.trim());
  }
  if (skipByKey.size === 0) return [];

  const seen = new Set<string>();
  const matched: string[] = [];
  for (const raw of cardTags) {
    const trimmed = raw.trim();
    const key = normalizeKey(trimmed);
    if (!key || seen.has(key)) continue;
    seen.add(key);
    const canonical = skipByKey.get(key);
    if (canonical) matched.push(canonical);
  }
  return matched;
}

function formatTagNames(names: readonly string[]): string {
  return names.join(', ');
}

/**
 * Summarizes whether automatic Git quality gates (diff, clean-tree, auto-merge)
 * will run or be skipped for a card given its environment and selected tags.
 */
export function describeGitGateStatus(
  environment: CardEnvironment | null | undefined,
  cardTags: readonly string[] | undefined,
  tagDefs: readonly TagDef[],
): GitGateStatus {
  const bypassTags = findSkipGitGateTags(cardTags, tagDefs);
  const hasEnv = Boolean(environment?.path?.trim());
  const mode = environment?.mode ?? 'worktree';

  if (hasEnv && mode === 'folder') {
    const reason =
      bypassTags.length > 0
        ? `Folder mode and ${formatTagNames(bypassTags)} skip`
        : 'Folder mode skips';
    return {
      state: 'skipped',
      headline: 'Git checks skipped',
      detail: `${reason} diff, clean-tree, and auto-merge gates. Column commands still run.`,
      bypassTags,
    };
  }

  if (hasEnv) {
    if (bypassTags.length > 0) {
      const gatesLabel =
        mode === 'worktree'
          ? 'Diff, clean-tree, and auto-merge gates'
          : 'Diff and clean-tree gates';
      return {
        state: 'skipped',
        headline: 'Git checks skipped',
        detail: `Bypassed by ${formatTagNames(bypassTags)}. ${gatesLabel} will not run; column commands still run.`,
        bypassTags,
      };
    }
    if (mode === 'worktree') {
      return {
        state: 'active',
        headline: 'Git checks active',
        detail: 'Worktree mode enforces column diff, clean-tree, and auto-merge gates.',
        bypassTags,
      };
    }
    return {
      state: 'active',
      headline: 'Git checks active',
      detail: 'Git mode enforces column diff and clean-tree gates.',
      bypassTags,
    };
  }

  if (bypassTags.length > 0) {
    return {
      state: 'skipped',
      headline: 'Git checks skipped',
      detail: `Bypassed by ${formatTagNames(bypassTags)}. Diff, clean-tree, and auto-merge gates will not run even if a Git environment is attached.`,
      bypassTags,
    };
  }

  return {
    state: 'none',
    headline: '',
    detail: '',
    bypassTags: [],
  };
}

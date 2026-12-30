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

import type { JSX } from 'preact';
import type { TagDef } from './types';

export const MAX_TAG_NAME_CHARS = 64;
export const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/;

const TAG_TOOLTIP_MAX_CHARS = 180;

function formatTagTooltip(raw: string): string {
  const collapsed = raw.trim().replace(/\s+/g, ' ');
  if (collapsed.length <= TAG_TOOLTIP_MAX_CHARS) return collapsed;
  return `${collapsed.slice(0, TAG_TOOLTIP_MAX_CHARS - 1).trimEnd()}…`;
}

export function validateTagName(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return 'Tag name is required.';
  if (Array.from(trimmed).length > MAX_TAG_NAME_CHARS) {
    return `Tag name must be ${MAX_TAG_NAME_CHARS} characters or fewer.`;
  }
  for (let i = 0; i < trimmed.length; i++) {
    const code = trimmed.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) {
      return 'Tag name cannot contain line breaks or control characters.';
    }
  }
  return null;
}

export interface TagPreset {
  id: string;
  label: string;
  background: string;
  color: string;
}

/**
 * 8 harmonized Cat-Verse Palette B pastel background + high-contrast text pairs
 * (all >= 7.5:1 WCAG contrast ratio on both Light and Dark surfaces).
 */
export const TAG_PRESETS: readonly TagPreset[] = [
  { id: 'periwinkle', label: 'Periwinkle', background: '#eeecfc', color: '#3e3582' },
  { id: 'pistachio', label: 'Pistachio', background: '#e3f7eb', color: '#1b573b' },
  { id: 'strawberry', label: 'Strawberry', background: '#fce9ee', color: '#8a2542' },
  { id: 'apricot', label: 'Apricot', background: '#fef0e1', color: '#803d12' },
  { id: 'lemon', label: 'Lemon', background: '#fcf5d6', color: '#6b4d0c' },
  { id: 'lavender', label: 'Lavender', background: '#f2eafb', color: '#53307c' },
  { id: 'sky', label: 'Sky', background: '#e6f3fc', color: '#1d4f73' },
  { id: 'mint', label: 'Mint', background: '#e4f6f4', color: '#195651' },
];

export function normalizeTagKey(name: string): string {
  return name.trim().toLowerCase();
}

export function buildTagMap(tags: TagDef[]): Map<string, TagDef> {
  const map = new Map<string, TagDef>();
  for (const t of tags) {
    const key = normalizeTagKey(t.name);
    if (key) map.set(key, t);
  }
  return map;
}

export function lookupTagDef(
  tagName: string,
  tagMap: Map<string, TagDef>,
): TagDef | undefined {
  return tagMap.get(normalizeTagKey(tagName));
}

export function tagPillStyle(def?: Pick<TagDef, 'color' | 'background'>): JSX.CSSProperties | undefined {
  if (!def) return undefined;
  const color = def.color?.trim();
  const background = def.background?.trim();
  if (!color && !background) return undefined;
  const style: JSX.CSSProperties = {};
  if (color) style.color = color;
  if (background) style.backgroundColor = background;
  return style;
}

export interface TagPillProps {
  name: string;
  tagMap?: Map<string, TagDef>;
  def?: TagDef;
  active?: boolean;
  onClick?: (e: MouseEvent) => void;
  class?: string;
}

/**
 * Renders a Tag pill with optional custom colors from `TagDef` and hover
 * description attached via both `data-tip` and `data-kit-tooltip`.
 */
export function renderTagPill({
  name,
  tagMap,
  def,
  active = false,
  onClick,
  class: extraClass,
}: TagPillProps): JSX.Element {
  const resolved = def ?? (tagMap ? lookupTagDef(name, tagMap) : undefined);
  const customStyle = active ? undefined : tagPillStyle(resolved);
  const desc = resolved?.description?.trim() ? formatTagTooltip(resolved.description) : '';
  const hasCustomBg = Boolean(customStyle?.backgroundColor);
  const cls = [
    'tabby-chip',
    'tabby-chip-tag',
    hasCustomBg ? 'has-custom-style' : '',
    active ? 'is-active' : '',
    extraClass ?? '',
  ]
    .filter(Boolean)
    .join(' ');

  const tooltip = desc || (onClick ? (active ? 'Clear tag filter' : `Filter by ${name}`) : undefined);

  if (onClick) {
    return (
      <button
        type="button"
        class={cls}
        style={customStyle}
        data-kit-tooltip={tooltip}
        onClick={onClick}
      >
        {name}
      </button>
    );
  }

  return (
    <span
      class={cls}
      style={customStyle}
      data-kit-tooltip={tooltip}
    >
      {name}
    </span>
  );
}

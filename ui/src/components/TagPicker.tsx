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
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { IconClose, IconPlus } from '../icons';
import { buildTagMap, lookupTagDef, normalizeTagKey, tagPillStyle } from '../tags';
import type { TagDef } from '../types';

interface TagPickerProps {
  value: string[];
  knownTags: string[];
  tags: TagDef[];
  disabled?: boolean;
  placeholder?: string;
  onChange: (next: string[]) => void;
}

export function TagPicker({
  value,
  knownTags,
  tags,
  disabled = false,
  placeholder = 'Type to filter or add a tag...',
  onChange,
}: TagPickerProps): JSX.Element {
  const [query, setQuery] = useState('');
  const [open, setOpen] = useState(false);
  const [activeIdx, setActiveIdx] = useState(0);
  const wrapRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  const tagMap = useMemo(() => buildTagMap(tags), [tags]);

  const selectedKeys = useMemo(
    () => new Set(value.map((t) => normalizeTagKey(t))),
    [value],
  );

  // Prefix-filtered suggestions from all known tags (excluding already selected ones).
  const suggestions = useMemo(() => {
    const q = query.trim().toLowerCase();
    const seen = new Set<string>();
    const pool: string[] = [];
    for (const def of tags) {
      const k = normalizeTagKey(def.name);
      if (k && !seen.has(k) && !selectedKeys.has(k)) {
        seen.add(k);
        pool.push(def.name);
      }
    }
    for (const t of knownTags) {
      const k = normalizeTagKey(t);
      if (k && !seen.has(k) && !selectedKeys.has(k)) {
        seen.add(k);
        pool.push(t);
      }
    }
    pool.sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()));
    if (!q) return pool.slice(0, 30);
    return pool.filter((t) => t.toLowerCase().startsWith(q)).slice(0, 30);
  }, [tags, knownTags, selectedKeys, query]);

  const trimmedQuery = query.trim();
  const queryKey = normalizeTagKey(trimmedQuery);
  const canCreateQuery =
    trimmedQuery.length > 0 &&
    !selectedKeys.has(queryKey) &&
    !suggestions.some((s) => normalizeTagKey(s) === queryKey);

  const totalOptions = suggestions.length + (canCreateQuery ? 1 : 0);

  useEffect(() => {
    setActiveIdx(0);
  }, [query, open]);

  useEffect(() => {
    if (!open) return;
    const onDocDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onDocDown);
    return () => document.removeEventListener('mousedown', onDocDown);
  }, [open]);

  const addTag = (raw: string) => {
    const clean = raw.trim();
    if (!clean) return;
    const key = normalizeTagKey(clean);
    if (selectedKeys.has(key)) {
      setQuery('');
      return;
    }
    onChange([...value, clean]);
    setQuery('');
    setActiveIdx(0);
    inputRef.current?.focus();
  };

  const removeTag = (tagToRemove: string) => {
    const key = normalizeTagKey(tagToRemove);
    onChange(value.filter((t) => normalizeTagKey(t) !== key));
  };

  const handleKeyDown = (e: KeyboardEvent) => {
    if (disabled) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (!open) {
        setOpen(true);
        return;
      }
      if (totalOptions > 0) {
        setActiveIdx((prev) => (prev + 1) % totalOptions);
      }
      return;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (open && totalOptions > 0) {
        setActiveIdx((prev) => (prev - 1 + totalOptions) % totalOptions);
      }
      return;
    }
    if (e.key === 'Enter') {
      if (open && totalOptions > 0) {
        e.preventDefault();
        if (activeIdx < suggestions.length) {
          addTag(suggestions[activeIdx]);
        } else if (canCreateQuery) {
          addTag(trimmedQuery);
        }
        return;
      }
      if (trimmedQuery) {
        e.preventDefault();
        addTag(trimmedQuery);
      }
      return;
    }
    if (e.key === 'Escape' && open) {
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
      return;
    }
    if (e.key === 'Backspace' && query === '' && value.length > 0) {
      removeTag(value[value.length - 1]);
    }
  };

  return (
    <div ref={wrapRef} class={`tabby-tag-picker${disabled ? ' is-disabled' : ''}`}>
      <div
        class="tabby-tag-picker-box"
        onClick={() => {
          if (!disabled) {
            inputRef.current?.focus();
            setOpen(true);
          }
        }}
      >
        {value.map((tag) => {
          const def = lookupTagDef(tag, tagMap);
          const customStyle = tagPillStyle(def);
          return (
            <span
              key={tag}
              class={`tabby-chip tabby-chip-tag tabby-tag-picker-pill${customStyle?.backgroundColor ? ' has-custom-style' : ''}`}
              style={customStyle}
            >
              <span>{tag}</span>
              {!disabled && (
                <button
                  type="button"
                  class="tabby-tag-picker-remove"
                  aria-label={`Remove tag ${tag}`}
                  onClick={(e) => {
                    e.stopPropagation();
                    removeTag(tag);
                  }}
                >
                  <IconClose size={10} />
                </button>
              )}
            </span>
          );
        })}

        <input
          ref={inputRef}
          type="text"
          class="tabby-tag-picker-input"
          value={query}
          disabled={disabled}
          placeholder={value.length === 0 ? placeholder : 'Add tag...'}
          aria-label="Filter or add tags"
          aria-expanded={open}
          role="combobox"
          aria-autocomplete="list"
          onFocus={() => setOpen(true)}
          onInput={(e) => {
            setQuery((e.target as HTMLInputElement).value);
            setOpen(true);
          }}
          onKeyDown={handleKeyDown}
        />
      </div>

      {open && !disabled && (totalOptions > 0 || trimmedQuery.length > 0) && (
        <div class="tabby-tag-picker-menu" role="listbox">
          {suggestions.map((tag, idx) => {
            const def = lookupTagDef(tag, tagMap);
            const customStyle = tagPillStyle(def);
            return (
              <button
                key={tag}
                type="button"
                role="option"
                aria-selected={idx === activeIdx}
                class={`tabby-tag-picker-opt${idx === activeIdx ? ' is-active' : ''}`}
                onMouseEnter={() => setActiveIdx(idx)}
                onMouseDown={(e) => {
                  e.preventDefault();
                  addTag(tag);
                }}
              >
                <span
                  class={`tabby-chip tabby-chip-tag${customStyle?.backgroundColor ? ' has-custom-style' : ''}`}
                  style={customStyle}
                >
                  {tag}
                </span>
                {def?.description && (
                  <span class="tabby-tag-picker-desc">{def.description}</span>
                )}
              </button>
            );
          })}

          {canCreateQuery && (
            <button
              type="button"
              role="option"
              aria-selected={activeIdx === suggestions.length}
              class={`tabby-tag-picker-opt tabby-tag-picker-create${activeIdx === suggestions.length ? ' is-active' : ''}`}
              onMouseEnter={() => setActiveIdx(suggestions.length)}
              onMouseDown={(e) => {
                e.preventDefault();
                addTag(trimmedQuery);
              }}
            >
              <IconPlus size={12} />
              <span>Add &ldquo;{trimmedQuery}&rdquo;</span>
            </button>
          )}

          {totalOptions === 0 && (
            <div class="tabby-tag-picker-empty">No matching tags</div>
          )}
        </div>
      )}
    </div>
  );
}

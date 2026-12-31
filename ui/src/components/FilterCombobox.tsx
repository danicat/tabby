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
import { IconClose } from '../icons';

export interface ComboboxOption {
  value: string;
  label: string;
  hint?: string;
}

interface FilterComboboxProps {
  id?: string;
  value: string;
  options: ComboboxOption[];
  placeholder: string;
  ariaLabel: string;
  emptyOptionLabel?: string;
  compact?: boolean;
  disabled?: boolean;
  active?: boolean;
  tooltip?: string;
  onChange: (next: string) => void;
}

export function FilterCombobox({
  id,
  value,
  options,
  placeholder,
  ariaLabel,
  emptyOptionLabel,
  compact = false,
  disabled = false,
  active = false,
  tooltip,
  onChange,
}: FilterComboboxProps): JSX.Element {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [activeIdx, setActiveIdx] = useState(0);
  const wrapRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  const selectedLabel = useMemo(() => {
    if (!value) return '';
    return options.find((o) => o.value === value)?.label ?? value;
  }, [options, value]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list: ComboboxOption[] = [];
    if (emptyOptionLabel && (!q || emptyOptionLabel.toLowerCase().includes(q))) {
      list.push({ value: '', label: emptyOptionLabel });
    }
    const prefix: ComboboxOption[] = [];
    const contains: ComboboxOption[] = [];
    for (const opt of options) {
      if (!q) {
        prefix.push(opt);
        continue;
      }
      const l = opt.label.toLowerCase();
      const v = opt.value.toLowerCase();
      const h = (opt.hint ?? '').toLowerCase();
      if (l.startsWith(q)) {
        prefix.push(opt);
      } else if (l.includes(q) || v.includes(q) || h.includes(q)) {
        contains.push(opt);
      }
    }
    return [...list, ...prefix, ...contains].slice(0, 50);
  }, [options, query, emptyOptionLabel]);

  useEffect(() => {
    setActiveIdx(0);
  }, [query, open]);

  useEffect(() => {
    if (!open) return;
    const onDocDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
        setQuery('');
      }
    };
    document.addEventListener('mousedown', onDocDown);
    return () => document.removeEventListener('mousedown', onDocDown);
  }, [open]);

  const selectOption = (opt: ComboboxOption) => {
    onChange(opt.value);
    setOpen(false);
    setQuery('');
  };

  const handleKeyDown = (e: KeyboardEvent) => {
    if (!open && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      e.preventDefault();
      setOpen(true);
      return;
    }
    if (!open) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (filtered.length > 0) setActiveIdx((i) => (i + 1) % filtered.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (filtered.length > 0) {
        setActiveIdx((i) => (i - 1 + filtered.length) % filtered.length);
      }
    } else if (e.key === 'Enter') {
      if (filtered[activeIdx]) {
        e.preventDefault();
        selectOption(filtered[activeIdx]);
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      setOpen(false);
      setQuery('');
      inputRef.current?.blur();
    }
  };

  const displayValue = open ? query : selectedLabel;
  const showClear = Boolean(emptyOptionLabel && value && !disabled);

  return (
    <div
      class={`tabby-combo${compact ? ' is-compact' : ''}${active ? ' is-active' : ''}`}
      ref={wrapRef}
    >
      <input
        id={id}
        ref={inputRef}
        type="text"
        role="combobox"
        aria-label={ariaLabel}
        aria-expanded={open}
        aria-autocomplete="list"
        class={compact ? 'tabby-combo-input is-compact' : 'kit-input tabby-combo-input'}
        placeholder={open ? `Filter ${placeholder.replace(/\.+$/, '').toLowerCase()}...` : placeholder}
        data-kit-tooltip={!open ? tooltip : undefined}
        value={displayValue}
        disabled={disabled}
        onClick={() => {
          if (!open) {
            setOpen(true);
            setQuery('');
          }
        }}
        onBlur={() => {
          setOpen(false);
          setQuery('');
        }}
        onInput={(e) => {
          setOpen(true);
          setQuery((e.target as HTMLInputElement).value);
        }}
        onKeyDown={handleKeyDown}
      />

      {showClear && (
        <button
          type="button"
          class="tabby-ws-clear"
          aria-label={`Clear ${ariaLabel}`}
          data-kit-tooltip={`Clear ${ariaLabel.toLowerCase()}`}
          onClick={(e) => {
            e.stopPropagation();
            onChange('');
            setOpen(false);
            setQuery('');
          }}
        >
          <IconClose size={12} />
        </button>
      )}

      {open && !disabled && (
        <div class="tabby-ws-dropdown" role="listbox" aria-label={ariaLabel}>
          {filtered.length === 0 ? (
            <div class="tabby-save-dir-empty">No matching options</div>
          ) : (
            filtered.map((opt, idx) => (
              <button
                key={opt.value || '__empty__'}
                type="button"
                role="option"
                aria-selected={opt.value === value}
                class={`tabby-ws-option${idx === activeIdx ? ' is-active' : ''}${opt.value === value ? ' is-selected' : ''}`}
                onMouseDown={(e) => {
                  e.preventDefault();
                  selectOption(opt);
                }}
              >
                <span class="tabby-ws-option-name">{opt.label}</span>
                {opt.hint && <span class="tabby-ws-option-path">{opt.hint}</span>}
              </button>
            ))
          )}
        </div>
      )}
    </div>
  );
}

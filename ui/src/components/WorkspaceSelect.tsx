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
import { IconClose, IconFolder } from '../icons';
import type { CardEnvironment, DiscoveredWorkspace, EnvMode } from '../types';

const ENV_MODES: Array<{ id: EnvMode; label: string; hint: string }> = [
  { id: 'folder', label: 'Folder', hint: 'Plain directory, no Git checks or worktrees' },
  { id: 'git', label: 'Git', hint: 'Run directly inside the Git repository (no worktree)' },
  { id: 'worktree', label: 'Worktree', hint: 'Isolated per-card Git worktree and branch' },
];

interface WorkspaceSelectProps {
  value: CardEnvironment | null;
  workspaces: DiscoveredWorkspace[];
  disabled?: boolean;
  onChange: (next: CardEnvironment | null) => void;
}

export function WorkspaceSelect({
  value,
  workspaces,
  disabled = false,
  onChange,
}: WorkspaceSelectProps): JSX.Element {
  const pathVal = value?.path ?? '';
  const modeVal: EnvMode = value?.mode ?? 'worktree';

  const [open, setOpen] = useState(false);
  const [activeIdx, setActiveIdx] = useState(0);
  const wrapRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  const suggestions = useMemo(() => {
    const q = pathVal.trim().toLowerCase();
    if (!q) return workspaces.slice(0, 25);
    const prefix: DiscoveredWorkspace[] = [];
    const contains: DiscoveredWorkspace[] = [];
    for (const ws of workspaces) {
      const nameL = ws.name.toLowerCase();
      const pathL = ws.path.toLowerCase();
      if (nameL.startsWith(q)) {
        prefix.push(ws);
      } else if (nameL.includes(q) || pathL.includes(q)) {
        contains.push(ws);
      }
    }
    return [...prefix, ...contains].slice(0, 25);
  }, [workspaces, pathVal]);

  useEffect(() => {
    setActiveIdx(0);
  }, [pathVal, open]);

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

  const pickWorkspace = (ws: DiscoveredWorkspace) => {
    onChange({ path: ws.path, mode: 'worktree' });
    setOpen(false);
  };

  const handleInput = (raw: string) => {
    if (!raw.trim()) {
      onChange(null);
      setOpen(true);
      return;
    }
    const matched = workspaces.find((w) => w.path === raw.trim());
    onChange({
      path: raw,
      mode: value?.mode ?? (matched ? 'worktree' : 'folder'),
    });
    setOpen(true);
  };

  const handleKeyDown = (e: KeyboardEvent) => {
    if (!open && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
      setOpen(true);
      return;
    }
    if (!open || suggestions.length === 0) {
      if (e.key === 'Escape') setOpen(false);
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActiveIdx((i) => (i + 1) % suggestions.length);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActiveIdx((i) => (i - 1 + suggestions.length) % suggestions.length);
    } else if (e.key === 'Enter') {
      const picked = suggestions[activeIdx];
      if (picked && picked.path !== pathVal.trim()) {
        e.preventDefault();
        pickWorkspace(picked);
      } else {
        setOpen(false);
      }
    } else if (e.key === 'Escape') {
      e.preventDefault();
      setOpen(false);
    }
  };

  return (
    <div class="tabby-ws-picker" ref={wrapRef}>
      <div class="tabby-ws-combo">
        <input
          ref={inputRef}
          type="text"
          role="combobox"
          aria-label="Environment folder"
          aria-expanded={open && suggestions.length > 0}
          aria-autocomplete="list"
          class="kit-input tabby-ws-input"
          placeholder="Type to filter repos or enter a folder path..."
          value={pathVal}
          disabled={disabled}
          onFocus={() => setOpen(true)}
          onInput={(e) => handleInput((e.target as HTMLInputElement).value)}
          onKeyDown={handleKeyDown}
        />
        {pathVal && !disabled && (
          <button
            type="button"
            class="tabby-ws-clear"
            aria-label="Clear environment"
            data-kit-tooltip="Clear environment"
            onClick={() => {
              onChange(null);
              inputRef.current?.focus();
            }}
          >
            <IconClose size={13} />
          </button>
        )}

        {open && !disabled && suggestions.length > 0 && (
          <div class="tabby-ws-dropdown" role="listbox" aria-label="Discovered repositories">
            {suggestions.map((ws, idx) => (
              <button
                key={ws.path}
                type="button"
                role="option"
                aria-selected={idx === activeIdx}
                class={`tabby-ws-option${idx === activeIdx ? ' is-active' : ''}`}
                onMouseDown={(e) => {
                  e.preventDefault();
                  pickWorkspace(ws);
                }}
              >
                <span class="tabby-ws-option-name">
                  <IconFolder size={12} />
                  <span>{ws.name}</span>
                </span>
                <span class="tabby-ws-option-path">{ws.path}</span>
              </button>
            ))}
          </div>
        )}
      </div>

      {Boolean(pathVal.trim()) && (
        <div class="tabby-env-modes" role="radiogroup" aria-label="Environment mode">
          {ENV_MODES.map((m) => (
            <button
              key={m.id}
              type="button"
              role="radio"
              aria-checked={modeVal === m.id}
              class={`tabby-env-mode-btn${modeVal === m.id ? ' is-active' : ''}`}
              data-kit-tooltip={m.hint}
              disabled={disabled}
              onClick={() => onChange({ path: pathVal, mode: m.id })}
            >
              {m.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

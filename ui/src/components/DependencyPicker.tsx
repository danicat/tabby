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
import { useMemo } from 'preact/hooks';
import { IconClose } from '../icons';
import type { CardSummary } from '../types';
import { FilterCombobox } from './FilterCombobox';

interface DependencyPickerProps {
  value: string[];
  allCards: CardSummary[];
  selfCardId?: string;
  disabled?: boolean;
  onChange: (next: string[]) => void;
}

export function DependencyPicker({
  value,
  allCards,
  selfCardId,
  disabled = false,
  onChange,
}: DependencyPickerProps): JSX.Element {
  const cardById = useMemo(() => {
    const map = new Map<string, CardSummary>();
    for (const c of allCards) map.set(c.id.toUpperCase(), c);
    return map;
  }, [allCards]);

  const selectedSet = useMemo(
    () => new Set(value.map((id) => id.toUpperCase())),
    [value],
  );

  const options = useMemo(
    () =>
      allCards
        .filter((c) => {
          const upper = c.id.toUpperCase();
          if (selfCardId && upper === selfCardId.toUpperCase()) return false;
          return !selectedSet.has(upper);
        })
        .map((c) => ({
          value: c.id,
          label: `${c.id} · ${c.title}`,
        })),
    [allCards, selfCardId, selectedSet],
  );

  const addDep = (id: string) => {
    const norm = id.trim().toUpperCase();
    if (!norm || selectedSet.has(norm)) return;
    if (selfCardId && norm === selfCardId.toUpperCase()) return;
    onChange([...value, norm]);
  };

  const removeDep = (id: string) => {
    onChange(value.filter((item) => item.toUpperCase() !== id.toUpperCase()));
  };

  return (
    <div class="tabby-dep-picker">
      {value.length > 0 && (
        <div class="tabby-dep-chips">
          {value.map((id) => {
            const match = cardById.get(id.toUpperCase());
            return (
              <span
                key={id}
                class="tabby-dep-chip"
                data-kit-tooltip={match ? `${match.id}: ${match.title}` : id}
              >
                <span class="tabby-card-id">{id}</span>
                {match && <span class="tabby-dep-chip-title">{match.title}</span>}
                <button
                  type="button"
                  class="tabby-dep-chip-rm"
                  aria-label={`Remove dependency ${id}`}
                  disabled={disabled}
                  onClick={() => removeDep(id)}
                >
                  <IconClose size={11} />
                </button>
              </span>
            );
          })}
        </div>
      )}
      <FilterCombobox
        value=""
        options={options}
        placeholder="Add prerequisite card (search by ID or title)..."
        ariaLabel="Add prerequisite card"
        disabled={disabled}
        onChange={(picked) => {
          if (picked) addDep(picked);
        }}
      />
    </div>
  );
}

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
import { IconClose, IconLock, IconPlus, IconSearch, IconUnlock } from '../icons';
import { FilterCombobox } from './FilterCombobox';

export interface WorkspaceOption {
  value: string;
  label: string;
}

interface FilterBarProps {
  searchQuery: string;
  onSearchChange: (value: string) => void;
  availableWorkspaces: WorkspaceOption[];
  selectedWorkspace: string;
  onSelectWorkspace: (workspace: string) => void;
  availableTags: string[];
  selectedTag: string;
  onSelectTag: (tag: string) => void;
  pairedOnly?: boolean;
  onTogglePairedOnly?: () => void;
  onClearFilters: () => void;
  showBoardActions?: boolean;
  boardLocked?: boolean;
  onToggleBoardLock?: () => void;
  onOpenNewCard?: () => void;
}

export function FilterBar({
  searchQuery,
  onSearchChange,
  availableWorkspaces,
  selectedWorkspace,
  onSelectWorkspace,
  availableTags,
  selectedTag,
  onSelectTag,
  pairedOnly = false,
  onTogglePairedOnly,
  onClearFilters,
  showBoardActions = false,
  boardLocked = true,
  onToggleBoardLock,
  onOpenNewCard,
}: FilterBarProps): JSX.Element {
  const hasFilters = Boolean(searchQuery.trim() || selectedWorkspace || selectedTag || pairedOnly);

  return (
    <div class="tabby-filter-bar" role="search" aria-label="Filter cards">
      <div class="tabby-filter-controls">
        <div class="tabby-search-wrap">
          <IconSearch size={14} class="tabby-search-icon" />
          <input
            type="text"
            class="tabby-search-input"
            placeholder="Search cards"
            aria-label="Search cards"
            value={searchQuery}
            onInput={(e) => onSearchChange((e.target as HTMLInputElement).value)}
          />
          {searchQuery && (
            <button
              type="button"
              class="tabby-search-clear"
              aria-label="Clear search"
              data-kit-tooltip="Clear search"
              onClick={() => onSearchChange('')}
            >
              <IconClose size={12} />
            </button>
          )}
        </div>

        <FilterCombobox
          value={selectedWorkspace}
          options={availableWorkspaces.map((ws) => ({
            value: ws.value,
            label: ws.label,
            hint: ws.value,
          }))}
          placeholder="All workspaces"
          emptyOptionLabel="All workspaces"
          ariaLabel="Filter by workspace"
          tooltip="Filter cards by workspace"
          compact
          active={Boolean(selectedWorkspace)}
          onChange={onSelectWorkspace}
        />

        <FilterCombobox
          value={selectedTag}
          options={availableTags.map((tag) => ({ value: tag, label: tag }))}
          placeholder="All tags"
          emptyOptionLabel="All tags"
          ariaLabel="Filter by tag"
          tooltip="Filter cards by tag"
          compact
          active={Boolean(selectedTag)}
          onChange={onSelectTag}
        />

        {onTogglePairedOnly && (
          <button
            type="button"
            class={`tabby-paired-filter-btn${pairedOnly ? ' is-active' : ''}`}
            aria-pressed={pairedOnly}
            data-kit-tooltip="Show paired cards only"
            onClick={onTogglePairedOnly}
          >
            <span>Paired</span>
          </button>
        )}

        {selectedTag && (
          <button
            type="button"
            class="tabby-active-tag-chip"
            aria-label={`Remove tag filter ${selectedTag}`}
            data-kit-tooltip="Clear tag filter"
            onClick={() => onSelectTag('')}
          >
            <IconClose size={11} />
            <span>{selectedTag}</span>
          </button>
        )}

        {hasFilters && (
          <button
            type="button"
            class="tabby-filter-clear-btn"
            onClick={onClearFilters}
          >
            Clear
          </button>
        )}
      </div>

      {showBoardActions && (
        <div class="tabby-board-bar-actions">
          {onToggleBoardLock && (
            <button
              type="button"
              class={`kit-btn kit-btn-ghost kit-btn-icon tabby-lock-btn${boardLocked ? ' is-locked' : ' is-unlocked'}`}
              aria-label={boardLocked ? 'Unlock board layout' : 'Lock board layout'}
              aria-pressed={!boardLocked}
              data-kit-tooltip={
                boardLocked
                  ? 'Unlock to reconfigure the board'
                  : 'Lock board layout'
              }
              onClick={onToggleBoardLock}
            >
              {boardLocked ? <IconLock size={15} /> : <IconUnlock size={15} />}
            </button>
          )}

          {onOpenNewCard && (
            <button
              type="button"
              class="kit-btn kit-btn-primary tabby-board-new-card-btn"
              data-kit-tooltip="Create a new card"
              data-kit-tooltip-kbd="N"
              onClick={onOpenNewCard}
            >
              <IconPlus size={15} />
              <span>New card</span>
            </button>
          )}
        </div>
      )}
    </div>
  );
}

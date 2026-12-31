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
import wordmarkUrl from '../assets/wordmark.png';
import {
  IconArchive,
  IconBoard,
  IconFocus,
  IconMessage,
  IconSettings,
  IconTag,
  IconWorkflows,
} from '../icons';
import type { ViewMode } from '../types';

interface HeaderProps {
  viewMode: ViewMode;
  attentionCount: number;
  showPrompts: boolean;
  onChangeView: (mode: ViewMode) => void;
  onOpenSettings: () => void;
}

export function Header({
  viewMode,
  attentionCount,
  showPrompts,
  onChangeView,
  onOpenSettings,
}: HeaderProps): JSX.Element {
  return (
    <header class="kit-zone-header tabby-header">
      <div class="kit-zone-header-title tabby-header-start">
        <img
          src={wordmarkUrl}
          alt="Tabby"
          class="tabby-header-wordmark"
          draggable={false}
        />
      </div>

      <div class="tabby-header-center">
        <div class="tabby-view-toggle" role="tablist" aria-label="Board view">
          <button
            type="button"
            role="tab"
            aria-selected={viewMode === 'board'}
            class={`tabby-seg-btn${viewMode === 'board' ? ' is-active' : ''}`}
            data-kit-tooltip="Kanban board"
            onClick={() => onChangeView('board')}
          >
            <IconBoard size={14} />
            <span>Board</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={viewMode === 'focus'}
            class={`tabby-seg-btn${viewMode === 'focus' ? ' is-active' : ''}`}
            data-kit-tooltip="Live operations and attention queue"
            onClick={() => onChangeView('focus')}
          >
            <IconFocus size={14} />
            <span>Focus</span>
            {attentionCount > 0 && (
              <span class="tabby-attention-dot" aria-label={`${attentionCount} items need attention`}>
                {attentionCount}
              </span>
            )}
          </button>
          {showPrompts && (
            <button
              type="button"
              role="tab"
              aria-selected={viewMode === 'prompts'}
              class={`tabby-seg-btn${viewMode === 'prompts' ? ' is-active' : ''}`}
              data-kit-tooltip="Reusable prompts drawer"
              onClick={() => onChangeView('prompts')}
            >
              <IconMessage size={14} />
              <span>Prompts</span>
            </button>
          )}
          <button
            type="button"
            role="tab"
            aria-selected={viewMode === 'workflows'}
            class={`tabby-seg-btn${viewMode === 'workflows' ? ' is-active' : ''}`}
            data-kit-tooltip="Reusable column workflows"
            onClick={() => onChangeView('workflows')}
          >
            <IconWorkflows size={14} />
            <span>Workflows</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={viewMode === 'tags'}
            class={`tabby-seg-btn${viewMode === 'tags' ? ' is-active' : ''}`}
            data-kit-tooltip="Tag colors and descriptions"
            onClick={() => onChangeView('tags')}
          >
            <IconTag size={14} />
            <span>Tags</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={viewMode === 'archive'}
            class={`tabby-seg-btn${viewMode === 'archive' ? ' is-active' : ''}`}
            data-kit-tooltip="Archived cards"
            onClick={() => onChangeView('archive')}
          >
            <IconArchive size={14} />
            <span>Archive</span>
          </button>
        </div>
      </div>

      <div class="kit-zone-header-actions tabby-header-end">
        <button
          type="button"
          class="kit-btn kit-btn-ghost kit-btn-icon"
          aria-label="Settings"
          data-kit-tooltip="Settings"
          data-kit-tooltip-kbd="⌘,"
          onClick={onOpenSettings}
        >
          <IconSettings size={16} />
        </button>
      </div>
    </header>
  );
}

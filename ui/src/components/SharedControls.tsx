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
import { describeGitGateStatus } from '../gitGates';
import { IconFolder, IconPause, IconPlay, IconStop } from '../icons';
import {
  cardAccentIndex,
  workspaceBasename,
  type CardEnvironment,
  type ColumnState,
  type EnvMode,
  type TagDef,
} from '../types';

/**
 * Returns the harmonized Cat-Verse Palette B accent hue index (`0`..`7`)
 * for a workspace path, or `undefined` when no workspace is assigned.
 */
export function workspaceHue(workspace?: string): number | undefined {
  return cardAccentIndex(workspace) ?? undefined;
}

export interface WorkspaceBadgeProps {
  workspace?: string;
  mode?: EnvMode;
  active?: boolean;
  onClick?: (workspace: string) => void;
  stopPropagation?: boolean;
}

/**
 * Renders a workspace pill badge with deterministic Palette B hue tinting.
 * Renders as a filter button when `onClick` is provided, or a read-only chip otherwise.
 */
export function WorkspaceBadge({
  workspace,
  mode,
  active = false,
  onClick,
  stopPropagation = false,
}: WorkspaceBadgeProps): JSX.Element | null {
  const wsBase = workspaceBasename(workspace);
  if (!wsBase || !workspace) return null;

  const hue = workspaceHue(workspace);
  const tip = mode ? `${workspace} (${mode})` : workspace;

  if (!onClick) {
    return (
      <span
        class="tabby-chip tabby-chip-workspace"
        data-card-accent={hue}
        data-kit-tooltip={tip}
      >
        <IconFolder size={11} />
        <span>{wsBase}</span>
      </span>
    );
  }

  return (
    <button
      type="button"
      class={`tabby-chip tabby-chip-workspace${active ? ' is-active' : ''}`}
      data-card-accent={hue}
      data-kit-tooltip={active ? 'Clear workspace filter' : tip}
      onClick={(e) => {
        if (stopPropagation) e.stopPropagation();
        onClick(workspace);
      }}
    >
      <IconFolder size={11} />
      <span>{wsBase}</span>
    </button>
  );
}

export interface ColumnStateControlsProps {
  columnId: string;
  columnLabel: string;
  state: ColumnState;
  iconSize?: number;
  onSetState: (columnId: string, state: ColumnState) => void;
}

/**
 * Shared Play / Pause / Stop pill cluster for automatic pipeline columns.
 */
export function ColumnStateControls({
  columnId,
  columnLabel,
  state,
  iconSize = 11,
  onSetState,
}: ColumnStateControlsProps): JSX.Element {
  return (
    <div
      class="tabby-col-state-group"
      role="group"
      aria-label={`${columnLabel} automation state`}
    >
      <button
        type="button"
        class={`tabby-state-btn${state === 'play' ? ' is-active is-play' : ''}`}
        aria-label={`Play ${columnLabel}`}
        aria-pressed={state === 'play'}
        data-kit-tooltip="Play: run cards automatically"
        onClick={() => onSetState(columnId, 'play')}
      >
        <IconPlay size={iconSize} />
      </button>
      <button
        type="button"
        class={`tabby-state-btn${state === 'paused' ? ' is-active is-paused' : ''}`}
        aria-label={`Pause ${columnLabel}`}
        aria-pressed={state === 'paused'}
        data-kit-tooltip="Pause: finish active run, then wait"
        onClick={() => onSetState(columnId, 'paused')}
      >
        <IconPause size={iconSize} />
      </button>
      <button
        type="button"
        class={`tabby-state-btn${state === 'stopped' ? ' is-active is-stopped' : ''}`}
        aria-label={`Stop ${columnLabel}`}
        aria-pressed={state === 'stopped'}
        data-kit-tooltip="Stop: cancel active run immediately"
        onClick={() => onSetState(columnId, 'stopped')}
      >
        <IconStop size={iconSize} />
      </button>
    </div>
  );
}

export interface GitGateStatusNoticeProps {
  environment: CardEnvironment | null | undefined;
  selectedTags: readonly string[] | undefined;
  tags: readonly TagDef[];
}

/**
 * Displays whether automatic Git diff, clean-tree, and auto-merge gates will
 * run or be skipped for the card currently being created or edited.
 */
export function GitGateStatusNotice({
  environment,
  selectedTags,
  tags,
}: GitGateStatusNoticeProps): JSX.Element | null {
  const status = describeGitGateStatus(environment, selectedTags, tags);
  if (status.state === 'none') return null;

  return (
    <div
      class={`tabby-git-gate-status is-${status.state}`}
      role="status"
      aria-live="polite"
    >
      <span class="tabby-git-gate-status-badge">{status.headline}</span>
      <span class="tabby-git-gate-status-detail">{status.detail}</span>
    </div>
  );
}

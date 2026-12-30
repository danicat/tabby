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
import { IconLock, IconSettings } from '../../icons';
import type { Column, ColumnState } from '../../types';
import { ColumnStateControls } from '../SharedControls';

interface PipelineFlowProps {
  columns: Column[];
  cardCountByCol: Map<string, number>;
  activeRunsByCol: Map<string, number>;
  activeStageFilter: string | null;
  onToggleStage: (columnId: string) => void;
  onSetColumnState: (columnId: string, state: ColumnState) => void;
  onOpenColumnSettings: (columnId: string) => void;
}

export function PipelineFlow({
  columns,
  cardCountByCol,
  activeRunsByCol,
  activeStageFilter,
  onToggleStage,
  onSetColumnState,
  onOpenColumnSettings,
}: PipelineFlowProps): JSX.Element {
  return (
    <section class="tabby-flow-section" aria-label="Live pipeline flow">
      <div class="tabby-section-head">
        <h2 class="tabby-section-title">Live Pipeline Flow</h2>
        <span class="tabby-section-subtitle">
          Select a stage to filter cards below
        </span>
      </div>

      <div class="tabby-flow-strip" role="list">
        {columns.map((col, idx) => {
          const count = cardCountByCol.get(col.id) ?? 0;
          const runningCount = activeRunsByCol.get(col.id) ?? 0;
          const colState: ColumnState = col.state || 'play';
          const isSelected = activeStageFilter === col.id;
          const nextCol = columns[idx + 1];
          const nextRunningCount = nextCol ? (activeRunsByCol.get(nextCol.id) ?? 0) : 0;
          const connectorActive = runningCount > 0 || nextRunningCount > 0;

          return (
            <div key={col.id} class="tabby-flow-item" role="listitem">
              <div
                data-col-hue={idx % 6}
                class={`tabby-flow-stage${isSelected ? ' is-selected' : ''}${runningCount > 0 ? ' is-running' : ''}${col.mode === 'automatic' && colState === 'paused' ? ' is-paused' : ''}${col.mode === 'automatic' && colState === 'stopped' ? ' is-stopped' : ''}`}
                role="button"
                tabIndex={0}
                aria-pressed={isSelected}
                onClick={() => onToggleStage(col.id)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    onToggleStage(col.id);
                  }
                }}
              >
                <div class="tabby-flow-stage-top">
                  <div class="tabby-flow-stage-title-group">
                    <span class="tabby-flow-stage-label">{col.label}</span>
                    <span class="tabby-col-count">{count}</span>
                  </div>
                  <button
                    type="button"
                    class="tabby-col-gear-btn tabby-flow-gear-btn"
                    aria-label={`Configure ${col.label}`}
                    data-kit-tooltip={`Configure ${col.label}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onOpenColumnSettings(col.id);
                    }}
                    onKeyDown={(e) => e.stopPropagation()}
                  >
                    <IconSettings size={13} />
                  </button>
                </div>

                <div class="tabby-flow-stage-status">
                  {runningCount > 0 ? (
                    <span class="tabby-flow-live-badge">
                      <span class="tabby-flow-live-dot" aria-hidden="true" />
                      <span>{runningCount} running</span>
                    </span>
                  ) : col.mode === 'automatic' && colState === 'paused' ? (
                    <span class="tabby-flow-state-badge is-paused">Paused</span>
                  ) : col.mode === 'automatic' && colState === 'stopped' ? (
                    <span class="tabby-flow-state-badge is-stopped">Stopped</span>
                  ) : (
                    <span class="tabby-flow-mode-label">
                      {col.mode === 'automatic' ? 'Auto' : col.marks_done ? 'Done' : 'Manual'}
                    </span>
                  )}

                  {col.requires_approval && (
                    <span
                      class="tabby-col-gate-icon"
                      data-kit-tooltip="Agent moves require human approval"
                    >
                      <IconLock size={12} />
                    </span>
                  )}
                </div>

                {col.mode === 'automatic' && (
                  <div
                    class="tabby-flow-controls"
                    onClick={(e) => e.stopPropagation()}
                    onKeyDown={(e) => e.stopPropagation()}
                  >
                    <ColumnStateControls
                      columnId={col.id}
                      columnLabel={col.label}
                      state={colState}
                      iconSize={10}
                      onSetState={onSetColumnState}
                    />
                  </div>
                )}
              </div>

              {nextCol && (
                <div
                  class={`tabby-flow-connector${connectorActive ? ' is-active' : ''}`}
                  aria-hidden="true"
                >
                  <svg viewBox="0 0 28 16" width="28" height="16" fill="none">
                    <line
                      x1="2"
                      y1="8"
                      x2="22"
                      y2="8"
                      class="tabby-flow-line"
                      stroke="currentColor"
                      stroke-width="1.75"
                      stroke-linecap="round"
                    />
                    <polyline
                      points="17 3.5 22.5 8 17 12.5"
                      stroke="currentColor"
                      stroke-width="1.75"
                      stroke-linecap="round"
                      stroke-linejoin="round"
                    />
                    {connectorActive && (
                      <circle cx="8" cy="8" r="2.5" class="tabby-flow-pulse-dot" />
                    )}
                  </svg>
                </div>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
}

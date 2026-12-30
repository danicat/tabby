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
import { useEffect, useState } from 'preact/hooks';
import { IconActivity, IconClock, IconStop, IconTerminal } from '../../icons';
import type { CardSummary, Column, LiveRun, QueryRunsPayload } from '../../types';
import { RunInspector, type RunInspectorTab } from '../RunInspector';
import { WorkspaceBadge } from '../SharedControls';

const STALE_HEARTBEAT_SEC = 90;

interface ActiveRunsPanelProps {
  liveRuns: LiveRun[];
  cardById: Map<string, CardSummary>;
  colById: Map<string, { col: Column; idx: number }>;
  preAutoStage: Column | null;
  preAutoWaitingCount: number;
  selectedWorkspace: string;
  busyKey: string | null;
  onAction: (key: string, fn: () => Promise<void>) => Promise<void>;
  onSelectCard: (cardId: string) => void;
  onWorkspaceClick: (workspace: string) => void;
  onCancelRun: (cardId: string) => Promise<void>;
  onFetchRunDetail: (cardId: string, runId?: string) => Promise<QueryRunsPayload>;
}

function formatElapsed(startedAt: string, nowMs: number): string {
  const start = Date.parse(startedAt);
  if (Number.isNaN(start)) return '00s';
  const totalSec = Math.max(0, Math.floor((nowMs - start) / 1000));
  const hrs = Math.floor(totalSec / 3600);
  const mins = Math.floor((totalSec % 3600) / 60);
  const secs = totalSec % 60;
  if (hrs > 0) {
    return `${hrs}h ${String(mins).padStart(2, '0')}m`;
  }
  if (mins > 0) {
    return `${String(mins).padStart(2, '0')}m ${String(secs).padStart(2, '0')}s`;
  }
  return `${secs}s`;
}

function heartbeatAgeSeconds(lastActivityAt: string, nowMs: number): number {
  const ts = Date.parse(lastActivityAt);
  if (Number.isNaN(ts)) return 0;
  return Math.max(0, Math.floor((nowMs - ts) / 1000));
}

function formatAge(ageSec: number): string {
  if (ageSec < 60) return `${ageSec}s ago`;
  const mins = Math.floor(ageSec / 60);
  const rem = ageSec % 60;
  if (mins < 60) return rem > 0 ? `${mins}m ${rem}s ago` : `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  return `${hrs}h ${mins % 60}m ago`;
}

function formatRunActivity(raw?: string): string {
  const cleaned = (raw ?? '').replace(/\s+/g, ' ').trim();
  if (!cleaned) return 'Working on automated stage';
  const trimmed = cleaned.replace(/^\[[a-z_ -]+\]\s*/i, '');
  if (trimmed.length <= 140) return trimmed;
  return `${trimmed.slice(0, 137).trimEnd()}...`;
}

export function ActiveRunsPanel({
  liveRuns,
  cardById,
  colById,
  preAutoStage,
  preAutoWaitingCount,
  selectedWorkspace,
  busyKey,
  onAction,
  onSelectCard,
  onWorkspaceClick,
  onCancelRun,
  onFetchRunDetail,
}: ActiveRunsPanelProps): JSX.Element {
  const [nowMs, setNowMs] = useState(() => Date.now());
  useEffect(() => {
    if (liveRuns.length === 0) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [liveRuns.length]);

  const [openTabs, setOpenTabs] = useState<Record<string, RunInspectorTab>>({});

  const toggleDetails = (runId: string) => {
    setOpenTabs((prev) => {
      const next = { ...prev };
      if (next[runId]) {
        delete next[runId];
      } else {
        next[runId] = 'conversation';
      }
      return next;
    });
  };

  return (
    <section class="tabby-ops-panel" aria-label="Active runs">
      <div class="tabby-section-head">
        <h2 class="tabby-section-title">Active Runs</h2>
        <span class="tabby-section-subtitle">
          {liveRuns.length === 0
            ? 'Idle'
            : `${liveRuns.length} ${liveRuns.length === 1 ? 'agent' : 'agents'} running`}
        </span>
      </div>

      {liveRuns.length === 0 ? (
        <div class="tabby-ops-empty">
          <span class="tabby-ops-empty-icon" aria-hidden="true">
            <IconActivity size={18} />
          </span>
          <p class="tabby-ops-empty-title">No agents running right now.</p>
          <p class="tabby-ops-empty-detail">
            Move a card into an automatic column to start a run.
          </p>
          {preAutoStage && (
            <div class="tabby-ops-waiting-pill">
              {preAutoWaitingCount === 0
                ? `No cards waiting in ${preAutoStage.label}`
                : `${preAutoWaitingCount} ${preAutoWaitingCount === 1 ? 'card' : 'cards'} waiting in ${preAutoStage.label}`}
            </div>
          )}
        </div>
      ) : (
        <div class="tabby-runs-list">
          {liveRuns.map((run) => {
            const card = cardById.get(run.card_id);
            const stageInfo = colById.get(run.column_id);
            const stageLabel = stageInfo?.col.label ?? run.column_id;
            const stageHue = stageInfo ? stageInfo.idx % 6 : 0;
            const elapsed = formatElapsed(run.started_at, nowMs);
            const hbAge = heartbeatAgeSeconds(run.last_activity_at || run.started_at, nowMs);
            const isStale = hbAge >= STALE_HEARTBEAT_SEC;
            const activeTab = openTabs[run.run_id];
            const cancelKey = `cancel:${run.run_id}`;
            const cancelling = busyKey === cancelKey;

            return (
              <article key={run.run_id} class="tabby-run-card">
                <div class="tabby-run-card-top">
                  <div class="tabby-run-card-ids">
                    <span class="tabby-flow-live-dot" aria-hidden="true" />
                    <button
                      type="button"
                      class="tabby-link-btn tabby-card-id"
                      onClick={() => onSelectCard(run.card_id)}
                    >
                      {run.card_id}
                    </button>
                    <span class="tabby-stage-pill" data-col-hue={stageHue}>
                      {stageLabel}
                    </span>
                    <WorkspaceBadge
                      workspace={card?.environment?.path}
                      mode={card?.environment?.mode}
                      active={Boolean(card?.environment?.path) && selectedWorkspace === card?.environment?.path}
                      onClick={onWorkspaceClick}
                    />
                  </div>
                </div>

                <h3 class="tabby-run-card-title">
                  {card?.title ?? `Card ${run.card_id}`}
                </h3>

                <div class="tabby-run-metrics">
                  <span class="tabby-run-metric">
                    <IconClock size={12} />
                    <span>Elapsed</span>
                    <strong>{elapsed}</strong>
                  </span>
                  <span class={`tabby-run-metric${isStale ? ' is-stale' : ''}`}>
                    <IconActivity size={12} />
                    <span>Heartbeat</span>
                    <strong>{formatAge(hbAge)}</strong>
                  </span>
                </div>

                <div class="tabby-run-activity">
                  {formatRunActivity(run.last_message)}
                </div>

                <div class="tabby-run-card-actions">
                  <button
                    type="button"
                    aria-expanded={Boolean(activeTab)}
                    class={`kit-btn tabby-sm-btn${activeTab ? ' is-active' : ''}`}
                    onClick={() => toggleDetails(run.run_id)}
                  >
                    <IconTerminal size={13} />
                    <span>Details</span>
                  </button>
                  <button
                    type="button"
                    class="kit-btn kit-btn-ghost tabby-sm-btn"
                    onClick={() => onSelectCard(run.card_id)}
                  >
                    Open card
                  </button>
                  <button
                    type="button"
                    class="kit-btn kit-btn-danger tabby-sm-btn tabby-run-cancel-btn"
                    disabled={cancelling}
                    onClick={() =>
                      void onAction(cancelKey, () => onCancelRun(run.card_id))
                    }
                  >
                    <IconStop size={11} />
                    <span>{cancelling ? 'Cancelling...' : 'Cancel run'}</span>
                  </button>
                </div>

                {activeTab && (
                  <RunInspector
                    cardId={run.card_id}
                    runId={run.run_id}
                    live
                    activeTab={activeTab}
                    onChangeTab={(nextTab) =>
                      setOpenTabs((prev) => ({ ...prev, [run.run_id]: nextTab }))
                    }
                    onFetchDetail={onFetchRunDetail}
                  />
                )}
              </article>
            );
          })}
        </div>
      )}
    </section>
  );
}

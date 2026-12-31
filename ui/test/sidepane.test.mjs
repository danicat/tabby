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

import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const helperSrc = fs.readFileSync(path.resolve(__dirname, '../src/sidePaneHelpers.ts'), 'utf8');
const transpiled = ts.transpileModule(helperSrc, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
}).outputText;

const modURL = `data:text/javascript;base64,${Buffer.from(transpiled, 'utf8').toString('base64')}`;
const {
  resolveLayoutMode,
  getCardRunState,
  getRecentSidePaneComments,
  getSidePaneHighlights,
  resolveDefaultSidePaneTab,
  orderSidePaneAttachments,
} = await import(modURL);

test('resolveLayoutMode defaults to full board when host lacks chat capabilities', () => {
  assert.equal(
    resolveLayoutMode({ canPairWithChat: false, isCompactViewport: true, override: 'auto' }),
    'full',
  );
  assert.equal(
    resolveLayoutMode({ canPairWithChat: false, isCompactViewport: true, override: 'sidepane' }),
    'full',
  );
});

test('resolveLayoutMode follows viewport in auto mode and honors explicit toggle overrides', () => {
  assert.equal(
    resolveLayoutMode({ canPairWithChat: true, isCompactViewport: true, override: 'auto' }),
    'sidepane',
  );
  assert.equal(
    resolveLayoutMode({ canPairWithChat: true, isCompactViewport: false, override: 'auto' }),
    'full',
  );
  assert.equal(
    resolveLayoutMode({ canPairWithChat: true, isCompactViewport: true, override: 'full' }),
    'full',
  );
  assert.equal(
    resolveLayoutMode({ canPairWithChat: true, isCompactViewport: false, override: 'sidepane' }),
    'sidepane',
  );
});

test('getCardRunState detects live runs and active_run leases with cleaned status text', () => {
  const liveMap = new Map([
    [
      'T-0100',
      {
        run_id: 'run-1',
        card_id: 'T-0100',
        column_id: 'in-progress',
        started_at: '2026-12-31T12:00:00Z',
        last_activity_at: '2026-12-31T12:01:00Z',
        last_message: '[tool_call] Running unit tests\nfor side pane',
      },
    ],
  ]);

  const liveState = getCardRunState(
    { id: 'T-0100', column: 'ready', active_run: null },
    liveMap,
  );
  assert.equal(liveState.isRunning, true);
  assert.equal(liveState.columnId, 'in-progress');
  assert.equal(liveState.statusText, 'Running unit tests for side pane');

  const leaseState = getCardRunState(
    {
      id: 'T-0101',
      column: 'review',
      active_run: {
        run_id: 'run-2',
        column_id: 'review',
        backend: 'local',
        claimed_at: '2026-12-31T12:00:00Z',
        expires_at: '2026-12-31T12:10:00Z',
      },
    },
    liveMap,
  );
  assert.equal(leaseState.isRunning, true);
  assert.equal(leaseState.columnId, 'review');
  assert.equal(leaseState.statusText, 'Running automated stage...');

  const idleState = getCardRunState(
    { id: 'T-0102', column: 'backlog', active_run: null },
    liveMap,
  );
  assert.equal(idleState.isRunning, false);
});

test('getRecentSidePaneComments returns newest comments and noted moves first', () => {
  const events = [
    { id: 'e1', card_id: 'T-1', author: 'human', kind: 'created', timestamp: '2026-12-31T10:00:00Z' },
    { id: 'e2', card_id: 'T-1', author: 'human', kind: 'moved', timestamp: '2026-12-31T10:01:00Z' },
    { id: 'e3', card_id: 'T-1', author: 'human', kind: 'commented', body: 'First note', timestamp: '2026-12-31T10:02:00Z' },
    { id: 'e4', card_id: 'T-1', author: 'human', kind: 'moved', body: 'Ready for review', timestamp: '2026-12-31T10:03:00Z' },
    { id: 'e5', card_id: 'T-1', author: 'agent', kind: 'completed', body: 'All checks green', timestamp: '2026-12-31T10:04:00Z' },
  ];

  const recent = getRecentSidePaneComments(events, 2);
  assert.deepEqual(
    recent.map((e) => e.id),
    ['e5', 'e4'],
  );

  const all = getRecentSidePaneComments(events);
  assert.deepEqual(
    all.map((e) => e.id),
    ['e5', 'e4', 'e3'],
  );
});

test('getSidePaneHighlights keeps high-signal outcomes and omits noisy lifecycle churn', () => {
  const events = [
    { id: 'e1', card_id: 'T-1', author: 'agent', kind: 'created', timestamp: '2026-12-31T10:00:00Z' },
    { id: 'e2', card_id: 'T-1', author: 'agent', kind: 'claimed', timestamp: '2026-12-31T10:01:00Z' },
    { id: 'e3', card_id: 'T-1', author: 'agent', kind: 'released', timestamp: '2026-12-31T10:02:00Z' },
    { id: 'e4', card_id: 'T-1', author: 'human', kind: 'updated', timestamp: '2026-12-31T10:03:00Z' },
    { id: 'e5', card_id: 'T-1', author: 'human', kind: 'moved', timestamp: '2026-12-31T10:04:00Z' },
    { id: 'e6', card_id: 'T-1', author: 'human', kind: 'commented', body: 'Check dark mode', timestamp: '2026-12-31T10:05:00Z' },
    { id: 'e7', card_id: 'T-1', author: 'agent', kind: 'bounced', body: 'Contrast too low', timestamp: '2026-12-31T10:06:00Z' },
    { id: 'e8', card_id: 'T-1', author: 'agent', kind: 'completed', body: 'QA passed', timestamp: '2026-12-31T10:07:00Z' },
    { id: 'e9', card_id: 'T-1', author: 'agent', kind: 'escalated', body: 'Needs sign-off', timestamp: '2026-12-31T10:08:00Z' },
  ];

  const highlights = getSidePaneHighlights(events);
  assert.deepEqual(
    highlights.map((e) => e.id),
    ['e9', 'e8', 'e7', 'e6'],
  );
});

test('resolveDefaultSidePaneTab prioritizes attachments, then attention highlights, then spec', () => {
  assert.equal(
    resolveDefaultSidePaneTab({ attachmentCount: 2, highlightCount: 3, needsAttention: true }),
    'attachments',
  );
  assert.equal(
    resolveDefaultSidePaneTab({ attachmentCount: 0, highlightCount: 1, needsAttention: true }),
    'highlights',
  );
  assert.equal(
    resolveDefaultSidePaneTab({ attachmentCount: 0, highlightCount: 4, needsAttention: false }),
    'spec',
  );
  assert.equal(
    resolveDefaultSidePaneTab({ attachmentCount: 0, highlightCount: 0, needsAttention: true }),
    'spec',
  );
});

test('orderSidePaneAttachments places videos and images ahead of audio and file rows', () => {
  const groups = [
    { key: 'notes', latest: { kind: 'file', mime_type: 'text/markdown' } },
    { key: 'shot-2', latest: { kind: 'image', mime_type: 'image/png' } },
    { key: 'clip', latest: { kind: 'video', mime_type: 'video/mp4' } },
    { key: 'voice', latest: { kind: 'audio', mime_type: 'audio/mpeg' } },
    { key: 'shot-1', latest: { kind: 'image', mime_type: 'image/png' } },
  ];

  const ordered = orderSidePaneAttachments(groups);
  assert.deepEqual(
    ordered.map((g) => g.key),
    ['clip', 'shot-2', 'shot-1', 'voice', 'notes'],
  );
});

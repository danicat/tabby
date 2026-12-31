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
const reviewSrc = fs.readFileSync(path.resolve(__dirname, '../src/reviewEnvelope.ts'), 'utf8');
const transpiled = ts.transpileModule(reviewSrc, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
}).outputText;

const modURL = `data:text/javascript;base64,${Buffer.from(transpiled, 'utf8').toString('base64')}`;
const {
  buildInitialDecisions,
  computeReviewDecisions,
  buildReviewEnvelope,
  formatReviewReceipt,
} = await import(modURL);

const sampleCards = [
  { id: 'T-0101', title: 'Add review widget', column: 'approval', column_label: 'Approval', attention_kind: 'approval' },
  { id: 'T-0102', title: 'Fix retry loop', column: 'qa', column_label: 'QA', attention_kind: 'escalated' },
  { id: 'T-0103', title: 'Migrate auth flow', column: 'approval', column_label: 'Approval', attention_kind: 'approval' },
  { id: 'T-0104', title: 'Leave on hold', column: 'approval', column_label: 'Approval', attention_kind: 'approval' },
];

test('buildInitialDecisions defaults every card to hold', () => {
  const initial = buildInitialDecisions(sampleCards);
  assert.deepEqual(initial, {
    'T-0101': 'hold',
    'T-0102': 'hold',
    'T-0103': 'hold',
    'T-0104': 'hold',
  });
});

test('computeReviewDecisions flags rejected cards missing a reason', () => {
  const summary = computeReviewDecisions(
    sampleCards,
    {
      'T-0101': 'approve',
      'T-0102': 'reject',
      'T-0103': 'discuss',
      'T-0104': 'hold',
    },
    {
      'T-0102': '   ',
    },
  );
  assert.equal(summary.approved.length, 1);
  assert.equal(summary.rejected.length, 1);
  assert.equal(summary.discussed.length, 1);
  assert.equal(summary.held.length, 1);
  assert.equal(summary.totalDecided, 3);
  assert.deepEqual(summary.missingRejectReasonIds, ['T-0102']);
});

test('buildReviewEnvelope formats Approve, Reject with reason, Discuss, and Note cleanly while omitting Hold', () => {
  const decisions = {
    'T-0101': 'approve',
    'T-0102': 'reject',
    'T-0103': 'discuss',
    'T-0104': 'hold',
  };
  const reasons = {
    'T-0102': 'Missing timeout test\nfor worker shutdown',
  };
  const envelope = buildReviewEnvelope(sampleCards, decisions, reasons, 'Ship T-0101 first.');
  assert.equal(
    envelope,
    [
      '[Tabby · Review]',
      'Approve (1):',
      '- T-0101: Add review widget',
      'Reject (1):',
      '- T-0102: Fix retry loop — Reason: Missing timeout test for worker shutdown',
      'Discuss (1):',
      '- T-0103: Migrate auth flow',
      'Note: Ship T-0101 first.',
    ].join('\n'),
  );
  assert.ok(!envelope.includes('T-0104'), 'held cards must not appear in envelope');
});

test('formatReviewReceipt summarizes decisions and falls back to note-only receipt', () => {
  const decided = computeReviewDecisions(
    sampleCards,
    { 'T-0101': 'approve', 'T-0102': 'reject', 'T-0103': 'discuss', 'T-0104': 'hold' },
    { 'T-0102': 'Needs tests' },
  );
  assert.equal(
    formatReviewReceipt(decided),
    'Decisions sent · 1 Approved · 1 Rejected · 1 Discuss',
  );

  const none = computeReviewDecisions(sampleCards, buildInitialDecisions(sampleCards), {});
  assert.equal(formatReviewReceipt(none), 'Review note sent to chat');
});

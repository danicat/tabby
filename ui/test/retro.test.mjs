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
const retroSrc = fs.readFileSync(path.resolve(__dirname, '../src/retro.ts'), 'utf8');
const transpiled = ts.transpileModule(retroSrc, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
}).outputText;

const modURL = `data:text/javascript;base64,${Buffer.from(transpiled, 'utf8').toString('base64')}`;
const {
  groupRetroDecisions,
  buildRetroEnvelope,
  buildRetroReceipt,
  signalBadges,
} = await import(modURL);

const sampleProposals = [
  {
    id: 'P-1',
    title: 'Require screenshot proof for UI cards',
    target: 'Workflow: qa',
    evidence_card_ids: ['T-0101', 'T-0104'],
    summary: 'Reject UI cards passing QA with 0 media attachments.',
  },
  {
    id: 'P-2',
    title: 'Raise Execute idle timeout to 600s',
    target: 'Column: in_progress',
    evidence_card_ids: ['T-0102'],
    summary: 'Avoid false timeouts on cold installs.',
  },
  {
    id: 'P-3',
    title: 'Add archive search shortcut',
    target: 'Backlog card',
  },
];

test('groupRetroDecisions defaults unselected proposals out of all buckets', () => {
  const grouped = groupRetroDecisions(sampleProposals, {});
  assert.equal(grouped.decidedCount, 0);
  assert.deepEqual(grouped.apply, []);
  assert.deepEqual(grouped.discuss, []);
  assert.deepEqual(grouped.skip, []);
});

test('buildRetroEnvelope emits one structured [Tabby · Retro] envelope', () => {
  const decisions = {
    'P-1': 'apply',
    'P-2': 'discuss',
    'P-3': 'skip',
  };
  const envelope = buildRetroEnvelope(sampleProposals, decisions, '  Start with P-1 before next sprint.  ');
  assert.equal(
    envelope,
    [
      '[Tabby · Retro]',
      'Apply (1):',
      '- P-1 [Workflow: qa]: Require screenshot proof for UI cards (evidence: T-0101, T-0104)',
      'Discuss (1):',
      '- P-2 [Column: in_progress]: Raise Execute idle timeout to 600s (evidence: T-0102)',
      'Skip (1):',
      '- P-3 [Backlog card]: Add archive search shortcut',
      'Note: Start with P-1 before next sprint.',
    ].join('\n'),
  );
});

test('buildRetroReceipt summarizes counts cleanly', () => {
  assert.equal(
    buildRetroReceipt(sampleProposals, { 'P-1': 'apply', 'P-3': 'skip' }),
    'Decisions sent · 1 Apply · 1 Skip',
  );
  assert.equal(buildRetroReceipt(sampleProposals, {}), 'Retro note sent to chat');
});

test('signalBadges formats bounces, escalations, env errors, and zero-media QA passes', () => {
  const badges = signalBadges({
    card_id: 'T-0200',
    title: 'Complex failure',
    column: 'in_progress',
    reasons: ['bounces', 'escalation', 'env_error', 'zero_media_qa'],
    bounces: 2,
    escalations: 1,
    env_errors: 1,
    zero_media_qa_pass: true,
  });
  assert.deepEqual(badges, [
    { label: '2 bounces', tone: 'warning' },
    { label: 'Escalated', tone: 'danger' },
    { label: 'Env error', tone: 'danger' },
    { label: '0-media QA', tone: 'info' },
  ]);
});

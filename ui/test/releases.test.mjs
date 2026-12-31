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
const releasesSrc = fs.readFileSync(path.resolve(__dirname, '../src/releases.ts'), 'utf8');
const transpiled = ts.transpileModule(releasesSrc, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
}).outputText;

const modURL = `data:text/javascript;base64,${Buffer.from(transpiled, 'utf8').toString('base64')}`;
const {
  defaultReleaseTab,
  computeNextVersion,
  computeReleaseSummary,
  buildReleaseEnvelope,
} = await import(modURL);

const samplePayload = {
  surface: 'releases',
  title: 'Releases',
  settings: { theme: 'system' },
  revision: 4,
  pending: [
    {
      name: 'tabby',
      path: '/ws/tabby',
      latest_tag: 'v0.2.0',
      ahead_count: 3,
      suggested_bump: 'patch',
      suggested_version: 'v0.2.1',
      dirty_count: 0,
      highlights: ['fix: guard nil pointer'],
    },
    {
      name: 'mcp-app-kit',
      path: '/ws/mcp-app-kit',
      latest_tag: 'v0.6.0',
      ahead_count: 5,
      suggested_bump: 'minor',
      suggested_version: 'v0.7.0',
      dirty_count: 2,
      highlights: ['feat: add releases tokens'],
    },
    {
      name: 'scratch',
      path: '/ws/scratch',
      ahead_count: 1,
      suggested_bump: 'minor',
      suggested_version: 'v0.1.0',
      dirty_count: 0,
      untagged: true,
    },
  ],
  in_progress: [
    {
      card_id: 'T-0412',
      title: 'Release kungfu v0.9.3',
      workspace_name: 'kungfu',
      workspace_path: '/ws/kungfu',
      target_version: 'v0.9.3',
      column_id: 'approval',
      column_label: 'Approval',
    },
  ],
  released: [
    {
      name: 'demo',
      path: '/ws/demo',
      latest_tag: 'v1.0.0',
      released_at: '2026-04-01',
      ahead_count: 0,
      dirty_count: 0,
    },
  ],
};

test('defaultReleaseTab picks first non-empty bucket in priority order', () => {
  assert.equal(defaultReleaseTab(samplePayload), 'pending');
  assert.equal(defaultReleaseTab({ ...samplePayload, pending: [] }), 'in_progress');
  assert.equal(defaultReleaseTab({ ...samplePayload, pending: [], in_progress: [] }), 'released');
  assert.equal(
    defaultReleaseTab({ ...samplePayload, pending: [], in_progress: [], released: [] }),
    'pending',
  );
});

test('computeNextVersion handles v-prefixed, bare, untagged, and non-semver tags', () => {
  assert.equal(computeNextVersion('v0.2.0', 'patch'), 'v0.2.1');
  assert.equal(computeNextVersion('v0.2.0', 'minor'), 'v0.3.0');
  assert.equal(computeNextVersion('1.4.2', 'patch'), '1.4.3');
  assert.equal(computeNextVersion('1.4.2', 'minor'), '1.5.0');
  assert.equal(computeNextVersion(undefined, 'minor', true), 'v0.1.0');
  assert.equal(computeNextVersion(undefined, 'patch', true), 'v0.0.1');
  assert.equal(computeNextVersion('release-2026', 'patch'), '');
});

test('buildReleaseEnvelope formats structured [Tabby · Releases] plain-text envelope', () => {
  const pendingActions = {
    '/ws/tabby': 'patch',
    '/ws/mcp-app-kit': 'minor',
    '/ws/scratch': 'hold',
  };
  const discussCards = { 'T-0412': true };

  const summary = computeReleaseSummary(samplePayload, pendingActions, discussCards);
  assert.equal(summary.totalActions, 4);
  assert.deepEqual(summary.parts, ['1 Patch', '1 Minor', '1 Discuss', '1 Hold']);

  const envelope = buildReleaseEnvelope(
    samplePayload,
    pendingActions,
    discussCards,
    'Ship tabby first.',
  );
  const lines = envelope.split('\n');
  assert.equal(lines[0], '[Tabby · Releases]');
  assert.ok(envelope.includes('Patch release (1):'));
  assert.ok(envelope.includes('- tabby (v0.2.0 -> v0.2.1, 3 commits) [/ws/tabby]'));
  assert.ok(envelope.includes('Minor release (1):'));
  assert.ok(envelope.includes('- mcp-app-kit (v0.6.0 -> v0.7.0, 5 commits, 2 dirty) [/ws/mcp-app-kit]'));
  assert.ok(envelope.includes('Discuss (1):'));
  assert.ok(envelope.includes('- T-0412: Release kungfu v0.9.3 (In Progress · Approval)'));
  assert.ok(envelope.includes('Hold (1):'));
  assert.ok(envelope.includes('- scratch (untagged, 1 commit) [/ws/scratch]'));
  assert.ok(envelope.endsWith('Note: Ship tabby first.'));
});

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
  initWorkbenchSelections,
  resolveWorkbenchTargetVersion,
  computeWorkbenchChecklist,
  computeWorkbenchSummary,
  buildWorkbenchEnvelope,
} = await import(modURL);

const samplePortfolioPayload = {
  surface: 'releases',
  mode: 'portfolio',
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
      stage: 'approval',
      needs_action: true,
      summary: 'QA passed with showcase attached.',
      media_count: 1,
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

test('defaultReleaseTab opens on in_progress when active releases need action, else pending', () => {
  assert.equal(defaultReleaseTab(samplePortfolioPayload), 'in_progress');
  const passiveInProgress = {
    ...samplePortfolioPayload,
    in_progress: [
      { ...samplePortfolioPayload.in_progress[0], stage: 'execute', needs_action: false },
    ],
  };
  assert.equal(defaultReleaseTab(passiveInProgress), 'pending');
  assert.equal(defaultReleaseTab({ ...samplePortfolioPayload, in_progress: [] }), 'pending');
  assert.equal(
    defaultReleaseTab({ ...samplePortfolioPayload, pending: [], in_progress: [] }),
    'released',
  );
  assert.equal(
    defaultReleaseTab({ ...samplePortfolioPayload, pending: [], in_progress: [], released: [] }),
    'pending',
  );
});

test('computeNextVersion handles patch, minor, major, untagged, and non-semver tags', () => {
  assert.equal(computeNextVersion('v0.2.0', 'patch'), 'v0.2.1');
  assert.equal(computeNextVersion('v0.2.0', 'minor'), 'v0.3.0');
  assert.equal(computeNextVersion('v0.2.0', 'major'), 'v1.0.0');
  assert.equal(computeNextVersion('1.4.2', 'patch'), '1.4.3');
  assert.equal(computeNextVersion('1.4.2', 'minor'), '1.5.0');
  assert.equal(computeNextVersion('1.4.2', 'major'), '2.0.0');
  assert.equal(computeNextVersion(undefined, 'major', true), 'v1.0.0');
  assert.equal(computeNextVersion(undefined, 'minor', true), 'v0.1.0');
  assert.equal(computeNextVersion(undefined, 'patch', true), 'v0.0.1');
  assert.equal(computeNextVersion('release-2026', 'patch'), '');
});

test('buildReleaseEnvelope formats portfolio steering, version bumps, Hide, and Inspect', () => {
  const pendingActions = {
    '/ws/tabby': 'major',
    '/ws/mcp-app-kit': 'inspect',
    '/ws/scratch': 'hide',
  };
  const inProgressActions = { 'T-0412': 'rework' };
  const reworkReasons = { 'T-0412': 'Update CHANGELOG dates before tagging.' };

  const summary = computeReleaseSummary(
    samplePortfolioPayload,
    pendingActions,
    inProgressActions,
    reworkReasons,
  );
  assert.equal(summary.totalActions, 4);
  assert.equal(summary.missingReworkReason, false);
  assert.deepEqual(summary.parts, ['1 Rework', '1 Major', '1 Inspect', '1 Hide']);

  const envelope = buildReleaseEnvelope(
    samplePortfolioPayload,
    pendingActions,
    inProgressActions,
    'Ship tabby after rework.',
    reworkReasons,
  );
  assert.ok(envelope.startsWith('[Tabby · Releases]'));
  assert.ok(envelope.includes('Request rework (1):'));
  assert.ok(envelope.includes('  Reason: Update CHANGELOG dates before tagging.'));
  assert.ok(envelope.includes('Major release (1):'));
  assert.ok(envelope.includes('- tabby (v0.2.0 -> v1.0.0, 3 commits) [/ws/tabby]'));
  assert.ok(envelope.includes('Inspect in Workbench (1):'));
  assert.ok(envelope.includes('Hide from Releases (1):'));
  assert.ok(envelope.includes('- scratch [/ws/scratch]'));
  assert.ok(envelope.endsWith('Note: Ship tabby after rework.'));
});

test('buildWorkbenchEnvelope formats multi-project wave with versions, cards, requirements, and rework reason', () => {
  const wavePayload = {
    surface: 'releases',
    mode: 'workbench',
    title: 'Release Wave',
    settings: { theme: 'system' },
    revision: 8,
    pending: [],
    in_progress: [],
    released: [],
    workbench: [
      {
        key: '/ws/tabby',
        name: 'tabby',
        path: '/ws/tabby',
        latest_tag: 'v0.2.0',
        ahead_count: 14,
        dirty_count: 0,
        suggested_bump: 'minor',
        suggested_version: 'v0.3.0',
        patch_version: 'v0.2.1',
        minor_version: 'v0.3.0',
        major_version: 'v1.0.0',
        target_version: 'v0.3.0',
        composing_cards: [
          { card_id: 'T-0450', title: 'Redesign releases', column_id: 'done', column_label: 'Done', done: true, selected: true },
          { card_id: 'T-0451', title: 'Add dark contrast test', column_id: 'done', column_label: 'Done', done: true, selected: true },
        ],
        checklist: {
          working_tree_clean: true,
          dirty_count: 0,
          total_cards: 2,
          done_cards: 2,
          open_cards: 0,
          has_changelog: true,
          has_release_notes: true,
          has_visual_proof: false,
          missing_count: 0,
        },
      },
      {
        key: '/ws/speedgrapher',
        name: 'speedgrapher',
        path: '/ws/speedgrapher',
        latest_tag: 'v1.1.0',
        ahead_count: 4,
        dirty_count: 0,
        suggested_bump: 'patch',
        suggested_version: 'v1.1.1',
        patch_version: 'v1.1.1',
        minor_version: 'v1.2.0',
        major_version: 'v2.0.0',
        target_version: 'v1.1.1',
        active_card: {
          card_id: 'T-0440',
          title: 'Release speedgrapher v1.1.1',
          column_id: 'approval',
          column_label: 'Approval',
          stage: 'approval',
          needs_action: true,
          summary: 'All tests green.',
        },
        composing_cards: [],
        checklist: {
          working_tree_clean: true,
          dirty_count: 0,
          total_cards: 0,
          done_cards: 0,
          open_cards: 0,
          has_changelog: true,
          has_release_notes: true,
          has_visual_proof: true,
          attachments: ['showcase.mp4'],
          missing_count: 0,
        },
      },
    ],
  };

  const selections = initWorkbenchSelections(wavePayload.workbench);
  assert.equal(resolveWorkbenchTargetVersion(wavePayload.workbench[0], selections['/ws/tabby']), 'v0.3.0');
  selections['/ws/tabby'].action = 'start_now';
  selections['/ws/tabby'].requireShowcase = true;
  selections['/ws/tabby'].requireChangelog = true;
  selections['/ws/speedgrapher'].action = 'ship';

  const summary = computeWorkbenchSummary(wavePayload.workbench, selections);
  assert.equal(summary.totalActions, 2);
  assert.equal(summary.missingReworkReason, false);
  assert.deepEqual(summary.parts, ['1 Ship (Deploy)', '1 Start release now']);

  const env = buildWorkbenchEnvelope(wavePayload, selections, 'Go wave!');
  assert.ok(env.includes('[Tabby · Releases]'));
  assert.ok(env.includes('Release Wave (2 projects):'));
  assert.ok(env.includes('- tabby: Start release now (v0.2.0 -> v0.3.0, 14 commits) [/ws/tabby]'));
  assert.ok(env.includes('  Cards: T-0450, T-0451'));
  assert.ok(env.includes('  Requirements: Record narrated showcase video, Update README / CHANGELOG'));
  assert.ok(env.includes('- speedgrapher: Ship (Deploy) (v1.1.0 -> v1.1.1, 4 commits) · T-0440 (Approval) [/ws/speedgrapher]'));
  assert.ok(env.endsWith('Note: Go wave!'));
});

test('computeWorkbenchChecklist recomputes missingCount live when toggling open cards', () => {
  const item = {
    key: '/ws/tabby',
    name: 'tabby',
    ahead_count: 3,
    dirty_count: 0,
    composing_cards: [
      { card_id: 'T-1', title: 'Done card', column_id: 'done', column_label: 'Done', done: true, selected: true },
      { card_id: 'T-2', title: 'Open card', column_id: 'qa', column_label: 'QA', done: false, selected: true },
    ],
    checklist: {
      working_tree_clean: true,
      dirty_count: 0,
      total_cards: 2,
      done_cards: 1,
      open_cards: 1,
      has_changelog: true,
      has_release_notes: true,
      has_visual_proof: false,
      missing_count: 1,
    },
  };
  const sel = initWorkbenchSelections([item])['/ws/tabby'];
  assert.equal(computeWorkbenchChecklist(item, sel).missingCount, 1);

  sel.selectedCardIds = ['T-1'];
  const afterUncheck = computeWorkbenchChecklist(item, sel);
  assert.equal(afterUncheck.totalCards, 1);
  assert.equal(afterUncheck.openCards, 0);
  assert.equal(afterUncheck.missingCount, 0);
});

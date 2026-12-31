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
const gitGatesSrc = fs.readFileSync(path.resolve(__dirname, '../src/gitGates.ts'), 'utf8');
const transpiled = ts.transpileModule(gitGatesSrc, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
}).outputText;

const modURL = `data:text/javascript;base64,${Buffer.from(transpiled, 'utf8').toString('base64')}`;
const { findSkipGitGateTags, describeGitGateStatus } = await import(modURL);

const TAGS = [
  { name: 'no-code', skip_git_gates: true },
  { name: 'research', skip_git_gates: true },
  { name: 'spike', skip_git_gates: false },
  { name: 'feature' },
];

test('findSkipGitGateTags matches configured tags case-insensitively and deduplicates', () => {
  assert.deepEqual(findSkipGitGateTags(['NO-CODE', 'spike', 'research', 'no-code'], TAGS), [
    'no-code',
    'research',
  ]);
  assert.deepEqual(findSkipGitGateTags(['spike', 'feature'], TAGS), []);
  assert.deepEqual(findSkipGitGateTags([], TAGS), []);
});

test('describeGitGateStatus reports active for git/worktree without bypass tags', () => {
  const wt = describeGitGateStatus({ path: '/repo', mode: 'worktree' }, ['feature'], TAGS);
  assert.equal(wt.state, 'active');
  assert.equal(wt.headline, 'Git checks active');
  assert.match(wt.detail, /Worktree mode/);
  assert.match(wt.detail, /auto-merge/);

  const git = describeGitGateStatus({ path: '/repo', mode: 'git' }, ['spike'], TAGS);
  assert.equal(git.state, 'active');
  assert.match(git.detail, /Git mode/);
  assert.match(git.detail, /diff and clean-tree/);
  assert.doesNotMatch(git.detail, /auto-merge/i);
});

test('describeGitGateStatus reports skipped when a skip_git_gates tag is selected', () => {
  const res = describeGitGateStatus({ path: '/repo', mode: 'worktree' }, ['Research'], TAGS);
  assert.equal(res.state, 'skipped');
  assert.equal(res.headline, 'Git checks skipped');
  assert.deepEqual(res.bypassTags, ['research']);
  assert.match(res.detail, /research/);
  assert.match(res.detail, /auto-merge/);
  assert.match(res.detail, /column commands still run/i);

  const gitRes = describeGitGateStatus({ path: '/repo', mode: 'git' }, ['Research'], TAGS);
  assert.equal(gitRes.state, 'skipped');
  assert.match(gitRes.detail, /Diff and clean-tree gates/);
  assert.doesNotMatch(gitRes.detail, /auto-merge/i);
});

test('describeGitGateStatus reports skipped for folder mode and for bypass tag without env', () => {
  const folder = describeGitGateStatus({ path: '/repo', mode: 'folder' }, ['feature'], TAGS);
  assert.equal(folder.state, 'skipped');
  assert.match(folder.detail, /Folder mode/);

  const noEnvWithTag = describeGitGateStatus(null, ['no-code'], TAGS);
  assert.equal(noEnvWithTag.state, 'skipped');
  assert.match(noEnvWithTag.detail, /no-code/);

  const empty = describeGitGateStatus(null, ['feature'], TAGS);
  assert.equal(empty.state, 'none');
});

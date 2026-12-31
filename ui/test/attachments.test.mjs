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
const attachmentsSrc = fs.readFileSync(path.resolve(__dirname, '../src/attachments.ts'), 'utf8');
const transpiled = ts.transpileModule(attachmentsSrc, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
}).outputText;

const modURL = `data:text/javascript;base64,${Buffer.from(transpiled, 'utf8').toString('base64')}`;
const {
  canonicalAttachmentKey,
  groupCardAttachments,
  normalizeAttachmentFileName,
} = await import(modURL);

test('normalizeAttachmentFileName strips ad-hoc suffixes only on showcase filenames', () => {
  assert.equal(normalizeAttachmentFileName('showcase.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('showcase_v2.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('showcase_qa.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('showcase_v3_final.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('qa_showcase.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('T-0411_art_bible_qa_showcase.mp4'), 'T-0411_art_bible_showcase.mp4');
  assert.equal(normalizeAttachmentFileName('T-0411_art_bible_showcase_verified.mp4'), 'T-0411_art_bible_showcase.mp4');
  assert.equal(normalizeAttachmentFileName('custom-showcase.mp4'), 'custom-showcase.mp4');
  // Non-showcase deliverables must never be renamed even with revision-like tokens.
  assert.equal(normalizeAttachmentFileName('design_review.md'), 'design_review.md');
  assert.equal(normalizeAttachmentFileName('bug_fixed.png'), 'bug_fixed.png');
  assert.equal(normalizeAttachmentFileName('api_v2.json'), 'api_v2.json');
  assert.equal(normalizeAttachmentFileName('report_fixed.md'), 'report_fixed.md');
  assert.equal(normalizeAttachmentFileName('step1.png'), 'step1.png');
  assert.equal(normalizeAttachmentFileName('step2.png'), 'step2.png');
  assert.equal(normalizeAttachmentFileName('qa.md'), 'qa.md');
});

test('groupCardAttachments stacks Execute and QA showcases under showcase.mp4 defaulting to Latest', () => {
  const card = {
    id: 'T-0446',
    events: [
      {
        id: 'e1',
        kind: 'completed',
        media: [
          {
            blob_id: 'blob-exec',
            file_name: 'showcase.mp4',
            mime_type: 'video/mp4',
            kind: 'video',
            size_bytes: 1_200_000,
          },
        ],
      },
      {
        id: 'e2',
        kind: 'completed',
        media: [
          {
            blob_id: 'blob-qa',
            file_name: 'showcase.mp4',
            mime_type: 'video/mp4',
            kind: 'video',
            size_bytes: 1_500_000,
          },
        ],
      },
    ],
  };

  const groups = groupCardAttachments(card);
  assert.equal(groups.length, 1, 'Execute and QA showcases must collapse into one tile');
  assert.equal(groups[0].fileName, 'showcase.mp4');
  assert.equal(groups[0].latest.blob_id, 'blob-qa');
  assert.deepEqual(
    groups[0].revisions.map((r) => r.blob_id),
    ['blob-qa', 'blob-exec'],
  );
});

test('groupCardAttachments collapses legacy suffixed showcase duplicates into one canonical tile', () => {
  const card = {
    id: 'T-0411',
    events: [
      {
        id: 'e1',
        kind: 'completed',
        media: [
          {
            blob_id: 'blob-v1',
            file_name: 'T-0411_art_bible_showcase.mp4',
            mime_type: 'video/mp4',
            kind: 'video',
            size_bytes: 900_000,
          },
        ],
      },
      {
        id: 'e2',
        kind: 'completed',
        media: [
          {
            blob_id: 'blob-v2',
            file_name: 'T-0411_art_bible_showcase.mp4',
            mime_type: 'video/mp4',
            kind: 'video',
            size_bytes: 1_000_000,
          },
        ],
      },
      {
        id: 'e3',
        kind: 'completed',
        media: [
          {
            blob_id: 'blob-qa',
            file_name: 'T-0411_art_bible_qa_showcase.mp4',
            mime_type: 'video/mp4',
            kind: 'video',
            size_bytes: 1_100_000,
          },
        ],
      },
    ],
  };

  const groups = groupCardAttachments(card);
  assert.equal(groups.length, 1, 'legacy _qa_showcase must collapse with base showcase');
  assert.equal(groups[0].key, canonicalAttachmentKey('T-0411_art_bible_showcase.mp4'));
  assert.equal(groups[0].fileName, 'T-0411_art_bible_showcase.mp4');
  assert.equal(groups[0].latest.blob_id, 'blob-qa');
  assert.deepEqual(
    groups[0].revisions.map((r) => r.blob_id),
    ['blob-qa', 'blob-v2', 'blob-v1'],
  );
});

test('groupCardAttachments keeps non-showcase deliverables with revision-like names separate', () => {
  const card = {
    id: 'T-0446',
    events: [
      {
        id: 'e1',
        kind: 'completed',
        media: [
          { blob_id: 'b1', file_name: 'design.md', mime_type: 'text/markdown', kind: 'file', size_bytes: 40 },
          { blob_id: 'b2', file_name: 'design_review.md', mime_type: 'text/markdown', kind: 'file', size_bytes: 50 },
          { blob_id: 'b3', file_name: 'bug.png', mime_type: 'image/png', kind: 'image', size_bytes: 60 },
          { blob_id: 'b4', file_name: 'bug_fixed.png', mime_type: 'image/png', kind: 'image', size_bytes: 70 },
          { blob_id: 'b5', file_name: 'api.json', mime_type: 'application/json', kind: 'file', size_bytes: 80 },
          { blob_id: 'b6', file_name: 'api_v2.json', mime_type: 'application/json', kind: 'file', size_bytes: 90 },
        ],
      },
    ],
  };

  const groups = groupCardAttachments(card);
  assert.equal(groups.length, 6);
  assert.deepEqual(
    groups.map((g) => g.fileName).sort(),
    ['api.json', 'api_v2.json', 'bug.png', 'bug_fixed.png', 'design.md', 'design_review.md'],
  );
});

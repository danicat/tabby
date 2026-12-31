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
  CANONICAL_SHOWCASE_FILENAME,
  canonicalAttachmentKey,
  formatRevisionLabel,
  getOlderRevisions,
  groupCardAttachments,
  normalizeAttachmentFileName,
} = await import(modURL);

test('normalizeAttachmentFileName strips ad-hoc version and stage suffixes while keeping distinct names', () => {
  assert.equal(CANONICAL_SHOWCASE_FILENAME, 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('showcase.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('showcase_v2.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('showcase_qa.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('showcase_v3_final.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('qa_showcase.mp4'), 'showcase.mp4');
  assert.equal(normalizeAttachmentFileName('T-0411_art_bible_qa_showcase.mp4'), 'T-0411_art_bible_showcase.mp4');
  assert.equal(normalizeAttachmentFileName('T-0411_art_bible_showcase_verified.mp4'), 'T-0411_art_bible_showcase.mp4');
  assert.equal(normalizeAttachmentFileName('report_fixed.md'), 'report.md');
  assert.equal(normalizeAttachmentFileName('custom-showcase.mp4'), 'custom-showcase.mp4');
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

  const older = getOlderRevisions(groups[0]);
  assert.equal(older.length, 1);
  assert.equal(older[0].ref.blob_id, 'blob-exec');
  assert.equal(older[0].versionNumber, 1);
  assert.equal(older[0].legacyName, undefined);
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

  const older = getOlderRevisions(groups[0]);
  assert.equal(older.length, 2);
  assert.equal(older[0].versionNumber, 2);
  assert.equal(older[1].versionNumber, 1);

  const fmt = (b) => `${b} B`;
  assert.equal(
    formatRevisionLabel(groups[0].revisions[0], 0, 3, groups[0].fileName, fmt),
    'Latest (1100000 B) · T-0411_art_bible_qa_showcase.mp4',
  );
  assert.equal(
    formatRevisionLabel(groups[0].revisions[1], 1, 3, groups[0].fileName, fmt),
    'Rev 2 (1000000 B)',
  );
  assert.equal(
    formatRevisionLabel(groups[0].revisions[2], 2, 3, groups[0].fileName, fmt),
    'Rev 1 (900000 B)',
  );
});

test('groupCardAttachments keeps genuinely distinct attachments as separate tiles', () => {
  const card = {
    id: 'T-0446',
    events: [
      {
        id: 'e1',
        kind: 'completed',
        media: [
          { blob_id: 'b1', file_name: 'showcase.mp4', mime_type: 'video/mp4', kind: 'video', size_bytes: 100 },
          { blob_id: 'b2', file_name: 'step1.png', mime_type: 'image/png', kind: 'image', size_bytes: 50 },
          { blob_id: 'b3', file_name: 'step2.png', mime_type: 'image/png', kind: 'image', size_bytes: 60 },
          { blob_id: 'b4', file_name: 'report.md', mime_type: 'text/markdown', kind: 'file', size_bytes: 40 },
        ],
      },
    ],
  };

  const groups = groupCardAttachments(card);
  assert.equal(groups.length, 4);
  assert.deepEqual(
    groups.map((g) => g.fileName).sort(),
    ['report.md', 'showcase.mp4', 'step1.png', 'step2.png'],
  );
});

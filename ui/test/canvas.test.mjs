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
const canvasSrc = fs.readFileSync(path.resolve(__dirname, '../src/canvas.ts'), 'utf8');
const transpiled = ts.transpileModule(canvasSrc, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
}).outputText;

const mod = await import(`data:text/javascript;base64,${Buffer.from(transpiled).toString('base64')}`);

test('JSON Pointer getPointer/setPointerImmutable handles nested paths and blocks prototype keys', () => {
  const initial = { form: { owner: 'daniela', pct: 20 } };
  const updated = mod.setPointerImmutable(initial, '/form/pct', 65);
  assert.equal(mod.getPointer(updated, '/form/pct'), 65);
  assert.equal(mod.getPointer(initial, '/form/pct'), 20);

  const blocked = mod.setPointerImmutable(initial, '/__proto__/polluted', true);
  assert.equal(({}).polluted, undefined);
  assert.equal(mod.getPointer(blocked, '/__proto__/polluted'), undefined);
});

test('isSafeMediaURI allows safe data/blob/loopback and rejects remote URLs and active SVGs', () => {
  const safeSvg = 'data:image/svg+xml;utf8,<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>';
  const badSvgScript = 'data:image/svg+xml;utf8,<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>';
  const badSvgOnload = 'data:image/svg+xml;utf8,<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>';

  assert.equal(mod.isSafeMediaURI(safeSvg), true);
  assert.equal(mod.isSafeMediaURI('data:image/png;base64,iVBORw0KGgo='), true);
  assert.equal(mod.isSafeMediaURI('blob:http://localhost:3000/abc'), true);
  assert.equal(mod.isSafeMediaURI('http://127.0.0.1:8080/preview.png'), true);

  assert.equal(mod.isSafeMediaURI('https://example.com/pixel.png'), false);
  assert.equal(mod.isSafeMediaURI('javascript:alert(1)'), false);
  assert.equal(mod.isSafeMediaURI(badSvgScript), false);
  assert.equal(mod.isSafeMediaURI(badSvgOnload), false);
});

test('buildCanvasEnvelope formats non-locking action and locking submit envelopes', () => {
  const surface = {
    surfaceId: 'gate-1',
    catalogId: 'https://tabby.danicat.dev/catalog/v1',
    title: 'Release Gate',
    mode: 'inline',
    lockOnSend: true,
    components: [
      { id: 'f1', component: 'TextField', label: 'Owner', valuePath: '/form/owner' },
      {
        id: 'd1',
        component: 'DecisionCard',
        title: 'Channel',
        selectionPath: '/decision/channel',
        options: [
          { id: 'canary', label: 'Canary', summary: '20% first', pros: ['Safe'], cons: ['Slower'] },
          { id: 'full', label: 'Full', summary: '100% now', pros: ['Fast'], cons: ['Risky'] },
        ],
      },
    ],
    dataModel: { form: { owner: 'daniela' }, decision: { channel: 'canary' } },
  };

  const actionEnv = mod.buildCanvasEnvelope(surface, surface.dataModel, {
    actionName: 'dry_run',
    isSubmit: false,
  });
  assert.match(actionEnv, /^\[Tabby · Canvas · Action\]/);
  assert.match(actionEnv, /Action: dry_run/);

  const submitEnv = mod.buildCanvasEnvelope(surface, surface.dataModel, {
    actionName: 'approve',
    isSubmit: true,
  });
  assert.match(submitEnv, /^\[Tabby · Canvas\]/);
  assert.match(submitEnv, /Decision \(Channel\): Canary/);
  assert.match(submitEnv, /Owner: daniela/);
  assert.match(submitEnv, /State: \{/);
});

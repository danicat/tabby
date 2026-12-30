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
const markdownSrc = fs.readFileSync(path.resolve(__dirname, '../src/markdown.ts'), 'utf8');
const transpiled = ts.transpileModule(markdownSrc, {
  compilerOptions: {
    module: ts.ModuleKind.ESNext,
    target: ts.ScriptTarget.ES2022,
  },
}).outputText;

const modURL = `data:text/javascript;base64,${Buffer.from(transpiled, 'utf8').toString('base64')}`;
const { renderMarkdown } = await import(modURL);

test('renderMarkdown escapes raw HTML and script tags', () => {
  const html = renderMarkdown('<script>alert("xss")</script>\n\n<img src=x onerror=alert(1)>');
  assert.ok(!html.includes('<script>'), 'raw <script> tag must be escaped');
  assert.ok(!html.includes('<img '), 'raw <img> tag must be escaped');
  assert.ok(html.includes('&lt;script&gt;'), 'expected escaped script text');
});

test('renderMarkdown blocks javascript: and data: links while allowing https:', () => {
  const bad = renderMarkdown('[click](javascript:alert(1)) [data](data:text/html,<script>1</script>)');
  assert.ok(!bad.includes('<a '), `unsafe link rendered as anchor: ${bad}`);

  const good = renderMarkdown('[docs](https://example.com/guide?a=1&b=2)');
  assert.match(good, /<a href="https:\/\/example\.com\/guide\?a=1&amp;b=2" target="_blank" rel="noopener noreferrer">docs<\/a>/);
});

test('renderMarkdown prevents attribute quote breakout in links', () => {
  const attempt = renderMarkdown('[x](https://example.com/"onclick="alert(1))');
  assert.ok(!attempt.includes('"onclick="'), `attribute breakout in anchor: ${attempt}`);
  assert.ok(attempt.includes('&quot;'), 'quotes inside link URL must remain HTML-escaped');
});

test('renderMarkdown keeps fenced and inline code literal', () => {
  const html = renderMarkdown('Use `**literal**` and:\n\n```html\n<div onclick="x">hi</div>\n```');
  assert.ok(html.includes('<code>**literal**</code>'), 'inline code should not be parsed as bold');
  assert.ok(html.includes('&lt;div onclick=&quot;x&quot;&gt;hi&lt;/div&gt;'), 'fenced code must escape HTML');
});

test('renderMarkdown formats headings, lists, and tables', () => {
  const md = [
    '## Summary',
    '- **Bold** item',
    '1. First step',
    '',
    '| Col A | Col B |',
    '| :--- | ---: |',
    '| 1 | 2 |',
  ].join('\n');
  const html = renderMarkdown(md);
  assert.ok(html.includes('<h2 class="md-h2">Summary</h2>'));
  assert.ok(html.includes('<strong>Bold</strong>'));
  assert.ok(html.includes('<ul class="md-list">'));
  assert.ok(html.includes('<ol class="md-list">'));
  assert.ok(html.includes('<div class="md-table-wrap"><table class="md-table">'));
  assert.ok(html.includes('style="text-align:right"'));
});

test('renderMarkdown renders blockquotes, horizontal rules, h5-h6, task lists, nested lists, and inline styles', () => {
  const md = [
    '##### Deep Heading',
    '###### Sub-detail',
    '',
    '> First quote line with _italic_ and `snake_case_id`',
    '> - Quoted bullet',
    '',
    '---',
    '',
    '- [x] Completed check',
    '- [ ] Pending check',
    '  - Nested child item',
    '',
    'Keep foo_bar_baz literal while rendering ~~old~~ and ***both***.',
    '[**Docs**](https://example.com/path_with_underscores/a*b)',
  ].join('\n');
  const html = renderMarkdown(md);
  assert.ok(html.includes('<h5 class="md-h5">Deep Heading</h5>'));
  assert.ok(html.includes('<h6 class="md-h6">Sub-detail</h6>'));
  assert.ok(html.includes('<blockquote class="md-blockquote">'));
  assert.ok(html.includes('<em>italic</em>'));
  assert.ok(html.includes('<code>snake_case_id</code>'));
  assert.ok(html.includes('<hr class="md-hr" />'));
  assert.ok(html.includes('md-task-checked'));
  assert.ok(html.includes('Nested child item'));
  assert.ok(html.includes('foo_bar_baz'), 'snake_case must not be turned into italics');
  assert.ok(html.includes('<del>old</del>'));
  assert.ok(html.includes('<strong><em>both</em></strong>'));
  assert.ok(
    html.includes('<a href="https://example.com/path_with_underscores/a*b" target="_blank" rel="noopener noreferrer"><strong>Docs</strong></a>'),
    `URL underscores/asterisks were mangled: ${html}`,
  );
});

test('renderMarkdown handles language-tagged and nested code fences safely', () => {
  const md = [
    '````markdown',
    '```go',
    'fmt.Println("<script>alert(1)</script>")',
    '```',
    '````',
    '',
    '```go" onmouseover="alert(1)',
    'x := 1',
    '```',
  ].join('\n');
  const html = renderMarkdown(md);
  assert.ok(html.includes('<span class="md-code-lang">markdown</span>'));
  assert.ok(html.includes('&lt;script&gt;alert(1)&lt;/script&gt;'));
  assert.ok(!html.includes('onmouseover='), `unsafe fence lang leaked: ${html}`);
});

test('renderMarkdown sanitizes XSS payloads inside headings, blockquotes, lists, tables, and links', () => {
  const md = [
    '## <svg onload=alert(1)>Heading</svg>',
    '> <iframe src="javascript:alert(1)"></iframe>',
    '- <img src=x onerror=alert(2)> [bad](vbscript:msgbox(1))',
    '',
    '| Col |',
    '| --- |',
    '| <script>alert(3)</script> |',
  ].join('\n');
  const html = renderMarkdown(md);
  for (const forbidden of ['<script', '<svg', '<iframe', '<img', '<a ']) {
    assert.ok(!html.includes(forbidden), `unsanitized tag ${forbidden} found in: ${html}`);
  }
  for (const escaped of ['&lt;svg ', '&lt;iframe ', '&lt;img ', '&lt;script&gt;']) {
    assert.ok(html.includes(escaped), `expected safely escaped ${escaped} in: ${html}`);
  }
});

test('renderMarkdown renders safe embedded http/https images and blocks unsafe image schemes', () => {
  const md = [
    '![Architecture Diagram](https://example.com/assets/diagram.png)',
    '![Bad JS](javascript:alert(1))',
    '![Bad Data](data:image/svg+xml,<svg onload=alert(1)>)',
    '![Quote Breakout](https://example.com/a.png" onload="alert(1))',
  ].join('\n\n');
  const html = renderMarkdown(md);
  assert.ok(html.includes('<img class="md-img" src="https://example.com/assets/diagram.png" alt="Architecture Diagram" loading="lazy" />'), html);
  assert.ok(html.includes('data-lightbox="https://example.com/assets/diagram.png"'), html);
  assert.equal((html.match(/<img\b/g) || []).length, 1, `only the safe https image should render an <img> tag: ${html}`);
  assert.ok(!html.includes('src="javascript:'), html);
  assert.ok(!html.includes('src="data:'), html);
  assert.ok(!html.includes('<svg'), html);
});

test('renderMarkdown strips NUL bytes and blocks placeholder-token attribute breakout XSS', () => {
  const payload = '![\u0000LINK0\u0000](https://a.example/x.png) [x](https://a.example/onerror=self.onerror=alert;throw+1//)';
  const html = renderMarkdown(payload);
  assert.ok(!html.includes('\u0000'), `NUL byte survived: ${html}`);
  assert.ok(!html.includes('<img class="md-img" src="https://a.example/x.png" alt="<a '), `link token expanded inside img alt: ${html}`);
});

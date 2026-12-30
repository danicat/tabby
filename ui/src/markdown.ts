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

export function escHTML(raw: string | undefined | null): string {
  return String(raw ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

function applyEmphasis(text: string): string {
  let out = text;
  out = out.replace(/~~([^~]+)~~/g, '<del>$1</del>');
  out = out.replace(/\*\*\*([^*]+)\*\*\*/g, '<strong><em>$1</em></strong>');
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  out = out.replace(/(^|[\s([{-])__([^_\s](?:[^_]*[^_\s])?)__(?=$|[\s.,!?;:)\]}])/g, '$1<strong>$2</strong>');
  out = out.replace(/\*([^*\s](?:[^*]*[^*\s])?)\*/g, '<em>$1</em>');
  out = out.replace(/(^|[\s([{-])_([^_\s](?:[^_]*[^_\s])?)_(?=$|[\s.,!?;:)\]}])/g, '$1<em>$2</em>');
  return out;
}

function renderInline(raw: string): string {
  // Strip NUL bytes up front so untrusted input can never forge internal placeholder tokens.
  let out = escHTML(raw.replaceAll('\u0000', ''));

  // 1. Tokenize inline code first so formatting markers inside backticks stay literal.
  const codeTokens: string[] = [];
  const stashCode = (code: string): string => {
    const idx = codeTokens.length;
    codeTokens.push(`<code>${code}</code>`);
    return `\u0000CODE${idx}\u0000`;
  };
  out = out.replace(/``([^`]+(?:`[^`]+)*)``/g, (_m, code: string) => stashCode(code.trim()));
  out = out.replace(/`([^`]+)`/g, (_m, code: string) => stashCode(code));

  // 2. Tokenize safe embedded images (![alt](https?://...)) before links so image syntax stays intact.
  const imgTokens: string[] = [];
  out = out.replace(/!\[([^\]]*)\]\((https?:\/\/[^\s)<>]+)\)/g, (_m, alt: string, url: string) => {
    const idx = imgTokens.length;
    const safeAlt = alt.replace(/\u0000[A-Z]+\d+\u0000/g, '').trim();
    imgTokens.push(
      `<button class="md-img-btn" type="button" data-lightbox="${url}" aria-label="View image ${safeAlt || 'preview'}"><img class="md-img" src="${url}" alt="${safeAlt}" loading="lazy" /></button>`,
    );
    return `\u0000IMG${idx}\u0000`;
  });

  // 3. Tokenize safe links (http/https only) before emphasis so URLs with _ or * are never mangled.
  const linkTokens: string[] = [];
  out = out.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)<>]+)\)/g, (_m, label: string, url: string) => {
    const idx = linkTokens.length;
    const styledLabel = applyEmphasis(label);
    linkTokens.push(`<a href="${url}" target="_blank" rel="noopener noreferrer">${styledLabel}</a>`);
    return `\u0000LINK${idx}\u0000`;
  });

  // 4. Apply inline emphasis to remaining text.
  out = applyEmphasis(out);

  // 5. Restore images, links, then code tokens (so code inside link labels renders cleanly).
  out = out.replace(/\u0000IMG(\d+)\u0000/g, (_m, idx: string) => imgTokens[Number(idx)] ?? '');
  out = out.replace(/\u0000LINK(\d+)\u0000/g, (_m, idx: string) => linkTokens[Number(idx)] ?? '');
  out = out.replace(/\u0000CODE(\d+)\u0000/g, (_m, idx: string) => codeTokens[Number(idx)] ?? '');
  return out;
}

function splitTableRow(line: string): string[] {
  return line
    .trim()
    .replace(/^\|/, '')
    .replace(/\|$/, '')
    .split('|')
    .map((cell) => cell.trim());
}

function isTableSeparator(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed.includes('|')) return false;
  const cells = splitTableRow(trimmed);
  return cells.length > 0 && cells.every((c) => /^:?-{3,}:?$/.test(c));
}

function parseTableAlignments(line: string): Array<'left' | 'center' | 'right' | ''> {
  return splitTableRow(line).map((cell) => {
    const left = cell.startsWith(':');
    const right = cell.endsWith(':');
    if (left && right) return 'center';
    if (right) return 'right';
    if (left) return 'left';
    return '';
  });
}

function alignAttr(align: 'left' | 'center' | 'right' | '' | undefined): string {
  return align ? ` style="text-align:${align}"` : '';
}

function isHorizontalRule(line: string): boolean {
  return /^\s*(?:(?:\*\s*){3,}|(?:-\s*){3,}|(?:_\s*){3,})$/.test(line);
}

function matchFenceOpen(line: string): { char: string; len: number; lang: string } | null {
  const m = line.match(/^\s*(`{3,}|~{3,})\s*([^\s`~]*).*$/);
  if (!m) return null;
  const rawLang = m[2] ?? '';
  const lang = /^[a-zA-Z0-9_+#.-]{1,24}$/.test(rawLang) ? rawLang.toLowerCase() : '';
  return { char: m[1][0], len: m[1].length, lang };
}

function isFenceClose(line: string, char: string, minLen: number): boolean {
  const trimmed = line.trim();
  if (trimmed.length < minLen) return false;
  for (let idx = 0; idx < trimmed.length; idx++) {
    if (trimmed[idx] !== char) return false;
  }
  return true;
}

function isBlockStart(lines: string[], idx: number): boolean {
  const line = lines[idx];
  if (line.trim() === '') return true;
  if (matchFenceOpen(line)) return true;
  if (isHorizontalRule(line)) return true;
  if (/^\s*#{1,6}\s+/.test(line)) return true;
  if (/^\s*>\s?/.test(line)) return true;
  if (/^\s*[-*+]\s+/.test(line)) return true;
  if (/^\s*\d+\.\s+/.test(line)) return true;
  if (line.includes('|') && idx + 1 < lines.length && isTableSeparator(lines[idx + 1])) return true;
  return false;
}

function matchListLine(line: string): { indent: number; ordered: boolean; text: string } | null {
  const u = line.match(/^(\s*)[-*+]\s+(.*)$/);
  if (u) return { indent: u[1].length, ordered: false, text: u[2] };
  const o = line.match(/^(\s*)\d+\.\s+(.*)$/);
  if (o) return { indent: o[1].length, ordered: true, text: o[2] };
  return null;
}

function renderListItemBody(raw: string): { cls: string; html: string } {
  const task = raw.match(/^\[([ xX])\]\s+(.*)$/);
  if (task) {
    const checked = task[1].toLowerCase() === 'x';
    const boxCls = checked ? 'md-task-box md-task-checked' : 'md-task-box';
    const glyph = checked ? '&#10003;' : '';
    return {
      cls: ' class="md-task-item"',
      html: `<span class="${boxCls}" aria-hidden="true">${glyph}</span><span>${renderInline(task[2])}</span>`,
    };
  }
  return { cls: '', html: renderInline(raw) };
}

function parseListBlock(lines: string[], start: number, baseIndent: number, ordered: boolean): { html: string; next: number } {
  const tag = ordered ? 'ol' : 'ul';
  const items: string[] = [];
  let i = start;

  while (i < lines.length) {
    const m = matchListLine(lines[i]);
    if (!m || m.indent < baseIndent) break;
    if (m.indent === baseIndent && m.ordered !== ordered) break;
    if (m.indent > baseIndent) {
      // Nested sublist attaches to the previous list item if one exists.
      const sub = parseListBlock(lines, i, m.indent, m.ordered);
      if (items.length > 0) {
        items[items.length - 1] = items[items.length - 1].replace(/<\/li>$/, `${sub.html}</li>`);
      } else {
        items.push(`<li>${sub.html}</li>`);
      }
      i = sub.next;
      continue;
    }

    const body = renderListItemBody(m.text);
    i++;
    // Collect any deeper-indented sublists immediately following this item.
    let nested = '';
    while (i < lines.length) {
      const nextM = matchListLine(lines[i]);
      if (nextM && nextM.indent > baseIndent) {
        const sub = parseListBlock(lines, i, nextM.indent, nextM.ordered);
        nested += sub.html;
        i = sub.next;
      } else {
        break;
      }
    }
    items.push(`<li${body.cls}>${body.html}${nested}</li>`);
  }

  return { html: `<${tag} class="md-list">${items.join('')}</${tag}>`, next: i };
}

function renderMarkdownBlocks(source: string, depth: number): string {
  const lines = source.replaceAll('\r\n', '\n').split('\n');
  const html: string[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Fenced code block (``` or ~~~)
    const fence = matchFenceOpen(line);
    if (fence) {
      i++;
      const codeLines: string[] = [];
      while (i < lines.length && !isFenceClose(lines[i], fence.char, fence.len)) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      const pre = `<pre class="md-code"><code>${escHTML(codeLines.join('\n'))}</code></pre>`;
      if (fence.lang) {
        html.push(`<div class="md-code-block"><span class="md-code-lang">${escHTML(fence.lang)}</span>${pre}</div>`);
      } else {
        html.push(pre);
      }
      continue;
    }

    // Blank line
    if (line.trim() === '') {
      i++;
      continue;
    }

    // Horizontal rule
    if (isHorizontalRule(line)) {
      html.push('<hr class="md-hr" />');
      i++;
      continue;
    }

    // Headings (h1-h6)
    const heading = line.match(/^\s*(#{1,6})\s+(.*)$/);
    if (heading) {
      const level = heading[1].length;
      html.push(`<h${level} class="md-h${level}">${renderInline(heading[2].trim())}</h${level}>`);
      i++;
      continue;
    }

    // Blockquote
    if (/^\s*>\s?/.test(line)) {
      const quoteLines: string[] = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        quoteLines.push(lines[i].replace(/^\s*>\s?/, ''));
        i++;
      }
      const inner =
        depth < 6
          ? renderMarkdownBlocks(quoteLines.join('\n'), depth + 1)
          : `<p class="md-p">${quoteLines.map((l) => renderInline(l.trim())).join('<br />')}</p>`;
      html.push(`<blockquote class="md-blockquote">${inner}</blockquote>`);
      continue;
    }

    // Table
    if (line.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const headers = splitTableRow(line);
      const aligns = parseTableAlignments(lines[i + 1]);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].trim() !== '' && lines[i].includes('|')) {
        rows.push(splitTableRow(lines[i]));
        i++;
      }
      const thead = headers
        .map((h, colIdx) => `<th${alignAttr(aligns[colIdx])}>${renderInline(h)}</th>`)
        .join('');
      const tbody = rows
        .map((r) => {
          const cells = headers.map((_h, colIdx) => `<td${alignAttr(aligns[colIdx])}>${renderInline(r[colIdx] ?? '')}</td>`).join('');
          return `<tr>${cells}</tr>`;
        })
        .join('');
      html.push(`<div class="md-table-wrap"><table class="md-table"><thead><tr>${thead}</tr></thead><tbody>${tbody}</tbody></table></div>`);
      continue;
    }

    // Unordered or ordered list (with optional nested sublists and task items)
    const listStart = matchListLine(line);
    if (listStart) {
      const parsed = parseListBlock(lines, i, listStart.indent, listStart.ordered);
      html.push(parsed.html);
      i = parsed.next;
      continue;
    }

    // Paragraph (consecutive plain lines, preserving intentional single-newline breaks)
    const para: string[] = [];
    while (i < lines.length && !isBlockStart(lines, i)) {
      const cleanLine = lines[i].replace(/(?: {2}|\\)$/, '').trim();
      para.push(renderInline(cleanLine));
      i++;
    }
    html.push(`<p class="md-p">${para.join('<br />')}</p>`);
  }

  return html.join('\n');
}

/**
 * Renders untrusted Markdown as sanitized HTML with zero external dependencies.
 * All raw HTML is escaped before inline formatting is applied.
 */
export function renderMarkdown(source: string): string {
  return renderMarkdownBlocks(source, 0);
}

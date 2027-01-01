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

export interface CanvasComponent {
  id: string;
  component: string;
  [key: string]: unknown;
}

export interface CanvasSurface {
  surfaceId: string;
  catalogId: string;
  title: string;
  mode: string;
  lockOnSend: boolean;
  components: CanvasComponent[];
  dataModel: Record<string, unknown>;
  locked?: boolean;
  updatedAt?: string;
}

export interface CanvasActionOptions {
  actionName?: string;
  payload?: Record<string, unknown> | null;
  isSubmit: boolean;
}

const FORBIDDEN_POINTER_SEGMENTS = new Set(['__proto__', 'prototype', 'constructor']);
const SVG_EVENT_ATTR_RE = /\bon[a-z]+\s*=/i;

export function parsePointerParts(pointer: string): string[] | null {
  if (typeof pointer !== 'string' || !pointer.startsWith('/')) return null;
  if (pointer === '/') return [];
  const parts = pointer
    .slice(1)
    .split('/')
    .map((seg) => seg.replace(/~1/g, '/').replace(/~0/g, '~'));
  for (const part of parts) {
    if (FORBIDDEN_POINTER_SEGMENTS.has(part)) return null;
  }
  return parts;
}

export function getPointer(obj: Record<string, unknown> | undefined | null, pointer: string): unknown {
  if (!obj || typeof obj !== 'object') return undefined;
  if (!pointer || pointer === '/') return obj;
  const parts = parsePointerParts(pointer);
  if (!parts) return undefined;
  let cur: unknown = obj;
  for (const part of parts) {
    if (cur === null || cur === undefined || typeof cur !== 'object') return undefined;
    const rec = cur as Record<string, unknown>;
    if (!Object.prototype.hasOwnProperty.call(rec, part)) return undefined;
    cur = rec[part];
  }
  return cur;
}

/**
 * Immutably sets a JSON Pointer path in a dataModel object, rejecting prototype keys.
 */
export function setPointerImmutable(
  obj: Record<string, unknown>,
  pointer: string,
  value: unknown,
): Record<string, unknown> {
  if (!pointer || pointer === '/') {
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      return { ...(value as Record<string, unknown>) };
    }
    return obj;
  }
  const parts = parsePointerParts(pointer);
  if (!parts || parts.length === 0) return obj;

  const clonePath = (node: unknown, idx: number): Record<string, unknown> => {
    const base =
      node && typeof node === 'object' && !Array.isArray(node)
        ? { ...(node as Record<string, unknown>) }
        : {};
    const key = parts[idx];
    if (idx === parts.length - 1) {
      base[key] = value;
      return base;
    }
    base[key] = clonePath(base[key], idx + 1);
    return base;
  };

  return clonePath(obj, 0);
}

export function resolveBindableString(
  dataModel: Record<string, unknown>,
  val: unknown,
): string {
  if (typeof val === 'string') return val;
  if (val && typeof val === 'object' && typeof (val as { path?: unknown }).path === 'string') {
    const resolved = getPointer(dataModel, (val as { path: string }).path);
    return resolved === undefined || resolved === null ? '' : String(resolved);
  }
  return '';
}

export function resolveBindableNumber(
  dataModel: Record<string, unknown>,
  val: unknown,
  pathOverride?: unknown,
): number {
  if (typeof pathOverride === 'string' && pathOverride.startsWith('/')) {
    const resolved = getPointer(dataModel, pathOverride);
    const n = Number(resolved);
    return Number.isFinite(n) ? n : 0;
  }
  if (typeof val === 'number') return Number.isFinite(val) ? val : 0;
  if (val && typeof val === 'object' && typeof (val as { path?: unknown }).path === 'string') {
    const resolved = getPointer(dataModel, (val as { path: string }).path);
    const n = Number(resolved);
    return Number.isFinite(n) ? n : 0;
  }
  return 0;
}

export function resolveArrayProp(
  dataModel: Record<string, unknown>,
  literal: unknown,
  pathRaw: unknown,
): unknown[] {
  if (Array.isArray(literal)) return literal;
  if (typeof pathRaw === 'string' && pathRaw.startsWith('/')) {
    const resolved = getPointer(dataModel, pathRaw);
    if (Array.isArray(resolved)) return resolved;
  }
  return [];
}

function decodeBase64Utf8(b64: string): string | null {
  try {
    if (typeof atob === 'function') {
      return atob(b64.trim());
    }
    if (typeof Buffer !== 'undefined') {
      return Buffer.from(b64.trim(), 'base64').toString('utf8');
    }
    return null;
  } catch {
    return null;
  }
}

export function isSafeSvgDataURI(uri: string): boolean {
  const comma = uri.indexOf(',');
  if (comma < 0) return false;
  const header = uri.slice(0, comma).toLowerCase();
  const body = uri.slice(comma + 1);

  let decoded: string;
  if (header.includes(';base64')) {
    const d = decodeBase64Utf8(body);
    if (d === null) return false;
    decoded = d;
  } else {
    try {
      decoded = decodeURIComponent(body);
    } catch {
      decoded = body;
    }
  }

  const lower = decoded.toLowerCase();
  if (!lower.includes('<svg')) return false;
  for (const forbidden of ['<script', '</script', '<foreignobject', 'javascript:', 'vbscript:']) {
    if (lower.includes(forbidden)) return false;
  }
  return !SVG_EVENT_ATTR_RE.test(decoded);
}

/**
 * Strict safe-URL validation: data:, blob:, or loopback HTTP only, with active SVG rejection.
 */
export function isSafeMediaURI(uri: unknown): boolean {
  if (typeof uri !== 'string') return false;
  const trimmed = uri.trim();
  const lower = trimmed.toLowerCase();
  if (lower.startsWith('data:image/svg+xml')) {
    return isSafeSvgDataURI(trimmed);
  }
  if (
    lower.startsWith('data:image/') ||
    lower.startsWith('data:video/') ||
    lower.startsWith('data:audio/') ||
    lower.startsWith('blob:')
  ) {
    return true;
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== 'http:') return false;
    if (parsed.username !== '' || parsed.password !== '') return false;
    const host = parsed.hostname.toLowerCase();
    return host === 'localhost' || host === '127.0.0.1' || host === '[::1]' || host === '::1';
  } catch {
    return false;
  }
}

export function buildCanvasEnvelope(
  surface: CanvasSurface,
  dataModel: Record<string, unknown>,
  opts: CanvasActionOptions,
): string {
  const lines: string[] = [
    opts.isSubmit ? '[Tabby · Canvas]' : '[Tabby · Canvas · Action]',
    `Surface: ${surface.title || surface.surfaceId} (${surface.surfaceId})`,
  ];
  if (opts.actionName) {
    lines.push(`Action: ${opts.actionName}`);
  }

  for (const comp of surface.components ?? []) {
    if (comp.component === 'DecisionCard') {
      const path = String(comp.selectionPath ?? '');
      const sel = getPointer(dataModel, path);
      const options = Array.isArray(comp.options) ? (comp.options as Array<Record<string, unknown>>) : [];
      const opt = options.find((o) => o.id === sel);
      lines.push(`Decision (${String(comp.title ?? comp.id)}): ${opt ? String(opt.label) : String(sel ?? 'none')}`);
    } else if (comp.component === 'CommentBox') {
      const val = getPointer(dataModel, String(comp.valuePath ?? ''));
      const text = val === undefined || val === null ? '' : String(val).trim();
      if (text) {
        lines.push(`${String(comp.label ?? 'Comment')}: ${text}`);
      }
    } else if (
      comp.component === 'TextField' ||
      comp.component === 'TextArea' ||
      comp.component === 'Select' ||
      comp.component === 'Checkbox' ||
      comp.component === 'Switch' ||
      comp.component === 'Slider'
    ) {
      const val = getPointer(dataModel, String(comp.valuePath ?? ''));
      if (val !== undefined && val !== '') {
        lines.push(`${String(comp.label ?? comp.id)}: ${String(val)}`);
      }
    }
  }

  if (opts.payload && Object.keys(opts.payload).length > 0) {
    lines.push(`Payload: ${JSON.stringify(opts.payload)}`);
  }
  lines.push(`State: ${JSON.stringify(dataModel)}`);
  return lines.join('\n');
}

export function formatCanvasReceipt(actionName: string | undefined, locked: boolean): string {
  const action = actionName?.trim();
  if (locked) {
    return action
      ? `Response sent (${action}). Surface locked read-only.`
      : 'Response sent. Surface locked read-only.';
  }
  return action ? `Action sent (${action}).` : 'Action sent.';
}

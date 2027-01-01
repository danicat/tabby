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

import { App, type McpUiHostContext } from '@modelcontextprotocol/ext-apps';
import {
  applyThemePreference,
  type ThemePreference,
} from '@danicat/mcp-app-kit-ui';
import type {
  AppSyncPayload,
  ArchiveOutcome,
  Author,
  CanvasPayload,
  CardEnvironment,
  CardMutationPayload,
  CardSummary,
  Column,
  ConfigPayload,
  FetchMediaPayload,
  InlinePayload,
  ListDirsPayload,
  MediaRef,
  MiniAppsSettings,
  NotePayload,
  OpenTabbyPayload,
  PlanPayload,
  QueryCardPayload,
  QueryRunsPayload,
  ReleasesPayload,
  RetroPayload,
  ReviewPayload,
  SaveMediaPayload,
  StorageConfig,
  UploadMediaPayload,
} from './types';

declare const __TABBY_VERSION__: string;

const MEDIA_CHUNK_BYTES = 524288; // 512 KiB per app_fetch_media / app_upload_media chunk
const CONNECT_TIMEOUT_MS = 2500;

export class ToolError extends Error {
  readonly isConflict: boolean;
  constructor(message: string, isConflict = false) {
    super(message);
    this.name = 'ToolError';
    this.isConflict = isConflict;
  }
}

export interface TabbyClientCallbacks {
  onBootPayload: (payload: OpenTabbyPayload) => void;
  onInlinePayload?: (payload: InlinePayload) => void;
  onToolError?: (message: string) => void;
}

export function isSafeHttpUrl(raw: string): boolean {
  try {
    const u = new URL(raw.trim());
    return u.protocol === 'http:' || u.protocol === 'https:';
  } catch {
    return false;
  }
}

function decodeBase64ToBytes(b64: string): Uint8Array {
  const binary = atob(b64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes;
}

function encodeBytesToBase64(bytes: Uint8Array): string {
  const parts: string[] = [];
  const step = 0x8000;
  for (let i = 0; i < bytes.length; i += step) {
    const end = Math.min(i + step, bytes.length);
    let chunk = '';
    for (let j = i; j < end; j++) {
      chunk += String.fromCharCode(bytes[j]);
    }
    parts.push(chunk);
  }
  return btoa(parts.join(''));
}

function extractResultText(result: { content?: Array<{ type: string; text?: string }> }): string {
  if (!Array.isArray(result.content)) return '';
  return result.content
    .filter((block) => block.type === 'text' && typeof block.text === 'string')
    .map((block) => block.text ?? '')
    .join('\n')
    .trim();
}

function parseStructured<T>(result: {
  isError?: boolean;
  structuredContent?: unknown;
  content?: Array<{ type: string; text?: string }>;
}): T {
  const text = extractResultText(result);
  if (result.isError) {
    const msg = text || 'The action could not be completed. Try again.';
    const lower = msg.toLowerCase();
    const isConflict = lower.includes('conflict') || lower.includes('revision');
    throw new ToolError(msg, isConflict);
  }
  if (result.structuredContent && typeof result.structuredContent === 'object') {
    return result.structuredContent as unknown as T;
  }
  if (text) {
    try {
      return JSON.parse(text) as T;
    } catch {
      // Fall through to error below.
    }
  }
  throw new ToolError('Tabby received an empty response from the server. Try refreshing the board.');
}

export class TabbyClient {
  private readonly app: App;
  private connected = false;
  private standalone = false;
  private themePref: ThemePreference = 'system';
  private lastHostContext: McpUiHostContext | undefined;
  private mediaQuery: MediaQueryList | null = null;
  private readonly onMediaQueryChange = (): void => {
    if (this.themePref === 'system' && !this.lastHostContext?.theme) {
      this.applyTheme('system');
    }
  };

  constructor(private readonly callbacks: TabbyClientCallbacks) {
    const version =
      typeof __TABBY_VERSION__ === 'string' && __TABBY_VERSION__
        ? __TABBY_VERSION__
        : '0.0.0';
    this.app = new App({ name: 'Tabby', version }, {}, { autoResize: true });

    if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
      this.mediaQuery = window.matchMedia('(prefers-color-scheme: dark)');
      this.mediaQuery.addEventListener?.('change', this.onMediaQueryChange);
    }
    // Apply resolved theme immediately so `:root[data-theme="dark"|"light"]` is always set at startup.
    this.applyTheme('system');

    // Register notification handlers before app.connect() so no initial payload is missed.
    this.app.ontoolresult = (result) => {
      try {
        const parsed = parseStructured<Record<string, unknown>>(result);
        if (parsed && typeof parsed === 'object') {
          if (parsed.surface === 'plan' && Array.isArray(parsed.cards)) {
            this.callbacks.onInlinePayload?.(parsed as unknown as PlanPayload);
            return;
          }
          if (parsed.surface === 'retro' && Array.isArray(parsed.signals) && Array.isArray(parsed.proposals)) {
            this.callbacks.onInlinePayload?.(parsed as unknown as RetroPayload);
            return;
          }
          if (parsed.surface === 'review' && Array.isArray(parsed.cards)) {
            this.callbacks.onInlinePayload?.(parsed as unknown as ReviewPayload);
            return;
          }
          if (parsed.surface === 'releases' && Array.isArray(parsed.pending)) {
            this.callbacks.onInlinePayload?.(parsed as unknown as ReleasesPayload);
            return;
          }
          if (parsed.surface === 'canvas' && parsed.canvas && typeof parsed.canvas === 'object') {
            this.callbacks.onInlinePayload?.(parsed as unknown as CanvasPayload);
            return;
          }
          if (parsed.board && Array.isArray(parsed.cards)) {
            this.callbacks.onBootPayload(parsed as unknown as OpenTabbyPayload);
          }
        }
      } catch (err) {
        const message = err instanceof Error ? err.message : 'Unable to load board data.';
        this.callbacks.onToolError?.(message);
      }
    };

    this.app.onhostcontextchanged = (ctx) => {
      this.mergeAndApplyHostContext(ctx);
    };
  }

  private mergeAndApplyHostContext(incoming: McpUiHostContext): void {
    const prev = this.lastHostContext;
    const nextTheme = incoming.theme ?? prev?.theme;
    const themeFlipped =
      incoming.theme !== undefined &&
      prev?.theme !== undefined &&
      incoming.theme !== prev.theme;
    const nextStyles =
      incoming.styles !== undefined
        ? incoming.styles
        : themeFlipped
          ? undefined
          : prev?.styles;

    this.lastHostContext = {
      ...(prev ?? {}),
      ...incoming,
      theme: nextTheme,
      styles: nextStyles,
    };
    this.applyTheme(this.themePref);
  }

  applyTheme(pref: ThemePreference): void {
    this.themePref = pref;
    const ctx = this.lastHostContext;
    const osTheme: 'light' | 'dark' = this.mediaQuery?.matches ? 'dark' : 'light';
    // Resolve System mode via hostContext.theme (or OS media query fallback) without injecting
    // host --color-* variables so Tabby always renders in its authentic Cat-Verse Palette B tokens.
    applyThemePreference(pref, {
      root: document.documentElement,
      hostContext: ctx?.theme ? { theme: ctx.theme } : undefined,
      fallbackTheme: osTheme,
    });
  }

  destroy(): void {
    this.mediaQuery?.removeEventListener?.('change', this.onMediaQueryChange);
    this.mediaQuery = null;
  }

  async connect(): Promise<{ connected: boolean; standalone: boolean }> {
    if (typeof window !== 'undefined' && window.self === window.top) {
      this.standalone = true;
      this.connected = false;
      this.applyTheme('system');
      return { connected: false, standalone: true };
    }

    try {
      await Promise.race([
        this.app.connect(),
        new Promise<never>((_resolve, reject) =>
          window.setTimeout(() => reject(new Error('Host handshake timed out')), CONNECT_TIMEOUT_MS),
        ),
      ]);
      this.connected = true;
      this.standalone = false;
      const initialCtx = this.app.getHostContext();
      if (initialCtx) {
        this.mergeAndApplyHostContext(initialCtx);
      }
      return { connected: true, standalone: false };
    } catch {
      this.standalone = true;
      this.connected = false;
      this.applyTheme('system');
      return { connected: false, standalone: true };
    }
  }

  isStandalone(): boolean {
    return this.standalone;
  }

  canOpenLinks(): boolean {
    if (!this.connected) return false;
    const caps = this.app.getHostCapabilities();
    return Boolean(caps?.openLinks);
  }

  canSendMessage(): boolean {
    if (!this.connected) return false;
    const caps = this.app.getHostCapabilities();
    return Boolean(caps?.message);
  }

  canUpdateModelContext(): boolean {
    if (!this.connected) return false;
    const caps = this.app.getHostCapabilities();
    return Boolean(caps?.updateModelContext);
  }

  canPairWithChat(): boolean {
    return this.canSendMessage() || this.canUpdateModelContext();
  }

  async sendMessage(text: string): Promise<void> {
    if (!this.connected) {
      throw new ToolError('Tabby is not connected to a chat host. Reopen from a conversation.');
    }
    const res = await this.app.sendMessage({
      role: 'user',
      content: [{ type: 'text', text }],
    });
    if (res?.isError) {
      throw new ToolError('Could not send your message to chat. Try again or reply directly in chat.');
    }
  }

  async updateModelContext(text: string, label?: string): Promise<void> {
    if (!this.connected) {
      throw new ToolError('Tabby is not connected to a chat host. Open Tabby in the side pane beside a chat.');
    }
    if (!text) {
      await this.app.updateModelContext({ content: [] });
      return;
    }
    const params: Record<string, unknown> = {
      content: [{ type: 'text', text }],
    };
    if (label) {
      params._meta = { 'com.google.antigravity/ui': { label } };
    }
    await this.app.updateModelContext(
      params as unknown as Parameters<App['updateModelContext']>[0],
    );
  }

  reportInlineHeight(height: number): void {
    if (!this.connected || !Number.isFinite(height) || height <= 0) return;
    void this.app.sendSizeChanged({ height: Math.ceil(height) });
  }

  async openExternalLink(rawUrl: string): Promise<boolean> {
    if (!isSafeHttpUrl(rawUrl)) return false;
    if (this.canOpenLinks()) {
      const res = await this.app.openLink({ url: rawUrl.trim() });
      return !res.isError;
    }
    return false;
  }

  private async callTool<T>(name: string, args: Record<string, unknown>): Promise<T> {
    if (!this.connected) {
      throw new ToolError('Tabby is not connected to an MCP host. Reopen Tabby from your host sidebar.');
    }
    const res = await this.app.callServerTool({ name, arguments: args });
    return parseStructured<T>(res);
  }

  openTabby(args: { card_id?: string } = {}): Promise<OpenTabbyPayload> {
    return this.callTool<OpenTabbyPayload>('open_tabby', args);
  }

  appSync(args: {
    since_revision?: number;
    since_settings_revision?: number;
  }): Promise<AppSyncPayload> {
    return this.callTool<AppSyncPayload>('app_sync', args);
  }

  queryCard(cardId: string): Promise<QueryCardPayload> {
    return this.callTool<QueryCardPayload>('tabby_query', {
      view: 'card',
      card_id: cardId,
    });
  }

  queryRuns(cardId?: string, runId?: string): Promise<QueryRunsPayload> {
    const args: Record<string, unknown> = { view: 'runs' };
    if (cardId) args.card_id = cardId;
    if (runId) args.run_id = runId;
    return this.callTool<QueryRunsPayload>('tabby_query', args);
  }

  queryArchivedCards(): Promise<{ cards?: CardSummary[]; total?: number; archived_count?: number }> {
    return this.callTool<{ cards?: CardSummary[]; total?: number; archived_count?: number }>(
      'tabby_query',
      { view: 'board', archived: 'only' },
    );
  }

  mutateCard(args: {
    action:
      | 'create'
      | 'update'
      | 'move'
      | 'reorder'
      | 'archive'
      | 'unarchive'
      | 'archive_column'
      | 'delete'
      | 'clear_column'
      | 'remove_media'
      | 'cancel_run'
      | 'retry_run';
    card_id?: string;
    card_ids?: string[];
    base_revision?: number;
    title?: string;
    description?: string;
    environment?: CardEnvironment;
    tags?: string[];
    depends_on?: string[];
    paired?: boolean;
    column?: string;
    position?: number;
    reason?: string;
    outcome?: ArchiveOutcome;
    media_blob_ids?: string[];
    author?: Author;
    approved?: boolean;
    override_lease?: boolean;
  }): Promise<CardMutationPayload> {
    return this.callTool<CardMutationPayload>('tabby_card', args);
  }

  addNote(args: {
    card_id: string;
    body: string;
    author?: Author;
    run_uri?: string;
    media_blob_ids?: string[];
  }): Promise<NotePayload> {
    return this.callTool<NotePayload>('tabby_note', args);
  }

  config(args: {
    action:
      | 'get'
      | 'update'
      | 'health'
      | 'backup_now'
      | 'restore_backup'
      | 'create_column'
      | 'reorder_columns'
      | 'list_workflows'
      | 'save_workflow'
      | 'delete_workflow'
      | 'list_tags'
      | 'save_tag'
      | 'delete_tag'
      | 'list_prompts'
      | 'save_prompt'
      | 'delete_prompt';
    theme?: ThemePreference;
    show_prompts?: boolean;
    mini_apps?: MiniAppsSettings;
    excluded_release_workspaces?: string[];
    enable_gcs_storage?: boolean;
    storage?: StorageConfig;
    approved?: boolean;
    default_model?: string;
    workspace_roots?: string[];
    locked?: boolean;
    columns?: Column[];
    column?: Column;
    column_position?: number;
    column_ids?: string[];
    workflow_name?: string;
    workflow_title?: string;
    workflow_body?: string;
    tag_name?: string;
    tag_color?: string;
    tag_background?: string;
    tag_description?: string;
    tag_skip_git_gates?: boolean;
    prompt_name?: string;
    prompt_previous_name?: string;
    prompt_body?: string;
  }): Promise<ConfigPayload> {
    return this.callTool<ConfigPayload>('tabby_config', args);
  }

  backupNow(): Promise<ConfigPayload> {
    return this.config({ action: 'backup_now' });
  }

  restoreBackup(): Promise<ConfigPayload> {
    return this.config({ action: 'restore_backup', approved: true });
  }

  savePrompt(input: { name: string; body: string; previous_name?: string }): Promise<ConfigPayload> {
    return this.config({
      action: 'save_prompt',
      prompt_name: input.name,
      prompt_previous_name: input.previous_name,
      prompt_body: input.body,
    });
  }

  deletePrompt(name: string): Promise<ConfigPayload> {
    return this.config({
      action: 'delete_prompt',
      prompt_name: name,
    });
  }

  saveTag(input: {
    name: string;
    color?: string;
    background?: string;
    description?: string;
    skip_git_gates?: boolean;
  }): Promise<ConfigPayload> {
    return this.config({
      action: 'save_tag',
      tag_name: input.name,
      tag_color: input.color,
      tag_background: input.background,
      tag_description: input.description,
      tag_skip_git_gates: Boolean(input.skip_git_gates),
    });
  }

  deleteTag(name: string): Promise<ConfigPayload> {
    return this.config({
      action: 'delete_tag',
      tag_name: name,
    });
  }

  saveWorkflow(input: {
    name: string;
    title?: string;
    body: string;
  }): Promise<ConfigPayload> {
    return this.config({
      action: 'save_workflow',
      workflow_name: input.name,
      workflow_title: input.title,
      workflow_body: input.body,
    });
  }

  deleteWorkflow(name: string): Promise<ConfigPayload> {
    return this.config({
      action: 'delete_workflow',
      workflow_name: name,
    });
  }

  /**
   * Uploads an attachment in sequential 512 KiB chunks via `app_upload_media`
   * and returns the server-verified `MediaRef`.
   */
  async uploadMedia(
    file: File,
    onProgress?: (sentChunks: number, totalChunks: number) => void,
  ): Promise<MediaRef> {
    if (file.size <= 0) {
      throw new ToolError('Cannot upload an empty file. Select a non-empty file.');
    }
    const totalChunks = Math.ceil(file.size / MEDIA_CHUNK_BYTES);

    let uploadId = '';
    for (let chunkIndex = 0; chunkIndex < totalChunks; chunkIndex++) {
      const start = chunkIndex * MEDIA_CHUNK_BYTES;
      const end = Math.min(start + MEDIA_CHUNK_BYTES, file.size);
      const buf = await file.slice(start, end).arrayBuffer();
      const chunkBase64 = encodeBytesToBase64(new Uint8Array(buf));

      const args: Record<string, unknown> = {
        file_name: file.name,
        chunk_index: chunkIndex,
        total_chunks: totalChunks,
        chunk_base64: chunkBase64,
      };
      if (uploadId) {
        args.upload_id = uploadId;
      }

      const res = await this.callTool<UploadMediaPayload>('app_upload_media', args);
      uploadId = res.upload_id;
      onProgress?.(chunkIndex + 1, totalChunks);

      if (chunkIndex === totalChunks - 1) {
        if (!res.done || !res.media?.blob_id) {
          throw new ToolError('Upload completed without server media confirmation. Try again.');
        }
        return res.media;
      }
    }

    throw new ToolError('Upload ended before the final chunk was confirmed. Try again.');
  }

  /**
   * Streams an attached file in chunks via `app_fetch_media` and returns raw bytes.
   * When `maxBytes` is provided, stops once at least `maxBytes` have been read and
   * reports `truncated: true` if the stored blob is larger.
   */
  async fetchMediaBytes(
    blobId: string,
    mimeHint: string,
    signal?: AbortSignal,
    maxBytes?: number,
  ): Promise<{ bytes: Uint8Array; mime: string; totalBytes: number; truncated: boolean }> {
    const chunks: Uint8Array[] = [];
    let offset = 0;
    let totalBytes = 0;
    let mime = mimeHint || 'application/octet-stream';
    let truncated = false;

    for (;;) {
      if (signal?.aborted) {
        throw new Error('Media load cancelled.');
      }
      const remaining =
        maxBytes !== undefined ? Math.max(0, maxBytes - offset) : MEDIA_CHUNK_BYTES;
      if (maxBytes !== undefined && remaining === 0) {
        if (totalBytes > offset) truncated = true;
        break;
      }
      const reqLen = Math.min(MEDIA_CHUNK_BYTES, remaining);
      const res = await this.callTool<FetchMediaPayload>('app_fetch_media', {
        blob_id: blobId,
        offset,
        length: reqLen,
      });
      if (signal?.aborted) {
        throw new Error('Media load cancelled.');
      }
      if (res.mime) mime = res.mime;
      if (res.total_bytes > 0) totalBytes = res.total_bytes;
      if (res.chunk_base64) {
        const bytes = decodeBase64ToBytes(res.chunk_base64);
        if (bytes.byteLength === 0) break;
        chunks.push(bytes);
        offset += bytes.byteLength;
      }
      if (maxBytes !== undefined && offset >= maxBytes && totalBytes > offset) {
        truncated = true;
        break;
      }
      if (res.done || !res.chunk_base64 || (totalBytes > 0 && offset >= totalBytes)) {
        break;
      }
    }

    if (signal?.aborted) {
      throw new Error('Media load cancelled.');
    }
    const merged = new Uint8Array(offset);
    let pos = 0;
    for (const c of chunks) {
      merged.set(c, pos);
      pos += c.byteLength;
    }
    return {
      bytes: merged,
      mime,
      totalBytes: totalBytes || offset,
      truncated,
    };
  }

  /**
   * Streams an attached file in chunks via `app_fetch_media`
   * and returns an object URL (`blob:...`). Caller must revoke via `URL.revokeObjectURL`.
   */
  async fetchMediaBlobUrl(
    blobId: string,
    mimeHint: string,
    signal?: AbortSignal,
    forceMime = false,
  ): Promise<{ url: string; mime: string }> {
    const res = await this.fetchMediaBytes(blobId, mimeHint, signal);
    const mime = forceMime && mimeHint ? mimeHint : res.mime;
    const buf = new ArrayBuffer(res.bytes.byteLength);
    new Uint8Array(buf).set(res.bytes);
    const blob = new Blob([buf], { type: mime });
    return { url: URL.createObjectURL(blob), mime };
  }

  /**
   * Saves an attached file blob to the chosen $HOME-confined directory via `app_save_media`
   * and returns the real saved path on disk.
   */
  saveMedia(blobId: string, fileName?: string, saveDir?: string): Promise<SaveMediaPayload> {
    return this.callTool<SaveMediaPayload>('app_save_media', {
      blob_id: blobId,
      file_name: fileName || undefined,
      save_dir: saveDir || undefined,
    });
  }

  /**
   * Lists subdirectories inside a $HOME-confined folder for the save target picker.
   */
  listDirs(dir?: string): Promise<ListDirsPayload> {
    return this.callTool<ListDirsPayload>('app_list_dirs', {
      dir: dir || undefined,
    });
  }
}

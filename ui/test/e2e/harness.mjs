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

import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const APP_HTML_PATH = path.resolve(__dirname, '../../dist/app.html');

const HOST_PAGE_HTML = `<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>Tabby Test Host</title>
    <style>
      html, body {
        margin: 0;
        padding: 0;
        width: 100%;
        height: 100%;
        overflow: hidden;
        background: transparent;
      }
      #app-frame {
        display: block;
        width: 100%;
        height: 100vh;
        border: 0;
      }
    </style>
  </head>
  <body>
    <iframe id="app-frame" title="Tabby MCP App"></iframe>
    <script>
      window.__hostLog = {
        toolCalls: [],
        messages: [],
        modelContextUpdates: [],
        sizeChanges: [],
        openLinks: [],
      };

      window.mountTabbyHost = function mountTabbyHost(config) {
        const iframe = document.getElementById('app-frame');
        const capabilities = config.hostCapabilities || {
          openLinks: {},
          message: { text: {} },
          updateModelContext: { text: {} },
        };
        const theme = config.theme || 'light';

        if (config.autoResizeIframe) {
          iframe.style.height = (config.initialIframeHeight || 320) + 'px';
        } else {
          iframe.style.height = '100vh';
        }

        function postToApp(payload) {
          if (iframe.contentWindow) {
            iframe.contentWindow.postMessage(payload, '*');
          }
        }

        window.setHostTheme = function setHostTheme(nextTheme) {
          postToApp({
            jsonrpc: '2.0',
            method: 'ui/notifications/host-context-changed',
            params: { theme: nextTheme },
          });
        };

        window.addEventListener('message', async (event) => {
          if (event.source !== iframe.contentWindow) return;
          const msg = event.data;
          if (!msg || typeof msg !== 'object' || msg.jsonrpc !== '2.0') return;

          if (msg.method === 'ui/initialize') {
            postToApp({
              jsonrpc: '2.0',
              id: msg.id,
              result: {
                protocolVersion: '2026-01-26',
                hostInfo: { name: 'TabbyTestHost', version: '1.0.0' },
                hostCapabilities: capabilities,
                hostContext: { theme },
              },
            });
            return;
          }

          if (msg.method === 'ui/notifications/initialized') {
            if (config.initialPayload) {
              postToApp({
                jsonrpc: '2.0',
                method: 'ui/notifications/tool-result',
                params: {
                  structuredContent: config.initialPayload,
                },
              });
            }
            return;
          }

          if (msg.method === 'ui/notifications/size-changed') {
            const params = msg.params || {};
            window.__hostLog.sizeChanges.push(params);
            if (config.autoResizeIframe && typeof params.height === 'number' && params.height > 0) {
              iframe.style.height = Math.ceil(params.height) + 'px';
            }
            return;
          }

          if (msg.method === 'ui/message') {
            const params = msg.params || {};
            const blocks = Array.isArray(params.content) ? params.content : [];
            const text = blocks
              .filter((b) => b && b.type === 'text' && typeof b.text === 'string')
              .map((b) => b.text)
              .join('\\n');
            window.__hostLog.messages.push({ role: params.role, content: blocks, text });
            postToApp({ jsonrpc: '2.0', id: msg.id, result: {} });
            return;
          }

          if (msg.method === 'ui/update-model-context') {
            const params = msg.params || {};
            const blocks = Array.isArray(params.content) ? params.content : [];
            const text = blocks
              .filter((b) => b && b.type === 'text' && typeof b.text === 'string')
              .map((b) => b.text)
              .join('\\n');
            const label = params._meta && params._meta['com.google.antigravity/ui']
              ? params._meta['com.google.antigravity/ui'].label
              : undefined;
            window.__hostLog.modelContextUpdates.push({ content: blocks, text, label });
            postToApp({ jsonrpc: '2.0', id: msg.id, result: {} });
            return;
          }

          if (msg.method === 'ui/open-link') {
            window.__hostLog.openLinks.push({ url: msg.params && msg.params.url });
            postToApp({ jsonrpc: '2.0', id: msg.id, result: {} });
            return;
          }

          if (msg.method === 'tools/call') {
            const name = msg.params && msg.params.name;
            const args = (msg.params && msg.params.arguments) || {};
            window.__hostLog.toolCalls.push({ name, arguments: args });
            try {
              const result = await window.__handleToolCall(name, args);
              postToApp({ jsonrpc: '2.0', id: msg.id, result });
            } catch (err) {
              postToApp({
                jsonrpc: '2.0',
                id: msg.id,
                result: {
                  isError: true,
                  content: [{ type: 'text', text: err && err.message ? err.message : String(err) }],
                },
              });
            }
            return;
          }
        });

        iframe.src = '/app.html';
      };
    </script>
  </body>
</html>`;

/**
 * Starts a local HTTP server serving `/host.html` and the built `ui/dist/app.html`.
 */
export async function startAppServer() {
  const appHtml = fs.readFileSync(APP_HTML_PATH, 'utf8');
  const server = http.createServer((req, res) => {
    const urlPath = (req.url || '/').split('?')[0];
    if (urlPath === '/app.html') {
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' });
      res.end(appHtml);
      return;
    }
    if (urlPath === '/host.html' || urlPath === '/') {
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' });
      res.end(HOST_PAGE_HTML);
      return;
    }
    res.writeHead(404);
    res.end('Not Found');
  });

  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  const baseUrl = `http://127.0.0.1:${address.port}`;
  return {
    baseUrl,
    close: () => new Promise((resolve) => server.close(resolve)),
  };
}

/**
 * Creates a standard deterministic board fixture with columns, cards, details,
 * prompts, tags, media blobs, and stateful tool handlers.
 */
export function createBoardState(overrides = {}) {
  const now = '2026-12-31T12:00:00Z';
  const state = {
    revision: 12,
    settings_revision: 3,
    settings: {
      theme: 'system',
      show_prompts: true,
      ...(overrides.settings || {}),
    },
    board: {
      columns: [
        { id: 'backlog', label: 'Backlog', mode: 'manual' },
        { id: 'ready', label: 'Ready', mode: 'manual' },
        { id: 'in_progress', label: 'In Progress', mode: 'automatic', state: 'play' },
        { id: 'review', label: 'Review', mode: 'manual', requires_approval: true, reject_to: 'ready' },
        { id: 'done', label: 'Done', mode: 'manual', marks_done: true },
      ],
      next_card_num: 110,
      revision: 12,
      locked: true,
      updated_at: now,
    },
    workspaces: [
      { name: 'tabby', path: '/workspace/tabby' },
      { name: 'website', path: '/workspace/website' },
    ],
    workflows: [],
    tags: [
      { name: 'feature', color: '#4a356e', background: '#f0ecfa', description: 'Keep scope tight.' },
      { name: 'bug', color: '#91273d', background: '#fceef1', description: 'Add a regression test.' },
    ],
    prompts: [
      { name: 'Sprint Triage', body: 'Review backlog items and prioritize top 3.' },
      { name: 'Code Review', body: 'Check edge cases, contrast, and error handling.' },
    ],
    cards: [
      {
        id: 'T-101',
        title: 'Ship automated UI tests',
        column: 'review',
        environment: { path: '/workspace/tabby', mode: 'worktree' },
        tags: ['feature'],
        paired: false,
        revision: 4,
        active_run: {
          run_id: 'run-101',
          column_id: 'review',
          backend: 'local',
          claimed_at: now,
          expires_at: '2026-12-31T13:00:00Z',
        },
        created_at: now,
        updated_at: now,
      },
      {
        id: 'T-102',
        title: 'Pair on dark mode tokens',
        column: 'in_progress',
        environment: { path: '/workspace/website', mode: 'git' },
        tags: ['bug'],
        paired: true,
        revision: 2,
        created_at: now,
        updated_at: now,
      },
      {
        id: 'T-103',
        title: 'Refactor sidebar scroll behavior',
        column: 'backlog',
        environment: { path: '/workspace/tabby', mode: 'folder' },
        tags: ['feature'],
        depends_on: ['T-104', 'T-105'],
        blocked_by: ['T-104'],
        paired: false,
        revision: 3,
        created_at: now,
        updated_at: now,
      },
      {
        id: 'T-104',
        title: 'Fix scroll container overflow',
        column: 'ready',
        environment: { path: '/workspace/tabby', mode: 'worktree' },
        tags: ['bug'],
        paired: false,
        revision: 1,
        created_at: now,
        updated_at: now,
      },
      {
        id: 'T-105',
        title: 'Establish theme baseline',
        column: 'done',
        environment: { path: '/workspace/website', mode: 'git' },
        tags: ['feature'],
        paired: false,
        revision: 5,
        created_at: now,
        updated_at: now,
      },
    ],
    cardDetails: {
      'T-101': {
        description: [
          '## Verification Plan',
          '- **Bold check** with `inline_code`',
          '- [Docs link](https://example.com/docs)',
          '',
          '<script>window.__xss = true;</script>',
        ].join('\n'),
        media: [
          {
            blob_id: 'blob-notes-md',
            kind: 'file',
            file_name: 'qa-notes.md',
            mime_type: 'text/markdown',
            size_bytes: 64,
          },
        ],
        events: [],
      },
      'T-102': {
        description: 'Review light and dark palette tokens.',
        media: [],
        events: [],
      },
      'T-103': {
        description: 'Ensure smooth scrolling in narrow panes.',
        media: [],
        events: [],
      },
      'T-104': {
        description: 'Prerequisite for sidebar scroll work.',
        media: [],
        events: [],
      },
      'T-105': {
        description: 'Completed prerequisite card.',
        media: [],
        events: [],
      },
    },
    mediaBlobs: {
      'blob-notes-md': {
        mime: 'text/markdown',
        bytes: Buffer.from('# QA Notes\n\nAll smoke checks verified cleanly.\n', 'utf8'),
      },
    },
    attention: [
      {
        kind: 'approval',
        card_id: 'T-101',
        column_id: 'review',
        title: 'Ship automated UI tests',
        detail: 'Ready for review',
        updated_at: now,
      },
    ],
    live_runs: [
      {
        run_id: 'run-101',
        card_id: 'T-101',
        column_id: 'review',
        started_at: now,
        last_activity_at: now,
        last_message: 'Running verification suite...',
      },
    ],
    ...overrides,
  };

  function buildBootPayload() {
    return {
      backend: 'local',
      settings: state.settings,
      board: state.board,
      cards: state.cards,
      workspaces: state.workspaces,
      workflows: state.workflows,
      tags: state.tags,
      prompts: state.prompts,
      attention: state.attention,
      live_runs: state.live_runs,
      reload_recommended: Boolean(state.reload_recommended),
      revision: state.revision,
      settings_revision: state.settings_revision,
    };
  }

  function handleToolCall(name, args = {}) {
    if (name === 'open_tabby') {
      return { structuredContent: buildBootPayload() };
    }

    if (name === 'app_sync') {
      const changed = (args.since_revision ?? 0) < state.revision;
      const settingsChanged = (args.since_settings_revision ?? 0) < state.settings_revision;
      return {
        structuredContent: {
          changed,
          settings_changed: settingsChanged,
          revision: state.revision,
          settings_revision: state.settings_revision,
          backend: 'local',
          reload_recommended: Boolean(state.reload_recommended),
          settings: state.settings,
          board: state.board,
          cards: state.cards,
          workspaces: state.workspaces,
          workflows: state.workflows,
          tags: state.tags,
          prompts: state.prompts,
          attention: state.attention,
          live_runs: state.live_runs,
        },
      };
    }

    if (name === 'tabby_query') {
      if (args.view === 'card') {
        const summary = state.cards.find((c) => c.id === args.card_id);
        if (!summary) {
          return {
            isError: true,
            content: [{ type: 'text', text: `Card ${args.card_id} not found.` }],
          };
        }
        const detail = state.cardDetails[summary.id] || { description: '', media: [], events: [] };
        return {
          structuredContent: {
            revision: state.revision,
            card: { ...summary, ...detail },
          },
        };
      }
      if (args.view === 'runs') {
        return { structuredContent: { live_runs: state.live_runs } };
      }
    }

    if (name === 'tabby_card') {
      state.revision += 1;
      state.board.revision = state.revision;
      const targetIds = Array.isArray(args.card_ids)
        ? args.card_ids
        : args.card_id
          ? [args.card_id]
          : [];

      if (args.action === 'move') {
        for (const id of targetIds) {
          const card = state.cards.find((c) => c.id === id);
          if (card) {
            card.column = args.column;
            card.revision += 1;
            if (args.override_lease) {
              card.active_run = null;
              state.live_runs = state.live_runs.filter((r) => r.card_id !== id);
            }
          }
          state.attention = state.attention.filter((a) => a.card_id !== id);
        }
        return { structuredContent: { ok: true, revision: state.revision } };
      }

      if (args.action === 'update') {
        const card = state.cards.find((c) => c.id === args.card_id);
        if (card) {
          if (typeof args.title === 'string') card.title = args.title;
          if (typeof args.paired === 'boolean') card.paired = args.paired;
          if (Array.isArray(args.tags)) card.tags = args.tags;
          if (Array.isArray(args.depends_on)) card.depends_on = args.depends_on;
          if (args.environment) card.environment = args.environment;
          card.revision += 1;
          const detail = state.cardDetails[card.id] || { description: '', media: [], events: [] };
          if (typeof args.description === 'string') detail.description = args.description;
          state.cardDetails[card.id] = detail;
        }
        return { structuredContent: { ok: true, revision: state.revision, card } };
      }

      if (args.action === 'cancel_run') {
        const card = state.cards.find((c) => c.id === args.card_id);
        if (card) {
          card.active_run = null;
          card.revision += 1;
        }
        state.live_runs = state.live_runs.filter((r) => r.card_id !== args.card_id);
        return { structuredContent: { ok: true, revision: state.revision, card } };
      }

      if (args.action === 'remove_media') {
        const blobSet = new Set(args.media_blob_ids || []);
        const detail = state.cardDetails[args.card_id];
        if (detail) {
          detail.media = (detail.media || []).filter((m) => !blobSet.has(m.blob_id));
        }
        return { structuredContent: { ok: true, revision: state.revision } };
      }

      return { structuredContent: { ok: true, revision: state.revision } };
    }

    if (name === 'tabby_note') {
      state.revision += 1;
      state.board.revision = state.revision;
      const detail = state.cardDetails[args.card_id];
      const event = {
        id: `ev-${Date.now()}-${state.revision}`,
        card_id: args.card_id,
        author: args.author || 'human',
        kind: 'commented',
        body: args.body || '',
        timestamp: now,
      };
      if (detail) {
        detail.events = [...(detail.events || []), event];
      }
      return { structuredContent: { ok: true, revision: state.revision, event } };
    }

    if (name === 'tabby_config') {
      state.revision += 1;
      state.board.revision = state.revision;
      if (args.action === 'save_prompt') {
        const prev = args.prompt_previous_name;
        const filtered = state.prompts.filter(
          (p) => p.name !== prev && p.name !== args.prompt_name,
        );
        filtered.push({ name: args.prompt_name, body: args.prompt_body });
        state.prompts = filtered;
        return {
          structuredContent: { ok: true, board: state.board, prompts: state.prompts },
        };
      }
      if (args.action === 'delete_prompt') {
        state.prompts = state.prompts.filter((p) => p.name !== args.prompt_name);
        return {
          structuredContent: { ok: true, board: state.board, prompts: state.prompts },
        };
      }
      return { structuredContent: { ok: true, board: state.board } };
    }

    if (name === 'app_fetch_media') {
      const blob = state.mediaBlobs[args.blob_id];
      if (!blob) {
        return {
          isError: true,
          content: [{ type: 'text', text: `Blob ${args.blob_id} not found.` }],
        };
      }
      const offset = args.offset || 0;
      const length = args.length || blob.bytes.byteLength;
      const slice = blob.bytes.subarray(offset, offset + length);
      return {
        structuredContent: {
          blob_id: args.blob_id,
          mime: blob.mime,
          total_bytes: blob.bytes.byteLength,
          offset,
          chunk_base64: slice.toString('base64'),
          done: offset + slice.byteLength >= blob.bytes.byteLength,
        },
      };
    }

    return {
      isError: true,
      content: [{ type: 'text', text: `Unhandled test tool call: ${name}` }],
    };
  }

  return { state, buildBootPayload, handleToolCall };
}

/**
 * Mounts Tabby inside the test host iframe and returns the Playwright FrameLocator
 * and helpers for inspecting host logs and switching host theme.
 */
export async function mountTabbyApp(page, baseUrl, options) {
  await page.exposeFunction('__handleToolCall', async (name, args) => {
    if (!options.onToolCall) {
      throw new Error(`Unexpected tool call: ${name}`);
    }
    return options.onToolCall(name, args);
  });

  await page.goto(`${baseUrl}/host.html`);
  await page.evaluate((cfg) => {
    window.mountTabbyHost(cfg);
  }, {
    initialPayload: options.initialPayload,
    theme: options.theme ?? 'light',
    hostCapabilities: options.hostCapabilities,
    autoResizeIframe: Boolean(options.autoResizeIframe),
    initialIframeHeight: options.initialIframeHeight ?? 320,
  });

  const frame = page.frameLocator('#app-frame');
  return {
    frame,
    getHostLog: () => page.evaluate(() => window.__hostLog),
    setHostTheme: (theme) => page.evaluate((t) => window.setHostTheme(t), theme),
  };
}

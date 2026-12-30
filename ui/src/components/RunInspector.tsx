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

import type { JSX } from 'preact';
import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import type { ConversationEntry, QueryRunsPayload } from '../types';

export type RunInspectorTab = 'conversation' | 'log' | 'prompt';

const STREAM_POLL_MS = 2000;

interface RunInspectorProps {
  cardId: string;
  runId?: string;
  live: boolean;
  activeTab: RunInspectorTab;
  onChangeTab: (tab: RunInspectorTab) => void;
  onFetchDetail: (cardId: string, runId?: string) => Promise<QueryRunsPayload>;
}

function entryLabel(kind: ConversationEntry['kind']): string {
  switch (kind) {
    case 'thought':
      return 'Thinking';
    case 'assistant':
      return 'Assistant';
    case 'tool':
      return 'Tool';
    default:
      return 'System';
  }
}

export function RunInspector({
  cardId,
  runId,
  live,
  activeTab,
  onChangeTab,
  onFetchDetail,
}: RunInspectorProps): JSX.Element {
  const [detail, setDetail] = useState<QueryRunsPayload | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [copiedPrompt, setCopiedPrompt] = useState(false);

  const reqSeqRef = useRef(0);
  const streamRef = useRef<HTMLDivElement>(null);
  const pinnedBottomRef = useRef(true);

  const fetchNow = useCallback(
    async (silent = false) => {
      const seq = ++reqSeqRef.current;
      if (!silent) setLoading(true);
      try {
        const res = await onFetchDetail(cardId, runId);
        if (seq !== reqSeqRef.current) return;
        setDetail(res);
        setError(null);
      } catch (err) {
        if (seq !== reqSeqRef.current) return;
        setError(err instanceof Error ? err.message : 'Unable to load run details.');
      } finally {
        if (seq === reqSeqRef.current) setLoading(false);
      }
    },
    [cardId, runId, onFetchDetail],
  );

  useEffect(() => {
    void fetchNow(false);
  }, [fetchNow]);

  // Live stream polling independent of appSync re-renders.
  useEffect(() => {
    if (!live) return;
    const id = window.setInterval(() => {
      if (document.visibilityState !== 'visible') return;
      void fetchNow(true);
    }, STREAM_POLL_MS);
    return () => window.clearInterval(id);
  }, [live, fetchNow]);

  // Auto-scroll conversation/log stream when pinned near the bottom.
  useEffect(() => {
    const el = streamRef.current;
    if (!el || !pinnedBottomRef.current) return;
    if (activeTab === 'conversation' || activeTab === 'log') {
      el.scrollTop = el.scrollHeight;
    }
  }, [detail, activeTab]);

  const handleScroll = () => {
    const el = streamRef.current;
    if (!el) return;
    pinnedBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 36;
  };

  const handleCopyPrompt = async () => {
    const text = detail?.prompt ?? '';
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      setCopiedPrompt(true);
      window.setTimeout(() => setCopiedPrompt(false), 1800);
    } catch {
      setError('Clipboard copy is blocked in this view. Select the prompt text below and press Cmd+C / Ctrl+C.');
    }
  };

  const conversation = detail?.conversation ?? [];
  const logText = detail?.log?.trim() ?? '';
  const promptText = detail?.prompt?.trim() ?? '';

  return (
    <div class="tabby-live-log-box tabby-run-inspector">
      <div class="tabby-run-inspector-head">
        <div class="tabby-run-inspector-tabs" role="tablist" aria-label="Run diagnostics">
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'conversation'}
            class={`tabby-run-tab${activeTab === 'conversation' ? ' is-active' : ''}`}
            onClick={() => onChangeTab('conversation')}
          >
            {live && <span class="tabby-flow-live-dot" aria-hidden="true" />}
            <span>Conversation</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'prompt'}
            class={`tabby-run-tab${activeTab === 'prompt' ? ' is-active' : ''}`}
            onClick={() => onChangeTab('prompt')}
          >
            <span>Prompt</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'log'}
            class={`tabby-run-tab${activeTab === 'log' ? ' is-active' : ''}`}
            onClick={() => onChangeTab('log')}
          >
            <span>Log</span>
          </button>
        </div>

        <div class="tabby-run-inspector-actions">
          {activeTab === 'prompt' && promptText && (
            <button
              type="button"
              class="tabby-link-btn"
              onClick={() => void handleCopyPrompt()}
            >
              {copiedPrompt ? 'Copied' : 'Copy'}
            </button>
          )}
          <button
            type="button"
            class="tabby-link-btn"
            disabled={loading}
            onClick={() => void fetchNow(false)}
          >
            Refresh
          </button>
        </div>
      </div>

      {error ? (
        <div class="tabby-run-empty">{error}</div>
      ) : loading && !detail ? (
        <div class="tabby-run-empty">Loading run details...</div>
      ) : activeTab === 'conversation' ? (
        <div
          ref={streamRef}
          class="tabby-conv-stream"
          onScroll={handleScroll}
        >
          {conversation.length === 0 ? (
            <div class="tabby-run-empty">
              {live
                ? 'Waiting for agent conversation output...'
                : 'No conversation transcript recorded for this run.'}
            </div>
          ) : (
            conversation.map((entry, idx) => (
              <div key={`${entry.kind}-${idx}`} class={`tabby-conv-entry is-${entry.kind}`}>
                <span class="tabby-conv-badge">{entryLabel(entry.kind)}</span>
                <pre class="tabby-conv-text">{entry.text}</pre>
              </div>
            ))
          )}
        </div>
      ) : activeTab === 'prompt' ? (
        <pre class="tabby-run-log-pre tabby-prompt-pre">
          {promptText || 'No prompt recorded for this run.'}
        </pre>
      ) : (
        <div ref={streamRef} class="tabby-run-log-scroll" onScroll={handleScroll}>
          <pre class="tabby-run-log-pre">
            {logText || 'No run output recorded yet.'}
          </pre>
        </div>
      )}
    </div>
  );
}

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
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import {
  IconArrowRight,
  IconCheck,
  IconClose,
  IconCopy,
  IconDownload,
  IconExpand,
  IconFile,
  IconShrink,
  IconTrash,
} from '../../icons';
import {
  canonicalAttachmentKey,
  type AttachmentGroup,
} from '../../attachments';
import { renderMarkdown } from '../../markdown';
import { isSafeHttpUrl, type TabbyClient } from '../../mcp';
import type { MediaRef } from '../../types';
import { FilterCombobox } from '../FilterCombobox';
import { formatBytes, pauseAllMedia } from './AttachmentsSection';

const MAX_TEXT_PREVIEW_BYTES = 2 * 1024 * 1024; // 2 MiB text preview cap
const MAX_CSV_PREVIEW_ROWS = 500;

type PreviewKind =
  | 'markdown'
  | 'csv'
  | 'html'
  | 'json'
  | 'svg'
  | 'image'
  | 'video'
  | 'audio'
  | 'pdf'
  | 'text'
  | 'binary';

const TEXT_EXTENSIONS = new Set([
  '.txt',
  '.log',
  '.r',
  '.go',
  '.ts',
  '.tsx',
  '.js',
  '.jsx',
  '.mjs',
  '.cjs',
  '.py',
  '.rs',
  '.c',
  '.cc',
  '.cpp',
  '.h',
  '.hpp',
  '.java',
  '.kt',
  '.swift',
  '.rb',
  '.php',
  '.sh',
  '.bash',
  '.zsh',
  '.fish',
  '.sql',
  '.yaml',
  '.yml',
  '.toml',
  '.ini',
  '.cfg',
  '.conf',
  '.env',
  '.xml',
  '.css',
  '.scss',
  '.less',
  '.diff',
  '.patch',
  '.makefile',
  '.dockerfile',
]);

function fileExtension(name: string): string {
  const base = name.trim().toLowerCase();
  const idx = base.lastIndexOf('.');
  return idx >= 0 ? base.slice(idx) : '';
}

function classifyPreviewKind(ref: MediaRef): PreviewKind {
  const ext = fileExtension(ref.file_name);
  const mime = (ref.mime_type || '').toLowerCase();

  if (ext === '.md' || ext === '.markdown' || ext === '.mdx' || mime === 'text/markdown') {
    return 'markdown';
  }
  if (ext === '.csv' || ext === '.tsv' || mime === 'text/csv' || mime === 'text/tab-separated-values') {
    return 'csv';
  }
  if (ext === '.html' || ext === '.htm' || mime === 'text/html') {
    return 'html';
  }
  if (ext === '.json' || mime === 'application/json') {
    return 'json';
  }
  if (ext === '.svg' || mime === 'image/svg+xml') {
    return 'svg';
  }
  if (ref.kind === 'image' || mime.startsWith('image/')) {
    return 'image';
  }
  if (ref.kind === 'video' || mime.startsWith('video/')) {
    return 'video';
  }
  if (ref.kind === 'audio' || mime.startsWith('audio/')) {
    return 'audio';
  }
  if (ext === '.pdf' || mime === 'application/pdf') {
    return 'pdf';
  }
  if (
    TEXT_EXTENSIONS.has(ext) ||
    mime.startsWith('text/') ||
    mime === 'application/xml' ||
    mime === 'application/javascript' ||
    mime === 'application/x-yaml'
  ) {
    return 'text';
  }
  return 'binary';
}

function isLikelyTextBytes(bytes: Uint8Array): boolean {
  const probe = Math.min(bytes.byteLength, 8192);
  let control = 0;
  for (let i = 0; i < probe; i++) {
    const b = bytes[i];
    if (b === 0) return false;
    if (b < 9 || (b > 13 && b < 32)) control++;
  }
  return probe === 0 || control / probe < 0.05;
}

function parseDelimited(raw: string, delimiter: string): { rows: string[][]; totalRows: number } {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = '';
  let inQuotes = false;
  let totalRows = 0;

  const pushRow = () => {
    row.push(field);
    field = '';
    if (row.length === 1 && row[0] === '' && rows.length > 0) {
      row = [];
      return;
    }
    totalRows++;
    if (rows.length < MAX_CSV_PREVIEW_ROWS + 1) {
      rows.push(row);
    }
    row = [];
  };

  for (let i = 0; i < raw.length; i++) {
    const ch = raw[i];
    if (inQuotes) {
      if (ch === '"') {
        if (raw[i + 1] === '"') {
          field += '"';
          i++;
        } else {
          inQuotes = false;
        }
      } else {
        field += ch;
      }
    } else if (ch === '"') {
      inQuotes = true;
    } else if (ch === delimiter) {
      row.push(field);
      field = '';
    } else if (ch === '\r') {
      if (raw[i + 1] === '\n') i++;
      pushRow();
    } else if (ch === '\n') {
      pushRow();
    } else {
      field += ch;
    }
  }
  if (field.length > 0 || row.length > 0) {
    pushRow();
  }
  return { rows, totalRows };
}

interface PreviewState {
  loading: boolean;
  error?: string;
  resolvedKind: PreviewKind;
  text?: string;
  formattedJson?: string;
  blobUrl?: string;
  truncated?: boolean;
  totalBytes?: number;
}

const HTML_NAV_SHIM = `<script>
(function(){
  document.addEventListener('click', function(e) {
    var el = e.target && e.target.closest ? e.target.closest('a[href]') : null;
    if (!el) return;
    var href = (el.getAttribute('href') || '').trim();
    if (!href || href.charAt(0) === '#') return;
    if (/^https?:\\/\\//i.test(href)) {
      e.preventDefault();
      window.parent.postMessage({ type: 'tabby-preview-external', href: href }, '*');
      return;
    }
    if (/^(?:javascript|data|vbscript):/i.test(href)) {
      e.preventDefault();
      return;
    }
    e.preventDefault();
    window.parent.postMessage({ type: 'tabby-preview-navigate', href: href }, '*');
  }, true);
})();
</script>`;

function injectHtmlPreviewBridge(rawHtml: string): string {
  if (!rawHtml) return '';
  const bodyClose = rawHtml.lastIndexOf('</body>');
  if (bodyClose >= 0) {
    return rawHtml.slice(0, bodyClose) + HTML_NAV_SHIM + rawHtml.slice(bodyClose);
  }
  return rawHtml + HTML_NAV_SHIM;
}

function resolveSiblingGroup(href: string, allGroups: AttachmentGroup[]): AttachmentGroup | null {
  const clean = href.split('#')[0].split('?')[0].replace(/^\.?\//, '').trim();
  if (!clean) return null;
  const base = clean.split('/').pop()?.toLowerCase() ?? clean.toLowerCase();
  const exact = allGroups.find((g) => g.fileName.toLowerCase() === clean.toLowerCase());
  if (exact) return exact;
  const byBase = allGroups.find((g) => g.fileName.toLowerCase() === base);
  if (byBase) return byBase;
  const canon = canonicalAttachmentKey(base);
  return allGroups.find((g) => g.key === canon) ?? null;
}

interface AttachmentPreviewModalProps {
  client: TabbyClient;
  group: AttachmentGroup | null;
  allGroups: AttachmentGroup[];
  initialBlobId?: string;
  onSelectGroup: (group: AttachmentGroup) => void;
  onClose: () => void;
  onSaveAs: (ref: MediaRef) => void;
  onDelete?: (group: AttachmentGroup) => void;
  onMarkdownClick: (e: MouseEvent) => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function AttachmentPreviewModal({
  client,
  group,
  allGroups,
  initialBlobId,
  onSelectGroup,
  onClose,
  onSaveAs,
  onDelete,
  onMarkdownClick,
  onNotify,
}: AttachmentPreviewModalProps): JSX.Element {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const iframeRef = useRef<HTMLIFrameElement>(null);
  const [selectedBlobId, setSelectedBlobId] = useState<string>('');
  const [viewMode, setViewMode] = useState<'rendered' | 'source'>('rendered');
  const [copied, setCopied] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [history, setHistory] = useState<AttachmentGroup[]>([]);
  const [state, setState] = useState<PreviewState>({
    loading: false,
    resolvedKind: 'binary',
  });

  useEffect(() => {
    if (!group) {
      setSelectedBlobId('');
      setExpanded(false);
      setHistory([]);
      return;
    }
    const preferred =
      initialBlobId && group.revisions.some((r) => r.blob_id === initialBlobId)
        ? initialBlobId
        : group.latest.blob_id;
    const targetRef =
      group.revisions.find((r) => r.blob_id === preferred) ?? group.latest;
    setSelectedBlobId(preferred);
    setViewMode('rendered');
    setExpanded(classifyPreviewKind(targetRef) === 'video');
    setCopied(false);
  }, [group, initialBlobId]);

  useEffect(() => {
    if (!group) return;
    let lastNoticeAt = 0;
    const notifyThrottled = (message: string) => {
      const now = Date.now();
      if (now - lastNoticeAt < 2000) return;
      lastNoticeAt = now;
      onNotify('info', message);
    };
    const onMessage = (e: MessageEvent) => {
      if (!iframeRef.current || e.source !== iframeRef.current.contentWindow) return;
      const msg = e.data as { type?: string; href?: string } | null;
      if (!msg || typeof msg.href !== 'string') return;
      if (msg.type === 'tabby-preview-navigate') {
        const target = resolveSiblingGroup(msg.href, allGroups);
        if (target) {
          setHistory((prev) => [...prev, group]);
          onSelectGroup(target);
        } else {
          notifyThrottled(`Linked file "${msg.href}" is not attached to this card.`);
        }
      } else if (msg.type === 'tabby-preview-external') {
        const activation = (navigator as Navigator & { userActivation?: { isActive?: boolean } })
          .userActivation;
        if (activation && !activation.isActive) return;
        if (isSafeHttpUrl(msg.href)) {
          void client.openExternalLink(msg.href).then((opened) => {
            if (!opened) {
              notifyThrottled(`External links are disabled in this view. Copy URL: ${msg.href}`);
            }
          });
        }
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [group, allGroups, client, onSelectGroup, onNotify]);

  const activeRef = useMemo<MediaRef | null>(() => {
    if (!group) return null;
    return group.revisions.find((r) => r.blob_id === selectedBlobId) ?? group.latest;
  }, [group, selectedBlobId]);

  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (group && !dlg.open) {
      pauseAllMedia();
      dlg.showModal();
      dlg.focus({ preventScroll: true });
    } else if (!group && dlg.open) {
      pauseAllMedia();
      dlg.close();
    }
  }, [group]);

  useEffect(() => {
    if (!activeRef) {
      setState({ loading: false, resolvedKind: 'binary' });
      return;
    }

    const initialKind = classifyPreviewKind(activeRef);
    const abort = new AbortController();
    let createdBlobUrl: string | undefined;

    const needsText =
      initialKind === 'markdown' ||
      initialKind === 'csv' ||
      initialKind === 'html' ||
      initialKind === 'json' ||
      initialKind === 'text' ||
      initialKind === 'svg';

    const needsBlobUrl =
      initialKind === 'image' ||
      initialKind === 'svg' ||
      initialKind === 'video' ||
      initialKind === 'audio' ||
      initialKind === 'pdf';

    // For unknown extensions classified as binary, probe up to 64 KiB only when small enough
    // to detect UTF-8 text files without extension (e.g. LICENSE, Makefile).
    const probeUnknownText =
      initialKind === 'binary' && activeRef.size_bytes <= MAX_TEXT_PREVIEW_BYTES;

    if (!needsText && !needsBlobUrl && !probeUnknownText) {
      setState({
        loading: false,
        resolvedKind: 'binary',
        totalBytes: activeRef.size_bytes,
      });
      return;
    }

    setState({ loading: true, resolvedKind: initialKind });

    const maxBytes = needsBlobUrl ? undefined : MAX_TEXT_PREVIEW_BYTES;

    void client
      .fetchMediaBytes(activeRef.blob_id, activeRef.mime_type, abort.signal, maxBytes)
      .then(({ bytes, mime, totalBytes, truncated }) => {
        if (abort.signal.aborted) return;

        let resolvedKind = initialKind;
        if (probeUnknownText && isLikelyTextBytes(bytes)) {
          resolvedKind = 'text';
        }

        let text: string | undefined;
        let formattedJson: string | undefined;
        if (
          resolvedKind === 'markdown' ||
          resolvedKind === 'csv' ||
          resolvedKind === 'html' ||
          resolvedKind === 'json' ||
          resolvedKind === 'text' ||
          resolvedKind === 'svg'
        ) {
          text = new TextDecoder('utf-8', { fatal: false }).decode(bytes);
          if (resolvedKind === 'json' && !truncated) {
            try {
              formattedJson = JSON.stringify(JSON.parse(text), null, 2);
            } catch {
              formattedJson = undefined;
            }
          }
        }

        if (needsBlobUrl) {
          const buf = new ArrayBuffer(bytes.byteLength);
          new Uint8Array(buf).set(bytes);
          const blobMime =
            resolvedKind === 'pdf'
              ? 'application/pdf'
              : resolvedKind === 'svg'
                ? 'image/svg+xml'
                : mime || activeRef.mime_type || 'application/octet-stream';
          createdBlobUrl = URL.createObjectURL(new Blob([buf], { type: blobMime }));
        }

        setState({
          loading: false,
          resolvedKind,
          text,
          formattedJson,
          blobUrl: createdBlobUrl,
          truncated,
          totalBytes,
        });
      })
      .catch((err) => {
        if (abort.signal.aborted) return;
        setState({
          loading: false,
          resolvedKind: initialKind,
          error:
            err instanceof Error
              ? err.message
              : `Could not load ${activeRef.file_name}.`,
        });
      });

    return () => {
      abort.abort();
      if (createdBlobUrl) URL.revokeObjectURL(createdBlobUrl);
    };
  }, [client, activeRef]);

  const csvData = useMemo(() => {
    if (state.resolvedKind !== 'csv' || !state.text || !activeRef) return null;
    const ext = fileExtension(activeRef.file_name);
    const delimiter = ext === '.tsv' || activeRef.mime_type === 'text/tab-separated-values' ? '\t' : ',';
    return parseDelimited(state.text, delimiter);
  }, [state.resolvedKind, state.text, activeRef]);

  const hasDualMode =
    state.resolvedKind === 'markdown' ||
    state.resolvedKind === 'csv' ||
    state.resolvedKind === 'html' ||
    state.resolvedKind === 'svg' ||
    (state.resolvedKind === 'json' && Boolean(state.formattedJson));

  const primaryModeLabel =
    state.resolvedKind === 'csv'
      ? 'Table'
      : state.resolvedKind === 'html' || state.resolvedKind === 'svg'
        ? 'Preview'
        : state.resolvedKind === 'json'
          ? 'Formatted'
          : 'Rendered';

  const secondaryModeLabel = state.resolvedKind === 'json' ? 'Raw' : 'Source';

  const handleCopyText = async () => {
    if (!state.text) return;
    try {
      await navigator.clipboard.writeText(state.text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      onNotify('warning', 'Clipboard access is blocked in this view. Select and copy text manually.');
    }
  };

  const revisionOptions = useMemo(() => {
    if (!group || group.revisions.length <= 1) return [];
    const total = group.revisions.length;
    const canonicalLower = group.fileName.trim().toLowerCase();
    return group.revisions.map((r, idx) => {
      const size = formatBytes(r.size_bytes);
      const rawName = (r.file_name || '').trim();
      const suffix =
        rawName && rawName.toLowerCase() !== canonicalLower ? ` · ${rawName}` : '';
      const label =
        idx === 0
          ? `Latest (${size})${suffix}`
          : `Rev ${total - idx} (${size})${suffix}`;
      return { value: r.blob_id, label };
    });
  }, [group]);

  const isInteractiveHtml =
    !state.loading &&
    !state.error &&
    state.resolvedKind === 'html' &&
    viewMode === 'rendered';

  const htmlSrcDoc = useMemo(
    () => (isInteractiveHtml ? injectHtmlPreviewBridge(state.text ?? '') : ''),
    [isInteractiveHtml, state.text],
  );

  return (
    <dialog
      ref={dialogRef}
      tabIndex={-1}
      class={`kit-modal-dialog tabby-preview-dialog${expanded ? ' is-expanded' : isInteractiveHtml ? ' is-wide' : ''}`}
      closedby="any"
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
      onClick={(e) => {
        e.stopPropagation();
        if (e.target === dialogRef.current) onClose();
      }}
    >
      {group && activeRef && (
        <div class="kit-modal-shell tabby-preview-shell">
          <div class="kit-modal-header tabby-preview-header">
            <div class="tabby-preview-title-wrap">
              {history.length > 0 && (
                <button
                  type="button"
                  class="kit-btn tabby-sm-btn"
                  data-kit-tooltip="Return to previous attachment"
                  onClick={() => {
                    const prev = history[history.length - 1];
                    setHistory((h) => h.slice(0, -1));
                    if (prev) onSelectGroup(prev);
                  }}
                >
                  <span style="display:inline-flex;transform:rotate(180deg)"><IconArrowRight size={13} /></span>
                  <span>Back</span>
                </button>
              )}
              <h2 class="kit-modal-title tabby-preview-title" data-kit-tooltip={activeRef.file_name}>
                {activeRef.file_name}
              </h2>
              <span class="tabby-media-size">{formatBytes(activeRef.size_bytes)}</span>
              {revisionOptions.length > 1 && (
                <FilterCombobox
                  value={activeRef.blob_id}
                  options={revisionOptions}
                  placeholder="Revision"
                  ariaLabel="Select attachment revision"
                  compact
                  onChange={(blobId) => {
                    if (blobId) setSelectedBlobId(blobId);
                  }}
                />
              )}
            </div>

            <div class="tabby-preview-controls">
              {hasDualMode && !state.loading && !state.error && (
                <div class="tabby-activity-filter" role="tablist" aria-label="Preview mode">
                  <button
                    type="button"
                    role="tab"
                    aria-selected={viewMode === 'rendered'}
                    class={`tabby-activity-tab${viewMode === 'rendered' ? ' is-active' : ''}`}
                    onClick={() => setViewMode('rendered')}
                  >
                    {primaryModeLabel}
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={viewMode === 'source'}
                    class={`tabby-activity-tab${viewMode === 'source' ? ' is-active' : ''}`}
                    onClick={() => setViewMode('source')}
                  >
                    {secondaryModeLabel}
                  </button>
                </div>
              )}

              {state.text !== undefined && !state.loading && !state.error && (
                <button
                  type="button"
                  class="kit-btn tabby-sm-btn"
                  data-kit-tooltip="Copy file contents"
                  onClick={() => void handleCopyText()}
                >
                  {copied ? <IconCheck size={13} /> : <IconCopy size={13} />}
                  <span>{copied ? 'Copied' : 'Copy'}</span>
                </button>
              )}

              <button
                type="button"
                class="kit-btn tabby-sm-btn"
                data-kit-tooltip="Save a copy to your computer"
                onClick={() => onSaveAs(activeRef)}
              >
                <IconDownload size={13} />
                <span>Save as...</span>
              </button>

              {onDelete && (
                <button
                  type="button"
                  class="kit-btn kit-btn-ghost kit-btn-icon tabby-media-delete-btn"
                  aria-label={`Delete ${activeRef.file_name}`}
                  data-kit-tooltip="Delete attachment"
                  onClick={() => onDelete(group)}
                >
                  <IconTrash size={14} />
                </button>
              )}

              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon"
                aria-label={expanded ? 'Restore preview size' : 'Expand preview'}
                data-kit-tooltip={expanded ? 'Restore size' : 'Expand'}
                onClick={() => setExpanded((v) => !v)}
              >
                {expanded ? <IconShrink size={15} /> : <IconExpand size={15} />}
              </button>

              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon"
                aria-label="Close preview"
                data-kit-tooltip="Close"
                data-kit-tooltip-kbd="Esc"
                onClick={onClose}
              >
                <IconClose size={16} />
              </button>
            </div>
          </div>

          {state.truncated && (
            <div class="tabby-preview-notice" role="status">
              Showing the first {formatBytes(MAX_TEXT_PREVIEW_BYTES)} of{' '}
              {formatBytes(state.totalBytes ?? activeRef.size_bytes)}. Use Save as... for the full file.
            </div>
          )}

          <div class={`tabby-preview-body${isInteractiveHtml ? ' is-flush' : ''}`}>
            {state.loading && (
              <div class="tabby-preview-empty">Loading {activeRef.file_name}...</div>
            )}

            {!state.loading && state.error && (
              <div class="tabby-preview-empty tabby-media-error">{state.error}</div>
            )}

            {!state.loading && !state.error && state.resolvedKind === 'markdown' && (
              viewMode === 'rendered' ? (
                <article
                  class="md tabby-preview-md"
                  onClick={onMarkdownClick}
                  dangerouslySetInnerHTML={{ __html: renderMarkdown(state.text ?? '') }}
                />
              ) : (
                <pre class="tabby-preview-code"><code>{state.text ?? ''}</code></pre>
              )
            )}

            {!state.loading && !state.error && state.resolvedKind === 'csv' && (
              viewMode === 'rendered' && csvData && csvData.rows.length > 0 ? (
                <div class="tabby-preview-csv">
                  {csvData.totalRows > MAX_CSV_PREVIEW_ROWS + 1 && (
                    <p class="tabby-muted-text" style="margin-bottom: 10px;">
                      Showing first {MAX_CSV_PREVIEW_ROWS} of {csvData.totalRows - 1} data rows.
                    </p>
                  )}
                  <div class="md-table-wrap">
                    <table class="md-table">
                      <thead>
                        <tr>
                          {csvData.rows[0].map((col, idx) => (
                            <th key={idx}>{col}</th>
                          ))}
                        </tr>
                      </thead>
                      <tbody>
                        {csvData.rows.slice(1).map((r, rIdx) => (
                          <tr key={rIdx}>
                            {csvData.rows[0].map((_col, cIdx) => (
                              <td key={cIdx}>{r[cIdx] ?? ''}</td>
                            ))}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              ) : (
                <pre class="tabby-preview-code"><code>{state.text ?? ''}</code></pre>
              )
            )}

            {!state.loading && !state.error && state.resolvedKind === 'html' && (
              viewMode === 'rendered' ? (
                <iframe
                  ref={iframeRef}
                  class="tabby-preview-iframe tabby-preview-html-frame"
                  sandbox="allow-scripts"
                  srcDoc={htmlSrcDoc}
                  title={activeRef.file_name}
                />
              ) : (
                <pre class="tabby-preview-code"><code>{state.text ?? ''}</code></pre>
              )
            )}

            {!state.loading && !state.error && state.resolvedKind === 'json' && (
              <pre class="tabby-preview-code">
                <code>
                  {viewMode === 'rendered' && state.formattedJson
                    ? state.formattedJson
                    : (state.text ?? '')}
                </code>
              </pre>
            )}

            {!state.loading && !state.error && state.resolvedKind === 'text' && (
              <pre class="tabby-preview-code"><code>{state.text ?? ''}</code></pre>
            )}

            {!state.loading && !state.error && state.resolvedKind === 'svg' && (
              viewMode === 'rendered' && state.blobUrl ? (
                <div class="tabby-preview-media-wrap">
                  <img
                    class="tabby-preview-img"
                    src={state.blobUrl}
                    alt={activeRef.file_name}
                  />
                </div>
              ) : (
                <pre class="tabby-preview-code"><code>{state.text ?? ''}</code></pre>
              )
            )}

            {!state.loading && !state.error && state.resolvedKind === 'image' && state.blobUrl && (
              <div class="tabby-preview-media-wrap">
                <img
                  class="tabby-preview-img"
                  src={state.blobUrl}
                  alt={activeRef.file_name}
                />
              </div>
            )}

            {!state.loading && !state.error && state.resolvedKind === 'video' && state.blobUrl && (
              <div class="tabby-preview-media-wrap">
                <video
                  class="tabby-preview-video"
                  controls
                  autoPlay
                  controlsList="nofullscreen"
                  playsInline
                  src={state.blobUrl}
                  onPlay={(e) => pauseAllMedia(e.currentTarget)}
                />
              </div>
            )}

            {!state.loading && !state.error && state.resolvedKind === 'audio' && state.blobUrl && (
              <div class="tabby-preview-media-wrap">
                <audio
                  class="tabby-preview-audio"
                  controls
                  src={state.blobUrl}
                  onPlay={(e) => pauseAllMedia(e.currentTarget)}
                />
              </div>
            )}

            {!state.loading && !state.error && state.resolvedKind === 'pdf' && state.blobUrl && (
              <iframe
                class="tabby-preview-iframe tabby-preview-pdf"
                src={state.blobUrl}
                title={activeRef.file_name}
              />
            )}

            {!state.loading && !state.error && state.resolvedKind === 'binary' && (
              <div class="tabby-preview-empty tabby-preview-binary">
                <span class="tabby-media-file-icon" aria-hidden="true">
                  <IconFile size={22} />
                </span>
                <p>
                  In-app preview is not available for{' '}
                  <strong>{activeRef.file_name}</strong> ({activeRef.mime_type || 'binary'}).
                </p>
                <button
                  type="button"
                  class="kit-btn kit-btn-primary tabby-sm-btn"
                  onClick={() => onSaveAs(activeRef)}
                >
                  <IconDownload size={14} />
                  <span>Save as...</span>
                </button>
              </div>
            )}
          </div>
        </div>
      )}
    </dialog>
  );
}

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
  IconAudio,
  IconClose,
  IconDownload,
  IconEye,
  IconFile,
  IconFilm,
  IconFolder,
  IconImage,
  IconPlay,
  IconTrash,
} from '../../icons';
import {
  groupCardAttachments,
  type AttachmentGroup,
} from '../../attachments';
import type { TabbyClient } from '../../mcp';
import type { DirEntry, MediaKind, MediaRef } from '../../types';
import { AttachmentPreviewModal } from './AttachmentPreviewModal';

export { groupCardAttachments, type AttachmentGroup };

export interface PreviewRequest {
  group: AttachmentGroup;
  blobId?: string;
}

interface LoadedMedia {
  ref: MediaRef;
  url?: string;
  mime: string;
  loading: boolean;
  error?: string;
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '';
  const total = Math.round(seconds);
  const mins = Math.floor(total / 60);
  const secs = total % 60;
  return `${mins}:${secs.toString().padStart(2, '0')}`;
}

export function pauseAllMedia(except?: HTMLMediaElement | null): void {
  if (typeof document === 'undefined') return;
  document.querySelectorAll('video, audio').forEach((el) => {
    const media = el as HTMLMediaElement;
    if (media !== except && !media.paused) {
      media.pause();
    }
  });
}

function resolveAttachmentKind(ref: MediaRef): MediaKind {
  if (
    ref.kind === 'image' ||
    ref.kind === 'video' ||
    ref.kind === 'audio' ||
    ref.kind === 'file'
  ) {
    return ref.kind;
  }
  if (ref.mime_type.startsWith('image/')) return 'image';
  if (ref.mime_type.startsWith('video/')) return 'video';
  if (ref.mime_type.startsWith('audio/')) return 'audio';
  return 'file';
}

interface AttachmentsSectionProps {
  client: TabbyClient;
  cardId?: string;
  groups: AttachmentGroup[];
  previewRequest: PreviewRequest | null;
  onPreviewChange: (req: PreviewRequest | null) => void;
  lightboxUrl: string | null;
  onLightboxChange: (url: string | null) => void;
  onDeleteAttachment?: (group: AttachmentGroup) => void;
  onMarkdownClick: (e: MouseEvent) => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
  compact?: boolean;
  hideTitle?: boolean;
  hideGallery?: boolean;
}

export function AttachmentsSection({
  client,
  cardId,
  groups,
  previewRequest,
  onPreviewChange,
  lightboxUrl,
  onLightboxChange,
  onDeleteAttachment,
  onMarkdownClick,
  onNotify,
  compact = false,
  hideTitle = false,
  hideGallery = false,
}: AttachmentsSectionProps): JSX.Element {
  const [mediaMap, setMediaMap] = useState<Record<string, LoadedMedia>>({});
  const [durations, setDurations] = useState<Record<string, string>>({});
  const [expandedHistory, setExpandedHistory] = useState<Set<string>>(new Set());
  const [downloadingIds, setDownloadingIds] = useState<Set<string>>(new Set());
  const [saveTarget, setSaveTarget] = useState<MediaRef | null>(null);
  const [saveDirInput, setSaveDirInput] = useState('');
  const [saveFileName, setSaveFileName] = useState('');
  const [saveHomeDir, setSaveHomeDir] = useState('');
  const [saveParentDir, setSaveParentDir] = useState('');
  const [saveSubdirs, setSaveSubdirs] = useState<DirEntry[]>([]);
  const [saveLoadingDirs, setSaveLoadingDirs] = useState(false);
  const [saveDirError, setSaveDirError] = useState<string | null>(null);
  const [savingFile, setSavingFile] = useState(false);
  const activeBlobUrlsRef = useRef<Map<string, string>>(new Map());
  const inFlightMediaRef = useRef<Map<string, AbortController>>(new Map());
  const mediaRefsRef = useRef<MediaRef[]>([]);
  const lightboxRef = useRef<HTMLDialogElement>(null);
  const saveDialogRef = useRef<HTMLDialogElement>(null);

  const latestRefs = useMemo(() => groups.map((g) => g.latest), [groups]);
  mediaRefsRef.current = latestRefs;

  const mediaBlobKey = useMemo(
    () => latestRefs.map((r) => r.blob_id).sort().join('|'),
    [latestRefs],
  );

  useEffect(() => {
    const dlg = lightboxRef.current;
    if (!dlg) return;
    if (lightboxUrl && !dlg.open) dlg.showModal();
    else if (!lightboxUrl && dlg.open) dlg.close();
  }, [lightboxUrl]);

  // Revoke all active blob: URLs strictly on card switch or drawer unmount.
  useEffect(() => {
    return () => {
      for (const ctrl of inFlightMediaRef.current.values()) ctrl.abort();
      inFlightMediaRef.current.clear();
      for (const url of activeBlobUrlsRef.current.values()) URL.revokeObjectURL(url);
      activeBlobUrlsRef.current.clear();
      setMediaMap({});
      setExpandedHistory(new Set());
      onLightboxChange(null);
      onPreviewChange(null);
    };
  }, [cardId, onLightboxChange, onPreviewChange]);

  // Stream newly-added inline media blobs (image, video, audio) keyed strictly on stable mediaBlobKey.
  // Generic file attachments are fetched on demand when the user opens Preview or Save as...
  useEffect(() => {
    const refs = mediaRefsRef.current;
    if (!cardId || refs.length === 0) return;

    for (const ref of refs) {
      if (resolveAttachmentKind(ref) === 'file') {
        continue;
      }
      if (
        activeBlobUrlsRef.current.has(ref.blob_id) ||
        inFlightMediaRef.current.has(ref.blob_id)
      ) {
        continue;
      }
      const abort = new AbortController();
      inFlightMediaRef.current.set(ref.blob_id, abort);
      setMediaMap((prev) =>
        prev[ref.blob_id]?.url
          ? prev
          : { ...prev, [ref.blob_id]: { ref, mime: ref.mime_type, loading: true } },
      );

      void client
        .fetchMediaBlobUrl(ref.blob_id, ref.mime_type, abort.signal)
        .then(({ url, mime }) => {
          inFlightMediaRef.current.delete(ref.blob_id);
          if (abort.signal.aborted) {
            URL.revokeObjectURL(url);
            return;
          }
          activeBlobUrlsRef.current.set(ref.blob_id, url);
          setMediaMap((prev) => ({
            ...prev,
            [ref.blob_id]: { ref, url, mime, loading: false },
          }));
        })
        .catch((err) => {
          inFlightMediaRef.current.delete(ref.blob_id);
          if (abort.signal.aborted) return;
          const message =
            err instanceof Error ? err.message : 'Unable to load attachment.';
          setMediaMap((prev) => ({
            ...prev,
            [ref.blob_id]: { ref, mime: ref.mime_type, loading: false, error: message },
          }));
        });
    }
  }, [client, cardId, mediaBlobKey]);

  const loadSaveDir = async (dir?: string) => {
    setSaveLoadingDirs(true);
    setSaveDirError(null);
    try {
      const res = await client.listDirs(dir);
      setSaveDirInput(res.current_dir);
      setSaveHomeDir(res.home_dir);
      setSaveParentDir(res.parent_dir ?? '');
      setSaveSubdirs(res.dirs ?? []);
    } catch (err) {
      setSaveDirError(
        err instanceof Error ? err.message : 'Could not open that folder.',
      );
    } finally {
      setSaveLoadingDirs(false);
    }
  };

  useEffect(() => {
    const dlg = saveDialogRef.current;
    if (!dlg) return;
    if (saveTarget) {
      if (!dlg.open) dlg.showModal();
    } else if (dlg.open) {
      dlg.close();
    }
  }, [saveTarget]);

  const handleOpenSaveDialog = (ref: MediaRef) => {
    setSaveTarget(ref);
    setSaveFileName(ref.file_name || 'attachment');
    setSaveDirError(null);
    void loadSaveDir(saveDirInput || undefined);
  };

  const handleConfirmSave = async (e: Event) => {
    e.preventDefault();
    if (!saveTarget || savingFile) return;
    const ref = saveTarget;
    setSavingFile(true);
    setDownloadingIds((prev) => {
      const next = new Set(prev);
      next.add(ref.blob_id);
      return next;
    });
    try {
      const saved = await client.saveMedia(
        ref.blob_id,
        saveFileName.trim() || ref.file_name,
        saveDirInput.trim() || undefined,
      );
      setSaveTarget(null);
      onNotify('success', `Saved to ${saved.saved_path}`);
    } catch (err) {
      setSaveDirError(
        err instanceof Error
          ? err.message
          : `Could not save ${ref.file_name}. Try again.`,
      );
    } finally {
      setSavingFile(false);
      setDownloadingIds((prev) => {
        const next = new Set(prev);
        next.delete(ref.blob_id);
        return next;
      });
    }
  };

  const toggleHistory = (groupKey: string) => {
    setExpandedHistory((prev) => {
      const next = new Set(prev);
      if (next.has(groupKey)) next.delete(groupKey);
      else next.add(groupKey);
      return next;
    });
  };

  const renderVersionToggle = (group: AttachmentGroup) => {
    const revCount = group.revisions.length;
    if (revCount <= 1) return null;
    const isOpen = expandedHistory.has(group.key);
    return (
      <button
        type="button"
        class={`tabby-media-rev-pill tabby-media-rev-toggle${isOpen ? ' is-open' : ''}`}
        aria-expanded={isOpen}
        aria-label={
          isOpen
            ? `Hide older versions of ${group.fileName}`
            : `Show older versions of ${group.fileName}`
        }
        data-kit-tooltip={isOpen ? 'Hide older versions' : 'View older versions'}
        onClick={(e) => {
          e.stopPropagation();
          toggleHistory(group.key);
        }}
      >
        <span>Latest</span>
        <span class="tabby-media-rev-sep" aria-hidden="true">·</span>
        <span>{revCount}v</span>
      </button>
    );
  };

  const renderOlderRevisions = (group: AttachmentGroup) => {
    const total = group.revisions.length;
    if (!expandedHistory.has(group.key) || total <= 1) return null;
    const canonicalLower = group.fileName.trim().toLowerCase();
    return (
      <div
        class="tabby-media-rev-list"
        role="region"
        aria-label={`Older versions of ${group.fileName}`}
      >
        {group.revisions.slice(1).map((ref, idx) => {
          const versionNumber = total - (idx + 1);
          const rawName = (ref.file_name || '').trim();
          const legacyName =
            rawName && rawName.toLowerCase() !== canonicalLower ? rawName : undefined;
          return (
            <div key={ref.blob_id} class="tabby-media-rev-row">
              <button
                type="button"
                class="tabby-media-rev-item"
                onClick={() => {
                  pauseAllMedia();
                  onPreviewChange({ group, blobId: ref.blob_id });
                }}
              >
                <span class="tabby-media-rev-badge">Rev {versionNumber}</span>
                <span class="tabby-media-rev-meta">
                  {legacyName ? `${legacyName} · ` : ''}
                  {formatBytes(ref.size_bytes)}
                </span>
              </button>
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
                aria-label={`Save Rev ${versionNumber} of ${group.fileName}`}
                data-kit-tooltip="Save older version"
                disabled={downloadingIds.has(ref.blob_id)}
                onClick={() => handleOpenSaveDialog(ref)}
              >
                <IconDownload size={12} />
              </button>
            </div>
          );
        })}
      </div>
    );
  };

  return (
    <>
      {!hideGallery && groups.length > 0 && (
        <section
          class={`tabby-proof-section${compact ? ' is-compact' : ''}`}
          aria-label="Attachments"
        >
          {!hideTitle && <h3 class="tabby-drawer-section-title">Attachments</h3>}
          <div class={`tabby-media-grid${compact ? ' is-compact' : ''}`}>
            {groups.map((group) => {
              const ref = group.latest;
              const displayName = group.fileName;
              const kind = resolveAttachmentKind(ref);
              const loaded = mediaMap[ref.blob_id];
              const isDownloading = downloadingIds.has(ref.blob_id);

              if (kind === 'file') {
                if (compact) {
                  return (
                    <div key={group.key} class="tabby-media-file-row-compact">
                      <button
                        type="button"
                        class="tabby-media-file-row-trigger"
                        data-kit-tooltip={`Preview ${displayName}`}
                        onClick={() => onPreviewChange({ group, blobId: ref.blob_id })}
                      >
                        <IconFile size={14} />
                        <span class="tabby-media-file-row-name">{displayName}</span>
                        {group.revisions.length > 1 && (
                          <span class="tabby-media-rev-pill">{group.revisions.length}v</span>
                        )}
                        <span class="tabby-media-size">{formatBytes(ref.size_bytes)}</span>
                      </button>
                      <button
                        type="button"
                        class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
                        aria-label={`Save ${displayName}`}
                        data-kit-tooltip="Save as..."
                        disabled={isDownloading}
                        onClick={() => handleOpenSaveDialog(ref)}
                      >
                        <IconDownload size={13} />
                      </button>
                      {onDeleteAttachment && (
                        <button
                          type="button"
                          class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn tabby-media-delete-btn"
                          aria-label={`Delete ${displayName}`}
                          data-kit-tooltip="Delete attachment"
                          onClick={() => onDeleteAttachment(group)}
                        >
                          <IconTrash size={13} />
                        </button>
                      )}
                    </div>
                  );
                }

                return (
                  <div key={group.key} class="tabby-media-item tabby-media-file-card">
                    <div class="tabby-media-file-top">
                      <button
                        type="button"
                        class="tabby-media-file-body tabby-media-file-trigger"
                        data-kit-tooltip="Click to preview inside Tabby"
                        onClick={() => onPreviewChange({ group, blobId: ref.blob_id })}
                      >
                        <span class="tabby-media-file-icon" aria-hidden="true">
                          <IconFile size={18} />
                        </span>
                        <div class="tabby-media-file-meta">
                          <span class="tabby-media-file-name">{displayName}</span>
                          <span class="tabby-media-file-sub">
                            <span class="tabby-media-size">{formatBytes(ref.size_bytes)}</span>
                          </span>
                        </div>
                      </button>
                      <div class="tabby-media-file-actions">
                        {renderVersionToggle(group)}
                        <button
                          type="button"
                          class="kit-btn tabby-sm-btn"
                          onClick={() => onPreviewChange({ group, blobId: ref.blob_id })}
                        >
                          <IconEye size={13} />
                          <span>Preview</span>
                        </button>
                        <button
                          type="button"
                          class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
                          aria-label={`Save ${displayName}`}
                          data-kit-tooltip="Save as..."
                          disabled={isDownloading}
                          onClick={() => handleOpenSaveDialog(ref)}
                        >
                          <IconDownload size={14} />
                        </button>
                        {onDeleteAttachment && (
                          <button
                            type="button"
                            class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn tabby-media-delete-btn"
                            aria-label={`Delete ${displayName}`}
                            data-kit-tooltip="Delete attachment"
                            onClick={() => onDeleteAttachment(group)}
                          >
                            <IconTrash size={13} />
                          </button>
                        )}
                      </div>
                    </div>
                    {renderOlderRevisions(group)}
                  </div>
                );
              }

              if (kind === 'audio') {
                return (
                  <figure
                    key={group.key}
                    class="tabby-media-item tabby-media-audio-card"
                  >
                    <div class="tabby-media-audio-body">
                      {loaded?.loading && (
                        <div class="tabby-media-placeholder">
                          Loading {displayName}...
                        </div>
                      )}
                      {loaded?.error && (
                        <div class="tabby-media-error">{loaded.error}</div>
                      )}
                      {loaded?.url && (
                        <audio
                          class="tabby-media-audio"
                          controls
                          src={loaded.url}
                          onPlay={(e) => pauseAllMedia(e.currentTarget)}
                        />
                      )}
                    </div>
                    <figcaption class="tabby-media-caption">
                      <IconAudio size={12} />
                      <span data-kit-tooltip={displayName}>{displayName}</span>
                      {renderVersionToggle(group)}
                      <span class="tabby-media-size">{formatBytes(ref.size_bytes)}</span>
                      <button
                        type="button"
                        class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
                        aria-label={`Save ${displayName}`}
                        data-kit-tooltip="Save as..."
                        disabled={isDownloading}
                        onClick={() => handleOpenSaveDialog(ref)}
                      >
                        <IconDownload size={13} />
                      </button>
                      {onDeleteAttachment && (
                        <button
                          type="button"
                          class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn tabby-media-delete-btn"
                          aria-label={`Delete ${displayName}`}
                          data-kit-tooltip="Delete attachment"
                          onClick={() => onDeleteAttachment(group)}
                        >
                          <IconTrash size={13} />
                        </button>
                      )}
                    </figcaption>
                    {renderOlderRevisions(group)}
                  </figure>
                );
              }

              const isVideo = kind === 'video';
              const durationLabel = durations[ref.blob_id];
              return (
                <figure key={group.key} class="tabby-media-item">
                  {loaded?.loading && (
                    <div class="tabby-media-placeholder">
                      Loading {displayName}...
                    </div>
                  )}
                  {loaded?.error && <div class="tabby-media-error">{loaded.error}</div>}
                  {loaded?.url && isVideo && (
                    <button
                      type="button"
                      class="tabby-media-video-btn"
                      aria-label={`Play ${displayName}`}
                      data-kit-tooltip="Click to play video"
                      onClick={() => {
                        pauseAllMedia();
                        onPreviewChange({ group, blobId: ref.blob_id });
                      }}
                    >
                      <video
                        class="tabby-media-video-poster"
                        preload="metadata"
                        muted
                        playsInline
                        src={loaded.url}
                        onLoadedMetadata={(e) => {
                          const label = formatDuration(e.currentTarget.duration);
                          if (label) {
                            setDurations((prev) =>
                              prev[ref.blob_id] === label
                                ? prev
                                : { ...prev, [ref.blob_id]: label },
                            );
                          }
                        }}
                      />
                      <span class="tabby-media-play-badge" aria-hidden="true">
                        <IconPlay size={20} />
                      </span>
                      {durationLabel && (
                        <span class="tabby-media-duration">{durationLabel}</span>
                      )}
                    </button>
                  )}
                  {loaded?.url && !isVideo && (
                    <button
                      type="button"
                      class="tabby-media-img-btn"
                      data-kit-tooltip="Click to preview full size"
                      onClick={() => {
                        pauseAllMedia();
                        onPreviewChange({ group, blobId: ref.blob_id });
                      }}
                    >
                      <img
                        class="tabby-media-img"
                        src={loaded.url}
                        alt={displayName}
                      />
                    </button>
                  )}
                  <figcaption class="tabby-media-caption">
                    {isVideo ? <IconFilm size={12} /> : <IconImage size={12} />}
                    <span data-kit-tooltip={displayName}>{displayName}</span>
                    {renderVersionToggle(group)}
                    <span class="tabby-media-size">{formatBytes(ref.size_bytes)}</span>
                    <button
                      type="button"
                      class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
                      aria-label={`Save ${displayName}`}
                      data-kit-tooltip="Save as..."
                      disabled={isDownloading}
                      onClick={() => handleOpenSaveDialog(ref)}
                    >
                      <IconDownload size={13} />
                    </button>
                    {onDeleteAttachment && (
                      <button
                        type="button"
                        class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn tabby-media-delete-btn"
                        aria-label={`Delete ${displayName}`}
                        data-kit-tooltip="Delete attachment"
                        onClick={() => onDeleteAttachment(group)}
                      >
                        <IconTrash size={13} />
                      </button>
                    )}
                  </figcaption>
                  {renderOlderRevisions(group)}
                </figure>
              );
            })}
          </div>
        </section>
      )}

      <AttachmentPreviewModal
        client={client}
        group={previewRequest?.group ?? null}
        allGroups={groups}
        initialBlobId={previewRequest?.blobId}
        onSelectGroup={(nextGroup) =>
          onPreviewChange({ group: nextGroup, blobId: nextGroup.latest.blob_id })
        }
        onClose={() => {
          pauseAllMedia();
          onPreviewChange(null);
        }}
        onSaveAs={handleOpenSaveDialog}
        onDelete={onDeleteAttachment}
        onMarkdownClick={onMarkdownClick}
        onNotify={onNotify}
      />

      <dialog
        ref={lightboxRef}
        class="kit-modal-dialog tabby-lightbox"
        closedby="any"
        onCancel={(e) => {
          e.preventDefault();
          onLightboxChange(null);
        }}
        onClick={(e) => {
          e.stopPropagation();
          if (e.target === lightboxRef.current) onLightboxChange(null);
        }}
      >
        {lightboxUrl && (
          <div class="tabby-lightbox-inner">
            <button
              type="button"
              class="kit-btn kit-btn-icon tabby-lightbox-close"
              aria-label="Close image preview"
              data-kit-tooltip="Close"
              data-kit-tooltip-kbd="Esc"
              onClick={() => onLightboxChange(null)}
            >
              <IconClose size={16} />
            </button>
            <img
              class="tabby-lightbox-img"
              src={lightboxUrl}
              alt="Full size image preview"
            />
          </div>
        )}
      </dialog>

      <dialog
        ref={saveDialogRef}
        class="kit-modal-dialog"
        closedby="any"
        onCancel={(e) => {
          e.preventDefault();
          if (!savingFile) setSaveTarget(null);
        }}
        onClick={(e) => {
          e.stopPropagation();
          if (e.target === saveDialogRef.current && !savingFile) setSaveTarget(null);
        }}
      >
        {saveTarget && (
          <form class="kit-modal-shell" onSubmit={handleConfirmSave}>
            <div class="kit-modal-header">
              <h2 class="kit-modal-title">Save Attachment</h2>
              <button
                type="button"
                class="kit-btn kit-btn-ghost kit-btn-icon"
                aria-label="Close save dialog"
                data-kit-tooltip="Close"
                data-kit-tooltip-kbd="Esc"
                disabled={savingFile}
                onClick={() => setSaveTarget(null)}
              >
                <IconClose size={16} />
              </button>
            </div>

            <div class="kit-modal-body">
              <div class="kit-field">
                <span class="kit-label">Target folder</span>
                <div class="tabby-save-dialog-nav">
                  <input
                    type="text"
                    class="kit-input"
                    style="flex: 1; min-width: 180px;"
                    value={saveDirInput}
                    disabled={savingFile}
                    placeholder="~/Downloads"
                    onInput={(e) => setSaveDirInput((e.target as HTMLInputElement).value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        void loadSaveDir(saveDirInput);
                      }
                    }}
                  />
                  <button
                    type="button"
                    class="kit-btn tabby-sm-btn"
                    disabled={saveLoadingDirs || savingFile}
                    onClick={() => void loadSaveDir(saveDirInput)}
                  >
                    Open
                  </button>
                </div>
                <div class="tabby-save-dialog-nav">
                  <button
                    type="button"
                    class="kit-btn tabby-sm-btn"
                    disabled={!saveParentDir || saveLoadingDirs || savingFile}
                    onClick={() => void loadSaveDir(saveParentDir)}
                  >
                    Up
                  </button>
                  <button
                    type="button"
                    class="kit-btn tabby-sm-btn"
                    disabled={!saveHomeDir || saveLoadingDirs || savingFile}
                    onClick={() => void loadSaveDir(saveHomeDir)}
                  >
                    Home
                  </button>
                  <button
                    type="button"
                    class="kit-btn tabby-sm-btn"
                    disabled={saveLoadingDirs || savingFile}
                    onClick={() => void loadSaveDir('~/Downloads')}
                  >
                    Downloads
                  </button>
                </div>
              </div>

              {saveDirError && (
                <div class="tabby-inline-error" role="alert">
                  {saveDirError}
                </div>
              )}

              <div class="tabby-save-dir-list" role="list" aria-label="Subfolders">
                {saveLoadingDirs ? (
                  <div class="tabby-save-dir-empty">Loading folders...</div>
                ) : saveSubdirs.length === 0 ? (
                  <div class="tabby-save-dir-empty">No subfolders here.</div>
                ) : (
                  saveSubdirs.map((d) => (
                    <button
                      key={d.path}
                      type="button"
                      class="tabby-save-dir-item"
                      disabled={savingFile}
                      onClick={() => void loadSaveDir(d.path)}
                    >
                      <IconFolder size={14} />
                      <span>{d.name}</span>
                    </button>
                  ))
                )}
              </div>

              <label class="kit-field">
                <span class="kit-label">File name</span>
                <input
                  type="text"
                  class="kit-input"
                  value={saveFileName}
                  disabled={savingFile}
                  required
                  onInput={(e) => setSaveFileName((e.target as HTMLInputElement).value)}
                />
              </label>
            </div>

            <div class="kit-modal-footer">
              <button
                type="button"
                class="kit-btn"
                disabled={savingFile}
                onClick={() => setSaveTarget(null)}
              >
                Cancel
              </button>
              <button
                type="submit"
                class="kit-btn kit-btn-primary"
                disabled={savingFile || !saveDirInput.trim() || !saveFileName.trim()}
              >
                {savingFile ? 'Saving...' : 'Save here'}
              </button>
            </div>
          </form>
        )}
      </dialog>
    </>
  );
}

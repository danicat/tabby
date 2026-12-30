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
import { IconClose, IconFile } from '../../icons';
import type { TabbyClient } from '../../mcp';
import { formatBytes } from './AttachmentsSection';

export interface PendingFileItem {
  id: string;
  file: File;
  previewUrl?: string;
}

let pendingSeq = 0;

export function createPendingItems(
  files: FileList | File[],
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void,
): PendingFileItem[] {
  const out: PendingFileItem[] = [];
  const arr = Array.from(files);
  for (const file of arr) {
    if (file.size === 0) {
      onNotify('warning', `${file.name || 'File'} is empty. Select a non-empty file.`);
      continue;
    }
    const isImage = file.type.startsWith('image/');
    out.push({
      id: `pf-${++pendingSeq}-${file.name}`,
      file,
      previewUrl: isImage ? URL.createObjectURL(file) : undefined,
    });
  }
  return out;
}

export function revokePendingItems(items: PendingFileItem[]): void {
  for (const item of items) {
    if (item.previewUrl) URL.revokeObjectURL(item.previewUrl);
  }
}

export function extractClipboardFiles(e: ClipboardEvent): File[] {
  const list = e.clipboardData?.files;
  if (!list || list.length === 0) return [];
  return Array.from(list);
}

export async function uploadPendingFiles(
  client: TabbyClient,
  items: PendingFileItem[],
  onProgress: (label: string | null) => void,
): Promise<string[] | undefined> {
  if (items.length === 0) return undefined;
  const blobIds: string[] = [];
  for (let idx = 0; idx < items.length; idx++) {
    const item = items[idx];
    const prefix =
      items.length > 1 ? `Uploading ${idx + 1}/${items.length}` : 'Uploading';
    onProgress(`${prefix}...`);
    const uploaded = await client.uploadMedia(item.file, (sent, total) => {
      if (total > 1) {
        onProgress(`${prefix} (${Math.round((sent / total) * 100)}%)...`);
      }
    });
    blobIds.push(uploaded.blob_id);
  }
  onProgress(null);
  return blobIds;
}

interface PendingFilesStripProps {
  items: PendingFileItem[];
  disabled?: boolean;
  onRemove: (id: string) => void;
}

export function PendingFilesStrip({
  items,
  disabled = false,
  onRemove,
}: PendingFilesStripProps): JSX.Element | null {
  if (items.length === 0) return null;
  return (
    <div class="tabby-pending-grid" aria-label="Pending attachments">
      {items.map((item) => (
        <div key={item.id} class="tabby-pending-card">
          {item.previewUrl ? (
            <img
              class="tabby-pending-thumb"
              src={item.previewUrl}
              alt={item.file.name}
            />
          ) : (
            <span class="tabby-pending-icon" aria-hidden="true">
              <IconFile size={15} />
            </span>
          )}
          <div class="tabby-pending-meta">
            <span class="tabby-pending-name" data-kit-tooltip={item.file.name}>
              {item.file.name}
            </span>
            <span class="tabby-media-size">{formatBytes(item.file.size)}</span>
          </div>
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
            aria-label={`Remove ${item.file.name}`}
            disabled={disabled}
            onClick={() => onRemove(item.id)}
          >
            <IconClose size={12} />
          </button>
        </div>
      ))}
    </div>
  );
}

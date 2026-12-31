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
import { IconClose } from '../icons';
import { isSafeHttpUrl, type TabbyClient } from '../mcp';

export function createMarkdownClickHandler(
  client: TabbyClient,
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', text: string) => void,
  onOpenLightbox: (url: string) => void,
): (e: MouseEvent) => void {
  return (e: MouseEvent) => {
    const target = e.target as HTMLElement | null;
    if (!target) return;
    const imgBtn = target.closest<HTMLElement>('[data-lightbox]');
    if (imgBtn) {
      e.preventDefault();
      const src = imgBtn.getAttribute('data-lightbox');
      if (src) onOpenLightbox(src);
      return;
    }
    const anchor = target.closest<HTMLAnchorElement>('a[href]');
    if (anchor) {
      e.preventDefault();
      const href = anchor.getAttribute('href') ?? '';
      if (isSafeHttpUrl(href)) {
        void client
          .openExternalLink(href)
          .then((opened) => {
            if (!opened) {
              onNotify(
                'info',
                `External links are disabled in this view. Copy URL: ${href}`,
              );
            }
          })
          .catch((err) =>
            onNotify(
              'danger',
              err instanceof Error ? err.message : 'Could not open external link.',
            ),
          );
      }
    }
  };
}

export function ImageLightbox({
  url,
  onClose,
}: {
  url: string | null;
  onClose: () => void;
}): JSX.Element | null {
  if (!url) return null;
  return (
    <div
      class="tabby-lightbox-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="Image preview"
      onClick={onClose}
    >
      <img
        src={url}
        alt="Preview"
        class="tabby-lightbox-img"
        onClick={(e) => e.stopPropagation()}
      />
      <button
        type="button"
        class="kit-btn kit-btn-icon tabby-lightbox-close"
        aria-label="Close image preview"
        onClick={onClose}
      >
        <IconClose size={16} />
      </button>
    </div>
  );
}

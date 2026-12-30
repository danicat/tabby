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
import { useEffect, useRef, useState } from 'preact/hooks';
import { IconClose } from '../icons';

export interface ConfirmRequest {
  title: string;
  message: string;
  confirmLabel: string;
  tone?: 'primary' | 'danger';
  onConfirm: () => void | Promise<void>;
}

interface ConfirmDialogProps {
  request: ConfirmRequest | null;
  onClose: () => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function ConfirmDialog({
  request,
  onClose,
  onNotify,
}: ConfirmDialogProps): JSX.Element | null {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (request) {
      setBusy(false);
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [request]);

  if (!request) return null;

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    try {
      await request.onConfirm();
      onClose();
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'The action could not be completed. Try again.',
      );
    } finally {
      setBusy(false);
    }
  };

  return (
    <dialog
      ref={dialogRef}
      class="kit-modal-dialog tabby-confirm-dialog"
      closedby="any"
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onClose();
      }}
      onClick={(e) => {
        if (e.target === dialogRef.current && !busy) {
          onClose();
        }
      }}
    >
      <form class="kit-modal-shell" onSubmit={handleSubmit}>
        <div class="kit-modal-header">
          <h2 class="kit-modal-title">{request.title}</h2>
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon"
            aria-label="Close dialog"
            data-kit-tooltip="Close"
            data-kit-tooltip-kbd="Esc"
            disabled={busy}
            onClick={onClose}
          >
            <IconClose size={16} />
          </button>
        </div>

        <div class="kit-modal-body">
          <p class="tabby-dialog-message">{request.message}</p>
        </div>

        <div class="kit-modal-footer">
          <button type="button" class="kit-btn" disabled={busy} onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            class={
              request.tone === 'danger'
                ? 'kit-btn kit-btn-danger'
                : 'kit-btn kit-btn-primary'
            }
            disabled={busy}
          >
            {busy ? 'Working...' : request.confirmLabel}
          </button>
        </div>
      </form>
    </dialog>
  );
}

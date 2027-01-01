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
import { IconCheck, IconCopy } from '../icons';

export const RELOAD_PLUGIN_COMMAND =
  'agy plugin disable tabby && agy plugin enable tabby';

async function copyText(text: string): Promise<boolean> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through to execCommand fallback in sandboxed frames.
    }
  }
  if (typeof document === 'undefined') return false;
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.opacity = '0';
  document.body.appendChild(textarea);
  textarea.select();
  let copied = false;
  try {
    copied = document.execCommand('copy');
  } catch {
    copied = false;
  }
  document.body.removeChild(textarea);
  return copied;
}

export function activeRunsNote(activeRunCount: number): string {
  if (activeRunCount <= 0) {
    return 'Board is idle — safe to reload now.';
  }
  if (activeRunCount === 1) {
    return '1 active run in progress — wait for it to finish before reloading.';
  }
  return `${activeRunCount} active runs in progress — wait for them to finish before reloading.`;
}

interface ReloadNoticeCardProps {
  activeRunCount: number;
  onNotify?: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function ReloadNoticeCard({
  activeRunCount,
  onNotify,
}: ReloadNoticeCardProps): JSX.Element {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
    };
  }, []);

  const handleCopy = async () => {
    const ok = await copyText(RELOAD_PLUGIN_COMMAND);
    if (ok) {
      setCopied(true);
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(() => setCopied(false), 2000);
      onNotify?.('success', 'Reload command copied.');
    } else {
      onNotify?.('warning', 'Select and copy the reload command manually.');
    }
  };

  return (
    <div
      class={`tabby-reload-card${activeRunCount > 0 ? ' has-active-runs' : ''}`}
      role="status"
      aria-live="polite"
    >
      <div class="tabby-reload-card-header">
        <span
          class={`tabby-reload-dot${activeRunCount > 0 ? ' is-busy' : ''}`}
          aria-hidden="true"
        />
        <span class="tabby-reload-card-title">Update ready — reload plugin</span>
      </div>
      <p class={`tabby-reload-runs-note${activeRunCount > 0 ? ' is-busy' : ''}`}>
        {activeRunsNote(activeRunCount)}
      </p>
      <div class="tabby-reload-cmd-row">
        <code class="tabby-reload-cmd">{RELOAD_PLUGIN_COMMAND}</code>
        <button
          type="button"
          class="kit-btn kit-btn-ghost tabby-reload-copy-btn"
          aria-label="Copy reload command"
          onClick={() => void handleCopy()}
        >
          {copied ? <IconCheck size={13} /> : <IconCopy size={13} />}
          <span>{copied ? 'Copied' : 'Copy'}</span>
        </button>
      </div>
    </div>
  );
}

interface ReloadHeaderIndicatorProps {
  reloadRecommended: boolean;
  activeRunCount: number;
  onNotify?: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function ReloadHeaderIndicator({
  reloadRecommended,
  activeRunCount,
  onNotify,
}: ReloadHeaderIndicatorProps): JSX.Element | null {
  const [open, setOpen] = useState(false);
  const anchorRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!reloadRecommended) {
      setOpen(false);
    }
  }, [reloadRecommended]);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (anchorRef.current && !anchorRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  if (!reloadRecommended) return null;

  const activeLabel =
    activeRunCount === 1
      ? '1 active run'
      : activeRunCount > 1
        ? `${activeRunCount} active runs`
        : '';

  const activeChipLabel = activeRunCount > 0 ? `${activeRunCount} active` : '';

  const tooltip = activeRunCount > 0
    ? `Update ready — reload plugin (${activeLabel} in progress)`
    : 'Update ready — reload plugin (board is idle)';

  return (
    <div class="tabby-reload-anchor" ref={anchorRef}>
      <button
        type="button"
        class={`tabby-reload-pill${activeRunCount > 0 ? ' has-active-runs' : ''}${open ? ' is-open' : ''}`}
        aria-expanded={open}
        aria-haspopup="dialog"
        aria-label={tooltip}
        data-kit-tooltip={tooltip}
        onClick={() => setOpen((v) => !v)}
      >
        <span
          class={`tabby-reload-dot${activeRunCount > 0 ? ' is-busy' : ''}`}
          aria-hidden="true"
        />
        <span>Update ready</span>
        {activeRunCount > 0 && (
          <span class="tabby-reload-runs-chip" aria-label={activeLabel}>
            {activeChipLabel}
          </span>
        )}
      </button>
      {open && (
        <div
          class="tabby-reload-popover"
          role="dialog"
          aria-label="Update ready — reload plugin"
        >
          <ReloadNoticeCard activeRunCount={activeRunCount} onNotify={onNotify} />
        </div>
      )}
    </div>
  );
}

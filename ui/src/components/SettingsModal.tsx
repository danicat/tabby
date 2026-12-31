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
import { IconClose, TabbyLogo } from '../icons';
import type {
  Board,
  DiscoveredWorkspace,
  Settings,
  ThemePreference,
} from '../types';

interface SettingsModalProps {
  open: boolean;
  settings: Settings;
  board: Board | null;
  workspaces: DiscoveredWorkspace[];
  onClose: () => void;
  onSaveSettings: (patch: {
    theme: ThemePreference;
    show_prompts: boolean;
    default_model: string;
    workspace_roots: string[];
  }) => Promise<void>;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function SettingsModal({
  open,
  settings,
  board,
  workspaces,
  onClose,
  onSaveSettings,
  onNotify,
}: SettingsModalProps): JSX.Element | null {
  const dialogRef = useRef<HTMLDialogElement>(null);

  const [theme, setTheme] = useState<ThemePreference>('system');
  const [showPrompts, setShowPrompts] = useState(false);
  const [defaultModel, setDefaultModel] = useState('');
  const [rootsRaw, setRootsRaw] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (open) {
      setTheme(
        settings.theme === 'light' || settings.theme === 'dark'
          ? settings.theme
          : 'system',
      );
      setShowPrompts(Boolean(settings.show_prompts));
      setDefaultModel(board?.default_model ?? '');
      setRootsRaw((board?.workspace_roots ?? []).join('\n'));
      setSaving(false);
      if (!dlg.open) dlg.showModal();
      dlg.focus({ preventScroll: true });
    } else if (dlg.open) {
      dlg.close();
    }
  }, [open, settings, board]);

  if (!open) return null;

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    setSaving(true);
    try {
      const workspaceRoots = rootsRaw
        .split('\n')
        .map((line) => line.trim())
        .filter(Boolean);
      await onSaveSettings({
        theme,
        show_prompts: showPrompts,
        default_model: defaultModel.trim(),
        workspace_roots: workspaceRoots,
      });
      onClose();
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'Could not save settings. Try again.',
      );
    } finally {
      setSaving(false);
    }
  };

  const repoCountLine =
    workspaces.length === 0
      ? 'No repositories detected yet'
      : workspaces.length === 1
        ? '1 repository detected'
        : `${workspaces.length} repositories detected`;

  return (
    <dialog
      ref={dialogRef}
      tabIndex={-1}
      class="kit-settings-dialog tabby-settings-dialog"
      closedby="any"
      aria-label="Settings"
      onCancel={(e) => {
        e.preventDefault();
        if (!saving) onClose();
      }}
      onClick={(e) => {
        if (e.target === dialogRef.current && !saving) onClose();
      }}
    >
      <form class="kit-settings-shell" onSubmit={handleSubmit}>
        <div class="kit-settings-header">
          <div class="tabby-settings-brand">
            <TabbyLogo filterId="tabby-settings-halo" size={20} />
            <h2 class="kit-settings-title">Settings</h2>
          </div>
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon"
            aria-label="Close settings"
            data-kit-tooltip="Close"
            data-kit-tooltip-kbd="Esc"
            disabled={saving}
            onClick={onClose}
          >
            <IconClose size={16} />
          </button>
        </div>

        <div class="kit-settings-body tabby-settings-compact-body">
          <div class="kit-field">
            <span class="kit-label">Theme</span>
            <div
              class="kit-settings-scope-bar tabby-theme-picker"
              role="radiogroup"
              aria-label="Theme"
            >
              {(['system', 'light', 'dark'] as const).map((opt) => (
                <button
                  key={opt}
                  type="button"
                  role="radio"
                  aria-checked={theme === opt}
                  class="kit-settings-scope-btn"
                  disabled={saving}
                  onClick={() => setTheme(opt)}
                >
                  {opt === 'system' ? 'System' : opt === 'light' ? 'Light' : 'Dark'}
                </button>
              ))}
            </div>
          </div>

          <label class="kit-field">
            <span class="kit-label">Default agent model</span>
            <input
              type="text"
              class="kit-input"
              placeholder="Blank uses engine default"
              value={defaultModel}
              disabled={saving}
              onInput={(e) => setDefaultModel((e.target as HTMLInputElement).value)}
            />
          </label>

          <div class="kit-field">
            <label for="cfg-workspace-roots" class="kit-label">
              Workspace roots (one path per line)
            </label>
            <textarea
              id="cfg-workspace-roots"
              class="kit-input tabby-textarea tabby-textarea-fixed"
              rows={3}
              placeholder="~/projects"
              value={rootsRaw}
              disabled={saving}
              onInput={(e) => setRootsRaw((e.target as HTMLTextAreaElement).value)}
            />
            <span class="tabby-muted-text">{repoCountLine}</span>
          </div>

          <label class="tabby-settings-toggle-row">
            <input
              type="checkbox"
              class="tabby-inline-checkbox"
              checked={showPrompts}
              disabled={saving}
              onChange={(e) => setShowPrompts((e.target as HTMLInputElement).checked)}
            />
            <span class="tabby-settings-toggle-copy">
              <span class="kit-label">Show Prompts tab</span>
              <span class="tabby-muted-text">
                Show the reusable Prompts drawer in Tabby and the Side Pane.
              </span>
            </span>
          </label>
        </div>

        <div class="kit-settings-footer">
          <button type="button" class="kit-btn" disabled={saving} onClick={onClose}>
            Cancel
          </button>
          <button type="submit" class="kit-btn kit-btn-primary" disabled={saving}>
            {saving ? 'Saving...' : 'Save'}
          </button>
        </div>
      </form>
    </dialog>
  );
}

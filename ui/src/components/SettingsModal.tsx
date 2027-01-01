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
import { ReloadNoticeCard } from './ReloadIndicator';
import type {
  Board,
  DiscoveredWorkspace,
  MiniAppsSettings,
  Settings,
  StorageConfig,
  StorageMode,
  StorageStatus,
  ThemePreference,
} from '../types';

interface MiniAppOption {
  id: string;
  label: string;
  description: string;
}

const REGISTERED_MINI_APPS: readonly MiniAppOption[] = [
  {
    id: 'tabby_plan',
    label: 'Sprint Planner',
    description: 'Organize Backlog, Ready, and Discuss cards directly in chat.',
  },
  {
    id: 'tabby_review',
    label: 'Review',
    description: 'Approve, reject with a reason, or discuss pending cards directly in chat.',
  },
  {
    id: 'tabby_retro',
    label: 'Retrospective',
    description: 'Review friction signals and apply, discuss, or skip retro proposals directly in chat.',
  },
  {
    id: 'tabby_releases',
    label: 'Releases',
    description: 'Inspect Pending, In Progress, and Released Git snapshots and queue version bumps in chat.',
  },
  {
    id: 'tabby_canvas',
    label: 'Canvas',
    description: 'Render flexible A2UI v1.0 inline surfaces with cards, charts, SVG diagrams, disclosures, forms, and decisions in chat.',
  },
];

interface SettingsModalProps {
  open: boolean;
  settings: Settings;
  storage: StorageStatus;
  reloadRecommended: boolean;
  activeRunCount: number;
  board: Board | null;
  workspaces: DiscoveredWorkspace[];
  onClose: () => void;
  onSaveSettings: (patch: {
    theme: ThemePreference;
    show_prompts: boolean;
    mini_apps: MiniAppsSettings;
    excluded_release_workspaces: string[];
    enable_gcs_storage: boolean;
    default_model?: string;
    workspace_roots?: string[];
    storage?: StorageConfig;
  }) => Promise<void>;
  onBackupNow: () => Promise<void>;
  onRestoreBackup: () => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

function formatSyncTime(iso?: string): string {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  return dt.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

function syncStateLabel(state: string): string {
  switch (state) {
    case 'synced':
      return 'Synced';
    case 'syncing':
      return 'Syncing...';
    case 'pending':
      return 'Pending sync';
    case 'connected':
      return 'Connected';
    case 'error':
      return 'Sync error';
    default:
      return 'Local only';
  }
}

export function SettingsModal({
  open,
  settings,
  storage,
  reloadRecommended,
  activeRunCount,
  board,
  workspaces,
  onClose,
  onSaveSettings,
  onBackupNow,
  onRestoreBackup,
  onNotify,
}: SettingsModalProps): JSX.Element | null {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const wasOpenRef = useRef(false);

  const [theme, setTheme] = useState<ThemePreference>('system');
  const [showPrompts, setShowPrompts] = useState(false);
  const [enableGCSStorage, setEnableGCSStorage] = useState(false);
  const [miniAppsEnabled, setMiniAppsEnabled] = useState(true);
  const [miniAppStates, setMiniAppStates] = useState<Record<string, boolean>>({});
  const [excludedReleaseWS, setExcludedReleaseWS] = useState<string[]>([]);
  const [newExcludedWS, setNewExcludedWS] = useState('');
  const [defaultModel, setDefaultModel] = useState('');
  const [rootsRaw, setRootsRaw] = useState('');
  const [storageMode, setStorageMode] = useState<StorageMode>('local');
  const [gcsBucket, setGcsBucket] = useState('');
  const [gcsPrefix, setGcsPrefix] = useState('tabby');
  const [saving, setSaving] = useState(false);
  const [backingUp, setBackingUp] = useState(false);

  useEffect(() => {
    if (!open) {
      wasOpenRef.current = false;
      const dlg = dialogRef.current;
      if (dlg?.open) dlg.close();
      return;
    }
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (!wasOpenRef.current) {
      setTheme(
        settings.theme === 'light' || settings.theme === 'dark'
          ? settings.theme
          : 'system',
      );
      setShowPrompts(Boolean(settings.show_prompts));
      setEnableGCSStorage(Boolean(settings.enable_gcs_storage) || storage.mode !== 'local');
      setMiniAppsEnabled(settings.mini_apps?.enabled ?? true);
      const nextApps: Record<string, boolean> = {};
      for (const app of REGISTERED_MINI_APPS) {
        nextApps[app.id] = settings.mini_apps?.apps?.[app.id] ?? true;
      }
      if (settings.mini_apps?.apps) {
        for (const [id, enabled] of Object.entries(settings.mini_apps.apps)) {
          if (!(id in nextApps)) {
            nextApps[id] = enabled;
          }
        }
      }
      setMiniAppStates(nextApps);
      setExcludedReleaseWS(settings.excluded_release_workspaces ?? []);
      setNewExcludedWS('');
      setDefaultModel(board?.default_model ?? '');
      setRootsRaw((board?.workspace_roots ?? []).join('\n'));
      setStorageMode(storage.mode || 'local');
      setGcsBucket(storage.bucket ?? settings.storage?.bucket ?? '');
      setGcsPrefix(storage.prefix || settings.storage?.prefix || 'tabby');
      setSaving(false);
      setBackingUp(false);
      if (!dlg.open) dlg.showModal();
      dlg.focus({ preventScroll: true });
      wasOpenRef.current = true;
    }
  }, [open, settings, storage, board]);

  if (!open) return null;

  const busy = saving || backingUp;

  const miniAppOptions: MiniAppOption[] = [...REGISTERED_MINI_APPS];
  for (const id of Object.keys(miniAppStates)) {
    if (!miniAppOptions.some((opt) => opt.id === id)) {
      miniAppOptions.push({
        id,
        label: id,
        description: 'Inline chat mini-app.',
      });
    }
  }

  const appendExcludedWS = () => {
    const trimmed = newExcludedWS.trim();
    if (!trimmed) return;
    if (!excludedReleaseWS.some((w) => w.toLowerCase() === trimmed.toLowerCase())) {
      setExcludedReleaseWS((prev) => [...prev, trimmed]);
    }
    setNewExcludedWS('');
  };

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    const effectiveMode: StorageMode = enableGCSStorage ? storageMode : 'local';
    const trimmedBucket = gcsBucket.trim();
    const trimmedPrefix = gcsPrefix.trim().replace(/^\/+|\/+$/g, '');
    const preservedEndpoint = (storage.endpoint ?? settings.storage?.endpoint ?? '').trim().replace(/\/+$/, '');

    if ((effectiveMode === 'backup' || effectiveMode === 'remote') && !trimmedBucket) {
      onNotify('warning', 'Enter a Google Cloud Storage bucket name before saving.');
      return;
    }

    const pendingExcluded = newExcludedWS.trim();
    const finalExcludedReleaseWS =
      pendingExcluded &&
      !excludedReleaseWS.some((w) => w.toLowerCase() === pendingExcluded.toLowerCase())
        ? [...excludedReleaseWS, pendingExcluded]
        : excludedReleaseWS;

    const storageChanged =
      effectiveMode !== (storage.mode || 'local') ||
      (effectiveMode !== 'local' && trimmedBucket !== (storage.bucket ?? '')) ||
      (effectiveMode !== 'local' && (trimmedPrefix || 'tabby') !== (storage.prefix || 'tabby'));

    setSaving(true);
    try {
      const trimmedModel = defaultModel.trim();
      const workspaceRoots = rootsRaw
        .split('\n')
        .map((line) => line.trim())
        .filter(Boolean);
      const origModel = (board?.default_model ?? '').trim();
      const origRoots = board?.workspace_roots ?? [];
      const modelChanged = trimmedModel !== origModel;
      const rootsChanged =
        workspaceRoots.length !== origRoots.length ||
        workspaceRoots.some((r, idx) => r !== origRoots[idx]);
      const miniApps: MiniAppsSettings = {
        enabled: miniAppsEnabled,
        apps: miniAppStates,
      };

      await onSaveSettings(
        storageChanged
          ? {
              theme,
              show_prompts: showPrompts,
              mini_apps: miniApps,
              excluded_release_workspaces: finalExcludedReleaseWS,
              enable_gcs_storage: enableGCSStorage,
              default_model: modelChanged ? trimmedModel : undefined,
              workspace_roots: rootsChanged ? workspaceRoots : undefined,
              storage: {
                mode: effectiveMode,
                bucket: trimmedBucket || undefined,
                prefix: trimmedPrefix || undefined,
                endpoint: preservedEndpoint || undefined,
              },
            }
          : {
              theme,
              show_prompts: showPrompts,
              mini_apps: miniApps,
              excluded_release_workspaces: finalExcludedReleaseWS,
              enable_gcs_storage: enableGCSStorage,
              default_model: trimmedModel,
              workspace_roots: workspaceRoots,
            },
      );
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

  const handleBackupClick = async () => {
    setBackingUp(true);
    try {
      await onBackupNow();
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'Could not back up to Google Cloud Storage.',
      );
    } finally {
      setBackingUp(false);
    }
  };

  const handleRestoreClick = () => {
    onClose();
    onRestoreBackup();
  };

  const repoCountLine =
    workspaces.length === 0
      ? 'No repositories detected yet'
      : workspaces.length === 1
        ? '1 repository detected'
        : `${workspaces.length} repositories detected`;

  const modeHint =
    storageMode === 'backup'
      ? 'Keep fast local files and mirror changes to Google Cloud Storage. Restores automatically on an empty board.'
      : storageMode === 'remote'
        ? 'Read and write shared board state directly in Google Cloud Storage. Seeds an empty prefix from local files, or joins an existing remote board.'
        : 'Store board files on this machine only. Switching from Remote snapshots the latest remote board to local disk.';

  const activeTarget = storage.bucket
    ? `gs://${storage.bucket}/${storage.prefix || 'tabby'}`
    : '';
  const lastSyncStr = formatSyncTime(storage.last_synced_at);

  return (
    <dialog
      ref={dialogRef}
      tabIndex={-1}
      class="kit-settings-dialog tabby-settings-dialog"
      closedby="any"
      aria-label="Settings"
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onClose();
      }}
      onClick={(e) => {
        if (e.target === dialogRef.current && !busy) onClose();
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
            disabled={busy}
            onClick={onClose}
          >
            <IconClose size={16} />
          </button>
        </div>

        <div class="kit-settings-body tabby-settings-compact-body">
          {reloadRecommended && (
            <ReloadNoticeCard activeRunCount={activeRunCount} onNotify={onNotify} />
          )}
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
                  disabled={busy}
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
              disabled={busy}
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
              disabled={busy}
              onInput={(e) => setRootsRaw((e.target as HTMLTextAreaElement).value)}
            />
            <span class="tabby-muted-text">{repoCountLine}</span>
          </div>

          <label class="tabby-settings-toggle-row">
            <input
              type="checkbox"
              class="tabby-inline-checkbox"
              checked={enableGCSStorage}
              disabled={busy}
              onChange={(e) => {
                const checked = (e.target as HTMLInputElement).checked;
                setEnableGCSStorage(checked);
                if (!checked) {
                  setStorageMode('local');
                }
              }}
            />
            <span class="tabby-settings-toggle-copy">
              <span class="kit-label">Enable Google Cloud Storage</span>
              <span class="tabby-muted-text">
                Show Google Cloud Storage backup and shared remote board options.
              </span>
            </span>
          </label>

          {enableGCSStorage && (
            <div class="tabby-storage-section">
              <div class="kit-field">
                <span class="kit-label">Storage backend</span>
                <div
                  class="kit-settings-scope-bar tabby-storage-mode-picker"
                  role="radiogroup"
                  aria-label="Storage backend"
                >
                  {(
                    [
                      ['local', 'Local'],
                      ['backup', 'GCS Backup'],
                      ['remote', 'GCS Remote'],
                    ] as const
                  ).map(([mode, label]) => (
                    <button
                      key={mode}
                      type="button"
                      role="radio"
                      aria-checked={storageMode === mode}
                      class="kit-settings-scope-btn"
                      disabled={busy}
                      onClick={() => setStorageMode(mode)}
                    >
                      {label}
                    </button>
                  ))}
                </div>
                <span class="tabby-muted-text">{modeHint}</span>
              </div>

              {(storageMode === 'backup' || storageMode === 'remote') && (
                <div class="tabby-storage-fields">
                  <div class="tabby-edit-grid">
                    <label class="kit-field">
                      <span class="kit-label">GCS bucket</span>
                      <input
                        type="text"
                        class="kit-input"
                        placeholder="my-tabby-bucket"
                        value={gcsBucket}
                        disabled={busy}
                        onInput={(e) => setGcsBucket((e.target as HTMLInputElement).value)}
                      />
                    </label>
                    <label class="kit-field">
                      <span class="kit-label">Object prefix</span>
                      <input
                        type="text"
                        class="kit-input"
                        placeholder="tabby"
                        value={gcsPrefix}
                        disabled={busy}
                        onInput={(e) => setGcsPrefix((e.target as HTMLInputElement).value)}
                      />
                    </label>
                  </div>
                </div>
              )}

              {storage.mode !== 'local' && (
                <div class="tabby-storage-status-card">
                  <div class="tabby-storage-status-row">
                    <span class={`tabby-storage-dot is-${storage.sync_state || 'synced'}`} aria-hidden="true" />
                    <strong class="tabby-storage-status-state">
                      {syncStateLabel(storage.sync_state)}
                    </strong>
                    {lastSyncStr && (
                      <span class="tabby-muted-text">Last synced {lastSyncStr}</span>
                    )}
                  </div>
                  {activeTarget && (
                    <div class="tabby-storage-target">{activeTarget}</div>
                  )}
                  {storage.last_error && (
                    <div class="tabby-storage-error">{storage.last_error}</div>
                  )}
                  {storage.mode === 'backup' && (
                    <div class="tabby-storage-actions">
                      <button
                        type="button"
                        class="kit-btn"
                        disabled={busy}
                        onClick={() => void handleBackupClick()}
                      >
                        {backingUp ? 'Backing up...' : 'Back up now'}
                      </button>
                      <button
                        type="button"
                        class="kit-btn"
                        disabled={busy}
                        onClick={handleRestoreClick}
                      >
                        Restore from GCS
                      </button>
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          <label class="tabby-settings-toggle-row">
            <input
              type="checkbox"
              class="tabby-inline-checkbox"
              checked={showPrompts}
              disabled={busy}
              onChange={(e) => setShowPrompts((e.target as HTMLInputElement).checked)}
            />
            <span class="tabby-settings-toggle-copy">
              <span class="kit-label">Show Prompts tab</span>
              <span class="tabby-muted-text">
                Show the reusable Prompts drawer in Tabby and the Side Pane.
              </span>
            </span>
          </label>

          <div class="kit-field tabby-settings-miniapps">
            <span class="kit-label">Inline mini-apps</span>
            <label class="tabby-settings-toggle-row">
              <input
                type="checkbox"
                class="tabby-inline-checkbox"
                checked={miniAppsEnabled}
                disabled={saving}
                onChange={(e) => setMiniAppsEnabled((e.target as HTMLInputElement).checked)}
              />
              <span class="tabby-settings-toggle-copy">
                <span class="kit-label">Enable inline mini-apps</span>
                <span class="tabby-muted-text">
                  Show interactive mini-apps in chat. Turn off to use plain text or an external canvas.
                </span>
              </span>
            </label>
            <div
              class={`tabby-settings-miniapps-list${miniAppsEnabled ? '' : ' is-disabled'}`}
              role="group"
              aria-label="Individual inline mini-apps"
            >
              {miniAppOptions.map((app) => (
                <label key={app.id} class="tabby-settings-toggle-row tabby-settings-subtoggle-row">
                  <input
                    type="checkbox"
                    class="tabby-inline-checkbox"
                    checked={miniAppStates[app.id] ?? true}
                    disabled={saving || !miniAppsEnabled}
                    onChange={(e) => {
                      const checked = (e.target as HTMLInputElement).checked;
                      setMiniAppStates((prev) => ({ ...prev, [app.id]: checked }));
                    }}
                  />
                  <span class="tabby-settings-toggle-copy">
                    <span class="kit-label">{app.label}</span>
                    <span class="tabby-muted-text">{app.description}</span>
                  </span>
                </label>
              ))}
            </div>
          </div>

          <div class="kit-field tabby-settings-excluded-releases">
            <span class="kit-label">Hidden release repositories</span>
            <span class="tabby-muted-text">
              Repositories hidden from the Releases Portfolio Pending and Released lists.
            </span>
            {excludedReleaseWS.length === 0 ? (
              <span class="tabby-muted-text">No hidden repositories.</span>
            ) : (
              <ul class="tabby-settings-excluded-list" role="list">
                {excludedReleaseWS.map((ws) => (
                  <li key={ws} class="tabby-settings-excluded-item">
                    <span class="tabby-settings-excluded-name">{ws}</span>
                    <button
                      type="button"
                      class="kit-btn kit-btn-ghost tabby-settings-unhide-btn"
                      disabled={busy}
                      onClick={() =>
                        setExcludedReleaseWS((prev) => prev.filter((item) => item !== ws))
                      }
                    >
                      Unhide
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <div class="tabby-settings-excluded-add">
              <input
                type="text"
                class="kit-input"
                placeholder="Repository name or path to hide"
                aria-label="Hide repository from Releases"
                value={newExcludedWS}
                disabled={busy}
                onInput={(e) => setNewExcludedWS((e.target as HTMLInputElement).value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    appendExcludedWS();
                  }
                }}
              />
              <button
                type="button"
                class="kit-btn"
                disabled={busy || !newExcludedWS.trim()}
                onClick={appendExcludedWS}
              >
                Hide
              </button>
            </div>
          </div>
        </div>

        <div class="kit-settings-footer">
          <button type="button" class="kit-btn" disabled={busy} onClick={onClose}>
            Cancel
          </button>
          <button type="submit" class="kit-btn kit-btn-primary" disabled={busy}>
            {saving ? 'Saving...' : 'Save'}
          </button>
        </div>
      </form>
    </dialog>
  );
}

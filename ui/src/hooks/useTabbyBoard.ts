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

import {
  createToastRegion,
  initKitTooltips,
  type ToastRegionHandle,
  type ToastTone,
} from '@danicat/mcp-app-kit-ui';
import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ConfirmRequest } from '../components/ConfirmDialog';
import type { WorkspaceOption } from '../components/FilterBar';
import { TabbyClient } from '../mcp';
import {
  workspaceBasename,
  type ArchiveOutcome,
  type AttentionItem,
  type Board,
  type Card,
  type CardEnvironment,
  type CardSummary,
  type Column,
  type ColumnState,
  type DiscoveredWorkspace,
  type InlinePayload,
  type LiveRun,
  type MiniAppsSettings,
  type OpenTabbyPayload,
  type PromptDef,
  type QueryRunsPayload,
  type Settings,
  type StorageConfig,
  type StorageStatus,
  type TagDef,
  type ThemePreference,
  type Workflow,
} from '../types';

const SYNC_INTERVAL_MS = 3000;

function normalizeTheme(raw?: string): ThemePreference {
  if (raw === 'light' || raw === 'dark') return raw;
  return 'system';
}

function storageIdentity(st?: StorageStatus): string {
  if (!st) return 'local|||';
  return `${st.mode}|${st.bucket ?? ''}|${st.prefix ?? ''}|${st.endpoint ?? ''}`;
}

function resolveRejectTarget(board: Board, fromColId: string): Column | null {
  const fromIdx = board.columns.findIndex((c) => c.id === fromColId);
  if (fromIdx < 0) return null;
  const col = board.columns[fromIdx];
  if (col.reject_to) {
    const explicit = board.columns.find((c) => c.id === col.reject_to);
    if (explicit) return explicit;
  }
  for (let i = fromIdx - 1; i >= 0; i--) {
    if (board.columns[i].mode === 'manual') return board.columns[i];
  }
  return fromIdx > 0 ? board.columns[fromIdx - 1] : null;
}

export interface UseTabbyBoardOptions {
  pauseSync: boolean;
  onRequestConfirm: (req: ConfirmRequest) => void;
  onColumnDeleted: () => void;
}

export function useTabbyBoard({
  pauseSync,
  onRequestConfirm,
  onColumnDeleted,
}: UseTabbyBoardOptions) {
  const [phase, setPhase] = useState<'connecting' | 'standalone' | 'ready'>('connecting');
  const [bootError, setBootError] = useState<string | null>(null);
  const [syncError, setSyncError] = useState<string | null>(null);

  const [settings, setSettings] = useState<Settings>({ theme: 'system' });
  const [storage, setStorage] = useState<StorageStatus>({
    mode: 'local',
    sync_state: 'local',
  });
  const [reloadRecommended, setReloadRecommended] = useState(false);
  const [inlinePayload, setInlinePayload] = useState<InlinePayload | null>(null);
  const [board, setBoard] = useState<Board | null>(null);
  const [cards, setCards] = useState<CardSummary[]>([]);
  const [workspaces, setWorkspaces] = useState<DiscoveredWorkspace[]>([]);
  const [workflows, setWorkflows] = useState<Workflow[]>([]);
  const [tags, setTags] = useState<TagDef[]>([]);
  const [prompts, setPrompts] = useState<PromptDef[]>([]);
  const [attention, setAttention] = useState<AttentionItem[]>([]);
  const [liveRuns, setLiveRuns] = useState<LiveRun[]>([]);
  const [archivedCards, setArchivedCards] = useState<CardSummary[]>([]);
  const [archiveLoading, setArchiveLoading] = useState(false);

  const [searchQuery, setSearchQuery] = useState('');
  const [selectedWorkspace, setSelectedWorkspace] = useState('');
  const [selectedTag, setSelectedTag] = useState('');
  const [pairedOnly, setPairedOnly] = useState(false);

  const [selectedCardId, setSelectedCardId] = useState<string | null>(null);
  const [selectedCard, setSelectedCard] = useState<Card | null>(null);
  const [cardLoading, setCardLoading] = useState(false);

  const draggingRef = useRef(false);
  const editingRef = useRef(false);
  const revisionRef = useRef(0);
  const settingsRevRef = useRef(0);
  const storageKeyRef = useRef('local|||');
  const receivedBootRef = useRef(false);
  const inlinePayloadRef = useRef<InlinePayload | null>(null);
  const toastRegionRef = useRef<ToastRegionHandle | null>(null);
  const clientRef = useRef<TabbyClient | null>(null);

  const notify = useCallback((tone: ToastTone, message: string) => {
    toastRegionRef.current?.show({ tone, message });
  }, []);

  const applyBootPayload = useCallback((payload: OpenTabbyPayload) => {
    receivedBootRef.current = true;
    inlinePayloadRef.current = null;
    setInlinePayload(null);
    setBootError(null);
    setSyncError(null);
    setPhase('ready');

    const nextSettings = payload.settings ?? { theme: 'system' };
    setSettings(nextSettings);
    clientRef.current?.applyTheme(normalizeTheme(nextSettings.theme));
    if (payload.storage) {
      setStorage(payload.storage);
      storageKeyRef.current = storageIdentity(payload.storage);
    }
    setReloadRecommended(Boolean(payload.reload_recommended));

    setBoard(payload.board ?? null);
    setCards(payload.cards ?? []);
    setWorkspaces(payload.workspaces ?? []);
    setWorkflows(payload.workflows ?? []);
    setTags(payload.tags ?? []);
    setPrompts(payload.prompts ?? []);
    setAttention(payload.attention ?? []);
    setLiveRuns(payload.live_runs ?? []);

    revisionRef.current = payload.revision ?? payload.board?.revision ?? 0;
    settingsRevRef.current = payload.settings_revision ?? 0;

    if (payload.selected_card_id) {
      setSelectedCardId(payload.selected_card_id);
    }
  }, []);

  const applyInlinePayload = useCallback((payload: InlinePayload) => {
    receivedBootRef.current = true;
    inlinePayloadRef.current = payload;
    setBootError(null);
    setSyncError(null);
    setPhase('ready');

    const nextSettings = payload.settings ?? { theme: 'system' };
    setSettings(nextSettings);
    clientRef.current?.applyTheme(normalizeTheme(nextSettings.theme));
    setInlinePayload(payload);
  }, []);

  // Initialize Shadow-DOM tooltips, Shadow-DOM toast region, and MCP Apps SDK client.
  useEffect(() => {
    const tooltips = initKitTooltips();
    const toasts = createToastRegion();
    toastRegionRef.current = toasts;

    const client = new TabbyClient({
      onBootPayload: applyBootPayload,
      onInlinePayload: applyInlinePayload,
      onToolError: (msg) => {
        setBootError(msg);
        notify('danger', msg);
      },
    });
    clientRef.current = client;

    let cancelled = false;
    void client.connect().then(({ connected, standalone }) => {
      if (cancelled) return;
      if (standalone || !connected) {
        setPhase('standalone');
        return;
      }
      // Give the host a brief moment to push initial ontoolresult; otherwise open zero-wall.
      window.setTimeout(() => {
        if (cancelled || receivedBootRef.current || inlinePayloadRef.current) return;
        void client
          .openTabby({})
          .then((payload) => {
            if (!cancelled && !inlinePayloadRef.current) applyBootPayload(payload);
          })
          .catch((err) => {
            if (cancelled) return;
            const msg =
              err instanceof Error
                ? err.message
                : 'Unable to load Tabby board. Try reopening the app.';
            setBootError(msg);
            setPhase('ready');
          });
      }, 250);
    });

    return () => {
      cancelled = true;
      client.destroy();
      tooltips.destroy();
      toasts.destroy();
      toastRegionRef.current = null;
    };
  }, [applyBootPayload, applyInlinePayload, notify]);

  const loadCardDetail = useCallback(
    async (cardId: string) => {
      const client = clientRef.current;
      if (!client) return;
      setCardLoading(true);
      try {
        const res = await client.queryCard(cardId);
        setSelectedCard(res.card);
      } catch (err) {
        notify(
          'danger',
          err instanceof Error ? err.message : 'Unable to load card details.',
        );
      } finally {
        setCardLoading(false);
      }
    },
    [notify],
  );

  useEffect(() => {
    if (!selectedCardId) {
      setSelectedCard(null);
      return;
    }
    void loadCardDetail(selectedCardId);
  }, [selectedCardId, loadCardDetail]);

  const refreshBoard = useCallback(async () => {
    const client = clientRef.current;
    if (!client || client.isStandalone()) return;
    try {
      const res = await client.appSync({
        since_revision: 0,
        since_settings_revision: 0,
      });
      setSyncError(null);
      if (res.storage) {
        const nextKey = storageIdentity(res.storage);
        if (nextKey !== storageKeyRef.current) {
          storageKeyRef.current = nextKey;
          setSelectedCardId(null);
          setSelectedCard(null);
          setArchivedCards([]);
        }
        setStorage(res.storage);
      }
      setReloadRecommended(Boolean(res.reload_recommended));
      if (res.settings) {
        setSettings(res.settings);
        client.applyTheme(normalizeTheme(res.settings.theme));
      }
      if (res.board) setBoard(res.board);
      if (res.cards) setCards(res.cards);
      if (res.workspaces) setWorkspaces(res.workspaces);
      if (res.workflows) setWorkflows(res.workflows);
      if (res.tags) setTags(res.tags);
      if (res.prompts) setPrompts(res.prompts);
      if (res.attention) setAttention(res.attention);
      if (res.live_runs) setLiveRuns(res.live_runs);
      revisionRef.current = res.revision;
      settingsRevRef.current = res.settings_revision;
    } catch (err) {
      setSyncError(
        err instanceof Error
          ? err.message
          : 'Connection lost. Waiting to reconnect...',
      );
    }
  }, []);

  // Visibility-gated live sync polling (pauses while dragging, editing, or in modals).
  const syncNow = useCallback(async () => {
    const client = clientRef.current;
    if (!client || client.isStandalone() || phase !== 'ready' || inlinePayload !== null) return;
    if (document.visibilityState !== 'visible') return;
    if (draggingRef.current || editingRef.current || pauseSync) {
      return;
    }

    try {
      const res = await client.appSync({
        since_revision: revisionRef.current,
        since_settings_revision: settingsRevRef.current,
      });
      setSyncError(null);
      if (res.storage) {
        const nextKey = storageIdentity(res.storage);
        if (nextKey !== storageKeyRef.current) {
          storageKeyRef.current = nextKey;
          setSelectedCardId(null);
          setSelectedCard(null);
          setArchivedCards([]);
        }
        setStorage(res.storage);
      }
      setReloadRecommended(Boolean(res.reload_recommended));
      if (res.settings_changed && res.settings) {
        setSettings(res.settings);
        client.applyTheme(normalizeTheme(res.settings.theme));
      }
      settingsRevRef.current = res.settings_revision;

      if (res.changed) {
        if (res.board) setBoard(res.board);
        if (res.cards) setCards(res.cards);
        if (res.workspaces) setWorkspaces(res.workspaces);
        if (res.workflows) setWorkflows(res.workflows);
        if (res.tags) setTags(res.tags);
        if (res.prompts) setPrompts(res.prompts);
        if (res.attention) setAttention(res.attention);
        if (res.live_runs) setLiveRuns(res.live_runs);
        revisionRef.current = res.revision;
        if (selectedCardId && !editingRef.current) {
          if (res.cards && !res.cards.some((c) => c.id === selectedCardId)) {
            setSelectedCardId(null);
            setSelectedCard(null);
          } else {
            void loadCardDetail(selectedCardId);
          }
        }
      } else if (res.live_runs) {
        setLiveRuns(res.live_runs);
      }
    } catch (err) {
      setSyncError(
        err instanceof Error
          ? err.message
          : 'Live sync paused because the server did not respond.',
      );
    }
  }, [phase, pauseSync, inlinePayload, selectedCardId, loadCardDetail]);

  useEffect(() => {
    if (phase !== 'ready') return;
    const timer = window.setInterval(() => {
      void syncNow();
    }, SYNC_INTERVAL_MS);
    const onVis = () => {
      if (document.visibilityState === 'visible') void syncNow();
    };
    document.addEventListener('visibilitychange', onVis);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVis);
    };
  }, [phase, syncNow]);

  // Direct human moves pass author: "human", approved: true with zero confirmation popup.
  // If a card has an active automated run, confirm once before stopping the run and moving it.
  const handleMoveCards = useCallback(
    async (
      cardIds: string[],
      targetColumn: Column,
      opts?: { reason?: string; mediaBlobIds?: string[]; overrideLease?: boolean },
    ): Promise<boolean> => {
      const client = clientRef.current;
      if (!client || cardIds.length === 0) return false;
      const runningIds = cardIds.filter((id) => {
        if (liveRuns.some((r) => r.card_id === id)) return true;
        const summary = cards.find((c) => c.id === id);
        return Boolean(summary?.active_run);
      });
      const executeMove = async (overrideLease: boolean): Promise<boolean> => {
        try {
          await client.mutateCard({
            action: 'move',
            card_ids: cardIds,
            column: targetColumn.id,
            reason: opts?.reason?.trim() || undefined,
            media_blob_ids:
              opts?.mediaBlobIds && opts.mediaBlobIds.length > 0
                ? opts.mediaBlobIds
                : undefined,
            author: 'human',
            approved: true,
            override_lease: overrideLease || undefined,
          });
          notify(
            'success',
            cardIds.length === 1
              ? `Moved ${cardIds[0]} to ${targetColumn.label}.`
              : `Moved ${cardIds.length} cards to ${targetColumn.label}.`,
          );
          await refreshBoard();
          if (selectedCardId && cardIds.includes(selectedCardId)) {
            await loadCardDetail(selectedCardId);
          }
          return true;
        } catch (err) {
          notify('danger', err instanceof Error ? err.message : 'Could not move card.');
          return false;
        }
      };
      if (runningIds.length > 0 && !opts?.overrideLease) {
        onRequestConfirm({
          title: 'Stop active run and move?',
          message:
            runningIds.length === 1
              ? `${runningIds[0]} has an automated run in progress. Stop the run and move it to ${targetColumn.label}?`
              : `${runningIds.length} cards have automated runs in progress. Stop them and move to ${targetColumn.label}?`,
          confirmLabel: 'Stop Run & Move',
          tone: 'danger',
          onConfirm: async () => {
            await executeMove(true);
          },
        });
        return false;
      }
      return executeMove(Boolean(opts?.overrideLease));
    },
    [liveRuns, cards, notify, onRequestConfirm, refreshBoard, selectedCardId, loadCardDetail],
  );

  const loadArchivedCards = useCallback(async () => {
    const client = clientRef.current;
    if (!client || client.isStandalone()) return;
    setArchiveLoading(true);
    try {
      const res = await client.queryArchivedCards();
      setArchivedCards(res.cards ?? []);
    } catch (err) {
      notify(
        'danger',
        err instanceof Error ? err.message : 'Unable to load archived cards.',
      );
    } finally {
      setArchiveLoading(false);
    }
  }, [notify]);

  const handleClearColumn = useCallback(
    (col: Column) => {
      const client = clientRef.current;
      if (!client) return;
      onRequestConfirm({
        title: `Archive ${col.label}`,
        message: `Move all finished cards from ${col.label} to the Archive? Actively running cards stay on the board, and archived cards can be restored at any time.`,
        confirmLabel: 'Archive Cards',
        tone: 'primary',
        onConfirm: async () => {
          const res = await client.mutateCard({
            action: 'archive_column',
            column: col.id,
            author: 'human',
            approved: true,
          });
          const count = res.archived ?? 0;
          notify(
            'success',
            count === 1
              ? `Archived 1 card from ${col.label}.`
              : `Archived ${count} cards from ${col.label}.`,
          );
          if (selectedCard?.column === col.id) {
            setSelectedCardId(null);
          }
          await Promise.all([refreshBoard(), loadArchivedCards()]);
        },
      });
    },
    [notify, onRequestConfirm, refreshBoard, loadArchivedCards, selectedCard],
  );

  const handleArchiveCard = useCallback(
    async (cardId: string, outcome: ArchiveOutcome, reason?: string) => {
      const client = clientRef.current;
      if (!client) return;
      try {
        await client.mutateCard({
          action: 'archive',
          card_id: cardId,
          outcome,
          reason: reason?.trim() || undefined,
          author: 'human',
        });
        notify(
          'success',
          `Archived ${cardId} as ${outcome === 'completed' ? 'Completed' : 'Aborted'}.`,
        );
        if (selectedCardId === cardId) {
          setSelectedCardId(null);
        }
        await Promise.all([refreshBoard(), loadArchivedCards()]);
      } catch (err) {
        notify('danger', err instanceof Error ? err.message : 'Could not archive card.');
      }
    },
    [notify, refreshBoard, loadArchivedCards, selectedCardId],
  );

  const handleRestoreCard = useCallback(
    async (cardId: string) => {
      const client = clientRef.current;
      if (!client) return;
      try {
        const res = await client.mutateCard({
          action: 'unarchive',
          card_id: cardId,
          author: 'human',
        });
        const destCol = board?.columns.find((c) => c.id === res.card?.column)?.label ?? res.card?.column ?? 'board';
        notify('success', `Restored ${cardId} to ${destCol}.`);
        await Promise.all([
          refreshBoard(),
          loadArchivedCards(),
          selectedCardId === cardId ? loadCardDetail(cardId) : Promise.resolve(),
        ]);
      } catch (err) {
        notify('danger', err instanceof Error ? err.message : 'Could not restore card.');
      }
    },
    [board, notify, refreshBoard, loadArchivedCards, selectedCardId, loadCardDetail],
  );

  const handleApproveCard = async (card: CardSummary) => {
    if (!board) return;
    const idx = board.columns.findIndex((c) => c.id === card.column);
    const nextCol = idx >= 0 ? board.columns[idx + 1] : undefined;
    if (!nextCol) {
      notify('warning', 'This card is already in the final column.');
      return;
    }
    await handleMoveCards([card.id], nextCol);
  };

  const handleRejectCard = async (card: CardSummary, reason: string): Promise<boolean> => {
    if (!board) return false;
    const target = resolveRejectTarget(board, card.column);
    if (!target) {
      notify('warning', 'No earlier column is available to send this card back to.');
      return false;
    }
    return handleMoveCards([card.id], target, { reason });
  };

  const handleRetryCard = async (cardId: string, targetColumnId?: string) => {
    const client = clientRef.current;
    if (!client) return;
    const prevColId = cards.find((c) => c.id === cardId)?.column;
    try {
      const res = await client.mutateCard({
        action: 'retry_run',
        card_id: cardId,
        column: targetColumnId,
        author: 'human',
      });
      const destColId = res.card?.column;
      if (destColId && prevColId && destColId !== prevColId) {
        const destLabel = board?.columns.find((c) => c.id === destColId)?.label ?? destColId;
        notify('success', `Sent ${cardId} back to ${destLabel}.`);
      } else {
        notify('success', `Queued ${cardId} to run again.`);
      }
      await refreshBoard();
    } catch (err) {
      notify('danger', err instanceof Error ? err.message : 'Could not retry this card.');
    }
  };

  const handleCancelRun = async (cardId: string) => {
    const client = clientRef.current;
    if (!client) return;
    await client.mutateCard({ action: 'cancel_run', card_id: cardId, author: 'human' });
    notify('info', `Cancelled active run on ${cardId}.`);
    await refreshBoard();
    if (selectedCardId === cardId) {
      await loadCardDetail(cardId);
    }
  };

  const handleFetchRunDetail = useCallback(
    async (cardId: string, runId?: string): Promise<QueryRunsPayload> => {
      const client = clientRef.current;
      if (!client) return { live_runs: [] };
      return client.queryRuns(cardId, runId);
    },
    [],
  );

  const handleToggleBoardLock = async () => {
    const client = clientRef.current;
    if (!client || !board) return;
    const nextLocked = board.locked === false;
    try {
      const res = await client.config({ action: 'update', locked: nextLocked });
      if (res.board) setBoard(res.board);
      notify(
        'info',
        nextLocked
          ? 'Board layout locked.'
          : 'Board unlocked: drag column headers to reorder or add new columns.',
      );
      await refreshBoard();
    } catch (err) {
      notify('danger', err instanceof Error ? err.message : 'Could not update board lock.');
    }
  };

  const handleReorderColumns = async (columnIds: string[]) => {
    const client = clientRef.current;
    if (!client || !board) return;
    try {
      const res = await client.config({ action: 'reorder_columns', column_ids: columnIds });
      if (res.board) setBoard(res.board);
      notify('success', 'Column order updated.');
      await refreshBoard();
    } catch (err) {
      notify('danger', err instanceof Error ? err.message : 'Could not reorder columns.');
    }
  };

  const handleSetColumnState = async (columnId: string, state: ColumnState) => {
    const client = clientRef.current;
    if (!client || !board) return;
    const nextCols = board.columns.map((c) =>
      c.id === columnId ? { ...c, state } : c,
    );
    try {
      await client.config({ action: 'update', columns: nextCols });
      const colLabel = board.columns.find((c) => c.id === columnId)?.label ?? columnId;
      const stateWord =
        state === 'play' ? 'running' : state === 'paused' ? 'paused' : 'stopped';
      notify('info', `${colLabel} is now ${stateWord}.`);
      await refreshBoard();
    } catch (err) {
      notify('danger', err instanceof Error ? err.message : 'Could not update column state.');
    }
  };

  const handleCreateCard = async (input: {
    title: string;
    description: string;
    column: string;
    environment: CardEnvironment | null;
    tags: string[];
    depends_on: string[];
    paired?: boolean;
  }) => {
    const client = clientRef.current;
    if (!client) return;
    const res = await client.mutateCard({
      action: 'create',
      title: input.title,
      description: input.description,
      column: input.column,
      environment: input.environment ?? undefined,
      tags: input.tags.length > 0 ? input.tags : undefined,
      depends_on: input.depends_on.length > 0 ? input.depends_on : undefined,
      paired: input.paired,
      author: 'human',
      approved: true,
    });
    notify('success', res.card ? `Created ${res.card.id}.` : 'Card created.');
    await refreshBoard();
  };

  const handleSaveGlobalSettings = async (patch: {
    theme: ThemePreference;
    show_prompts: boolean;
    mini_apps: MiniAppsSettings;
    excluded_release_workspaces?: string[];
    enable_gcs_storage: boolean;
    default_model?: string;
    workspace_roots?: string[];
    storage?: StorageConfig;
  }) => {
    const client = clientRef.current;
    if (!client) return;
    const nextTheme = normalizeTheme(patch.theme);
    const hasBoardPatch =
      patch.default_model !== undefined || patch.workspace_roots !== undefined;

    const applyConfigResult = (res: Awaited<ReturnType<TabbyClient['config']>>) => {
      if (res.storage) {
        storageKeyRef.current = storageIdentity(res.storage);
        setStorage(res.storage);
      }
      if (res.settings) {
        setSettings(res.settings);
        client.applyTheme(normalizeTheme(res.settings.theme));
      } else {
        client.applyTheme(nextTheme);
      }
      if (res.settings_revision) settingsRevRef.current = res.settings_revision;
      if (res.board) setBoard(res.board);
      if (res.workspaces) setWorkspaces(res.workspaces);
    };

    if (patch.storage && hasBoardPatch) {
      const storageRes = await client.config({
        action: 'update',
        theme: nextTheme,
        show_prompts: patch.show_prompts,
        mini_apps: patch.mini_apps,
        excluded_release_workspaces: patch.excluded_release_workspaces,
        enable_gcs_storage: patch.enable_gcs_storage,
        storage: patch.storage,
      });
      setSelectedCardId(null);
      setSelectedCard(null);
      setArchivedCards([]);
      applyConfigResult(storageRes);

      const boardRes = await client.config({
        action: 'update',
        default_model: patch.default_model,
        workspace_roots: patch.workspace_roots,
      });
      applyConfigResult(boardRes);
    } else {
      const res = await client.config({
        action: 'update',
        theme: nextTheme,
        show_prompts: patch.show_prompts,
        mini_apps: patch.mini_apps,
        excluded_release_workspaces: patch.excluded_release_workspaces,
        enable_gcs_storage: patch.enable_gcs_storage,
        default_model: patch.default_model,
        workspace_roots: patch.workspace_roots,
        storage: patch.storage,
      });
      if (patch.storage) {
        setSelectedCardId(null);
        setSelectedCard(null);
        setArchivedCards([]);
      }
      applyConfigResult(res);
    }
    notify('success', 'Settings saved.');
    await refreshBoard();
  };

  const handleBackupNow = async () => {
    const client = clientRef.current;
    if (!client) return;
    const res = await client.backupNow();
    if (res.storage) setStorage(res.storage);
    notify('success', 'Backed up board state to Google Cloud Storage.');
  };

  const handleRestoreBackup = () => {
    const client = clientRef.current;
    if (!client) return;
    const target = storage.bucket
      ? `gs://${storage.bucket}/${storage.prefix || 'tabby'}`
      : 'Google Cloud Storage';
    onRequestConfirm({
      title: 'Restore from Google Cloud Storage?',
      message: `Replace local Tabby board files with the latest backup from ${target}? Any unbacked local changes will be overwritten.`,
      confirmLabel: 'Restore backup',
      tone: 'danger',
      onConfirm: async () => {
        const res = await client.restoreBackup();
        setSelectedCardId(null);
        setSelectedCard(null);
        setArchivedCards([]);
        if (res.storage) {
          storageKeyRef.current = storageIdentity(res.storage);
          setStorage(res.storage);
        }
        if (res.settings) {
          setSettings(res.settings);
          client.applyTheme(normalizeTheme(res.settings.theme));
        }
        if (res.settings_revision) settingsRevRef.current = res.settings_revision;
        if (res.board) setBoard(res.board);
        notify('success', 'Restored board state from Google Cloud Storage.');
        await refreshBoard();
      },
    });
  };

  const handleSaveWorkflow = async (input: {
    name: string;
    title: string;
    body: string;
  }) => {
    const client = clientRef.current;
    if (!client) return;
    const res = await client.saveWorkflow(input);
    if (res.workflows) setWorkflows(res.workflows);
    if (res.board) {
      setBoard(res.board);
      revisionRef.current = res.board.revision;
    }
    notify('success', `Saved workflow ${input.title || input.name}.`);
    await refreshBoard();
  };

  const handleDeleteWorkflow = async (name: string) => {
    const client = clientRef.current;
    if (!client) return;
    const res = await client.deleteWorkflow(name);
    if (res.workflows) setWorkflows(res.workflows);
    if (res.board) {
      setBoard(res.board);
      revisionRef.current = res.board.revision;
    }
    notify('success', `Deleted workflow ${name}.`);
    await refreshBoard();
  };

  const handleSaveTag = async (input: {
    name: string;
    color?: string;
    background?: string;
    description?: string;
    skip_git_gates?: boolean;
  }) => {
    const client = clientRef.current;
    if (!client) return;
    const res = await client.saveTag(input);
    if (res.tags) setTags(res.tags);
    if (res.board) {
      setBoard(res.board);
      revisionRef.current = res.board.revision;
    }
    notify('success', `Saved tag ${input.name}.`);
    await refreshBoard();
  };

  const handleDeleteTag = async (name: string) => {
    const client = clientRef.current;
    if (!client) return;
    const res = await client.deleteTag(name);
    if (res.tags) setTags(res.tags);
    if (res.board) {
      setBoard(res.board);
      revisionRef.current = res.board.revision;
    }
    notify('success', `Removed custom style for ${name}.`);
    await refreshBoard();
  };

  const handleSavePrompt = async (input: { name: string; body: string; previous_name?: string }) => {
    const client = clientRef.current;
    if (!client) return;
    const res = await client.savePrompt(input);
    if (res.prompts) setPrompts(res.prompts);
    if (res.board) {
      setBoard(res.board);
      revisionRef.current = res.board.revision;
    }
    notify('success', `Saved prompt ${input.name}.`);
  };

  const handleDeletePrompt = async (name: string) => {
    const client = clientRef.current;
    if (!client) return;
    const res = await client.deletePrompt(name);
    if (res.prompts) setPrompts(res.prompts);
    if (res.board) {
      setBoard(res.board);
      revisionRef.current = res.board.revision;
    }
    notify('success', `Removed prompt ${name}.`);
  };

  const handleUpdateCardPairing = async (
    cardId: string,
    patch: { paired?: boolean },
  ) => {
    const client = clientRef.current;
    if (!client) return;
    const isRunning =
      liveRuns.some((r) => r.card_id === cardId) ||
      Boolean(cards.find((c) => c.id === cardId)?.active_run);
    const applyUpdate = async (overrideLease: boolean) => {
      try {
        await client.mutateCard({
          action: 'update',
          card_id: cardId,
          paired: patch.paired,
          author: 'human',
          override_lease: overrideLease || undefined,
        });
        await refreshBoard();
        if (selectedCardId === cardId) {
          await loadCardDetail(cardId);
        }
      } catch (err) {
        notify('danger', err instanceof Error ? err.message : 'Could not update pairing mode.');
      }
    };
    if (isRunning && patch.paired) {
      onRequestConfirm({
        title: 'Stop active run and mark Paired?',
        message: `${cardId} has an automated run in progress. Stop the run and switch it to Paired mode?`,
        confirmLabel: 'Stop Run & Pair',
        tone: 'danger',
        onConfirm: async () => {
          await applyUpdate(true);
        },
      });
      return;
    }
    await applyUpdate(isRunning);
  };

  const handleSaveSingleColumn = async (updated: Column, isNew: boolean) => {
    const client = clientRef.current;
    if (!client || !board) return;
    const res = isNew
      ? await client.config({ action: 'create_column', column: updated })
      : await client.config({
          action: 'update',
          columns: board.columns.map((c) => (c.id === updated.id ? updated : c)),
        });
    if (res.board) setBoard(res.board);
    notify(
      'success',
      isNew ? `Added column ${updated.label}.` : `Saved ${updated.label} settings.`,
    );
    await refreshBoard();
  };

  const handleDeleteColumn = (col: Column, cardCount: number) => {
    const client = clientRef.current;
    if (!client || !board) return;
    const detail =
      cardCount > 0
        ? `${col.label} still has ${cardCount} ${cardCount === 1 ? 'card' : 'cards'}. Move or clear them first, or confirm removal.`
        : `Remove "${col.label}" from the pipeline? This cannot be undone.`;
    onRequestConfirm({
      title: `Delete ${col.label}`,
      message: detail,
      confirmLabel: 'Delete column',
      tone: 'danger',
      onConfirm: async () => {
        const nextCols = board.columns.filter((c) => c.id !== col.id);
        const res = await client.config({ action: 'update', columns: nextCols });
        if (res.board) setBoard(res.board);
        onColumnDeleted();
        notify('success', `Deleted column ${col.label}.`);
        await refreshBoard();
      },
    });
  };

  const handleWorkspaceClick = useCallback((workspace: string) => {
    setSelectedWorkspace((prev) => (prev === workspace ? '' : workspace));
  }, []);

  const handleTagClick = useCallback((tag: string) => {
    setSelectedTag((prev) => (prev === tag ? '' : tag));
  }, []);

  const handleClearFilters = useCallback(() => {
    setSearchQuery('');
    setSelectedWorkspace('');
    setSelectedTag('');
    setPairedOnly(false);
  }, []);

  const setDragging = useCallback((dragging: boolean) => {
    draggingRef.current = dragging;
  }, []);

  const setEditing = useCallback((editing: boolean) => {
    editingRef.current = editing;
  }, []);

  const availableWorkspaces = useMemo<WorkspaceOption[]>(() => {
    const distinct = new Set<string>();
    for (const c of cards) {
      const ws = c.environment?.path?.trim();
      if (ws) distinct.add(ws);
    }
    const baseCounts = new Map<string, number>();
    distinct.forEach((ws) => {
      const base = workspaceBasename(ws) || ws;
      baseCounts.set(base, (baseCounts.get(base) ?? 0) + 1);
    });
    const list: WorkspaceOption[] = Array.from(distinct).map((ws) => {
      const base = workspaceBasename(ws) || ws;
      if ((baseCounts.get(base) ?? 0) > 1) {
        const parts = ws.replace(/[\\/]+$/, '').split(/[\\/]/).filter(Boolean);
        const label = parts.length >= 2 ? `${parts[parts.length - 2]}/${base}` : ws;
        return { value: ws, label };
      }
      return { value: ws, label: base };
    });
    return list.sort((a, b) => a.label.localeCompare(b.label));
  }, [cards]);

  const availableTags = useMemo(() => {
    const set = new Set<string>();
    for (const t of tags) {
      if (t.name) set.add(t.name);
    }
    for (const c of cards) {
      if (c.tags) {
        for (const t of c.tags) set.add(t);
      }
    }
    return Array.from(set).sort((a, b) => a.localeCompare(b));
  }, [cards, tags]);

  const filteredCards = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return cards.filter((c) => {
      const envPath = c.environment?.path;
      if (pairedOnly && !c.paired) return false;
      if (selectedWorkspace && envPath !== selectedWorkspace) return false;
      if (selectedTag && !c.tags?.includes(selectedTag)) return false;
      if (!q) return true;
      if (c.id.toLowerCase().includes(q)) return true;
      if (c.title.toLowerCase().includes(q)) return true;
      if (envPath && envPath.toLowerCase().includes(q)) return true;
      if (c.tags?.some((t) => t.toLowerCase().includes(q))) return true;
      const desc = (c as { description?: string }).description;
      if (desc && desc.toLowerCase().includes(q)) return true;
      return false;
    });
  }, [cards, searchQuery, selectedWorkspace, selectedTag, pairedOnly]);

  const filteredArchivedCards = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return archivedCards.filter((c) => {
      const envPath = c.environment?.path;
      if (pairedOnly && !c.paired) return false;
      if (selectedWorkspace && envPath !== selectedWorkspace) return false;
      if (selectedTag && !c.tags?.includes(selectedTag)) return false;
      if (!q) return true;
      if (c.id.toLowerCase().includes(q)) return true;
      if (c.title.toLowerCase().includes(q)) return true;
      if (envPath && envPath.toLowerCase().includes(q)) return true;
      if (c.tags?.some((t) => t.toLowerCase().includes(q))) return true;
      return false;
    });
  }, [archivedCards, searchQuery, selectedWorkspace, selectedTag, pairedOnly]);

  const activeLiveRun = useMemo(() => {
    if (!selectedCardId) return null;
    return liveRuns.find((r) => r.card_id === selectedCardId) ?? null;
  }, [liveRuns, selectedCardId]);

  return {
    clientRef,
    phase,
    bootError,
    syncError,
    settings,
    storage,
    reloadRecommended,
    inlinePayload,
    board,
    cards,
    workspaces,
    workflows,
    tags,
    prompts,
    attention,
    liveRuns,
    searchQuery,
    setSearchQuery,
    selectedWorkspace,
    setSelectedWorkspace,
    selectedTag,
    setSelectedTag,
    pairedOnly,
    setPairedOnly,
    selectedCardId,
    setSelectedCardId,
    selectedCard,
    cardLoading,
    activeLiveRun,
    availableWorkspaces,
    availableTags,
    filteredCards,
    filteredArchivedCards,
    archiveLoading,
    notify,
    setDragging,
    setEditing,
    loadCardDetail,
    loadArchivedCards,
    refreshBoard,
    handleMoveCards,
    handleClearColumn,
    handleArchiveCard,
    handleRestoreCard,
    handleApproveCard,
    handleRejectCard,
    handleRetryCard,
    handleCancelRun,
    handleFetchRunDetail,
    handleToggleBoardLock,
    handleReorderColumns,
    handleSetColumnState,
    handleCreateCard,
    handleSaveGlobalSettings,
    handleBackupNow,
    handleRestoreBackup,
    handleSaveWorkflow,
    handleDeleteWorkflow,
    handleSaveTag,
    handleDeleteTag,
    handleSavePrompt,
    handleDeletePrompt,
    handleUpdateCardPairing,
    handleSaveSingleColumn,
    handleDeleteColumn,
    handleWorkspaceClick,
    handleTagClick,
    handleClearFilters,
  };
}

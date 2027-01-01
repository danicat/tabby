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

import '@danicat/mcp-app-kit-ui/tokens.css';
import '@danicat/mcp-app-kit-ui/primitives.css';
import './styles.css';

import { render, type JSX } from 'preact';
import { useCallback, useEffect, useMemo, useState } from 'preact/hooks';
import { ArchiveView } from './components/ArchiveView';
import { BoardView } from './components/BoardView';
import { CardDrawer } from './components/CardDrawer';
import { ColumnSettingsModal } from './components/ColumnSettingsModal';
import { ConfirmDialog, type ConfirmRequest } from './components/ConfirmDialog';
import { CreateCardModal } from './components/CreateCardModal';
import { FilterBar } from './components/FilterBar';
import { FocusView } from './components/FocusView';
import { Header } from './components/Header';
import { InlineCanvas } from './components/InlineCanvas';
import { InlinePlanner } from './components/InlinePlanner';
import { InlineReview } from './components/InlineReview';
import { InlineRetro } from './components/InlineRetro';
import { InlineReleases } from './components/InlineReleases';
import { PromptsView } from './components/PromptsView';
import { SettingsModal } from './components/SettingsModal';
import { SidePaneView } from './components/SidePaneView';
import { TagsView } from './components/TagsView';
import { WorkflowsView } from './components/WorkflowsView';
import { useTabbyBoard } from './hooks/useTabbyBoard';
import { IconRefresh, TabbyLogo } from './icons';
import { resolveLayoutMode, type LayoutOverride } from './sidePaneHelpers';
import type { ViewMode } from './types';

function AppRoot(): JSX.Element {
  const [viewMode, setViewMode] = useState<ViewMode>('board');
  const [layoutOverride, setLayoutOverride] = useState<LayoutOverride>('auto');
  const [newCardOpen, setNewCardOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [editingColumnId, setEditingColumnId] = useState<string | null>(null);
  const [addingColumn, setAddingColumn] = useState(false);
  const [confirmReq, setConfirmReq] = useState<ConfirmRequest | null>(null);
  const [isCompactViewport, setIsCompactViewport] = useState<boolean>(() =>
    typeof window !== 'undefined' ? window.innerWidth < 1024 : true,
  );

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onResize = () => setIsCompactViewport(window.innerWidth < 1024);
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);

  const handleColumnDeleted = useCallback(() => setEditingColumnId(null), []);

  const tabby = useTabbyBoard({
    pauseSync: settingsOpen || newCardOpen || Boolean(editingColumnId) || addingColumn,
    onRequestConfirm: setConfirmReq,
    onColumnDeleted: handleColumnDeleted,
  });

  useEffect(() => {
    if (viewMode === 'prompts' && !tabby.settings.show_prompts) {
      setViewMode('board');
    }
  }, [viewMode, tabby.settings.show_prompts]);

  useEffect(() => {
    if (viewMode === 'archive' && tabby.phase === 'ready') {
      void tabby.loadArchivedCards();
    }
  }, [viewMode, tabby.phase, tabby.loadArchivedCards]);

  useEffect(() => {
    const isInline = tabby.inlinePayload !== null;
    document.documentElement.classList.toggle('tabby-inline-mode', isInline);
    document.body.classList.toggle('tabby-inline-mode', isInline);
    return () => {
      document.documentElement.classList.remove('tabby-inline-mode');
      document.body.classList.remove('tabby-inline-mode');
    };
  }, [tabby.inlinePayload]);

  // Global keyboard shortcuts (⌘, for Settings, N for New Card).
  useEffect(() => {
    if (tabby.inlinePayload !== null) return;
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key === ',') {
        e.preventDefault();
        setSettingsOpen(true);
        return;
      }
      const modalOpen =
        settingsOpen || newCardOpen || Boolean(editingColumnId) || addingColumn || Boolean(confirmReq);
      if (
        e.key.toLowerCase() === 'n' &&
        !e.metaKey &&
        !e.ctrlKey &&
        !e.altKey &&
        !modalOpen &&
        !tabby.selectedCardId
      ) {
        const tag = (e.target as HTMLElement | null)?.tagName;
        if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
        e.preventDefault();
        setNewCardOpen(true);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [settingsOpen, newCardOpen, editingColumnId, addingColumn, confirmReq, tabby.selectedCardId, tabby.inlinePayload]);

  const editingColumnInfo = useMemo(() => {
    if (!editingColumnId || !tabby.board) return null;
    const idx = tabby.board.columns.findIndex((c) => c.id === editingColumnId);
    if (idx < 0) return null;
    const col = tabby.board.columns[idx];
    const count = tabby.cards.filter((c) => c.column === col.id).length;
    return { column: col, index: idx, cardCount: count };
  }, [editingColumnId, tabby.board, tabby.cards]);

  const selectedRetryTarget = useMemo(() => {
    if (!tabby.selectedCardId) return null;
    const item = tabby.attention.find(
      (a) =>
        a.kind === 'escalated' &&
        a.card_id === tabby.selectedCardId &&
        Boolean(a.retry_to_column_id),
    );
    if (!item?.retry_to_column_id) return null;
    return {
      id: item.retry_to_column_id,
      label: item.retry_to_column_label || item.retry_to_column_id,
    };
  }, [tabby.selectedCardId, tabby.attention]);

  if (tabby.phase === 'standalone') {
    return (
      <main class="kit-app tabby-standalone">
        <div class="kit-connect-card tabby-standalone-card">
          <TabbyLogo filterId="tabby-standalone-halo" size={48} />
          <h1>Tabby</h1>
          <p>
            Tabby runs inside an MCP host such as Antigravity. Open Tabby from your
            host sidebar or ask your agent to open the board.
          </p>
        </div>
      </main>
    );
  }

  if (tabby.inlinePayload && tabby.clientRef.current) {
    if (tabby.inlinePayload.surface === 'plan') {
      const planKey = `${tabby.inlinePayload.revision}:${tabby.inlinePayload.cards.map((c) => c.id).join(',')}`;
      return (
        <main class="tabby-inline-shell">
          <InlinePlanner key={planKey} client={tabby.clientRef.current} payload={tabby.inlinePayload} />
        </main>
      );
    }
    if (tabby.inlinePayload.surface === 'review') {
      const reviewKey = `${tabby.inlinePayload.revision}:${tabby.inlinePayload.cards.map((c) => c.id).join(',')}`;
      return (
        <main class="tabby-inline-shell">
          <InlineReview key={reviewKey} client={tabby.clientRef.current} payload={tabby.inlinePayload} />
        </main>
      );
    }
    if (tabby.inlinePayload.surface === 'releases') {
      const wbKeys = (tabby.inlinePayload.workbench ?? []).map((w) => w.key).join(',');
      const relKey = `${tabby.inlinePayload.revision}:${tabby.inlinePayload.mode ?? 'portfolio'}:${wbKeys}:${tabby.inlinePayload.pending.length}:${tabby.inlinePayload.in_progress.length}:${tabby.inlinePayload.released.length}`;
      return (
        <main class="tabby-inline-shell">
          <InlineReleases key={relKey} client={tabby.clientRef.current} payload={tabby.inlinePayload} />
        </main>
      );
    }
    if (tabby.inlinePayload.surface === 'canvas') {
      const canvasKey = `${tabby.inlinePayload.revision}:${tabby.inlinePayload.canvas.surfaceId}:${tabby.inlinePayload.canvas.updatedAt ?? ''}`;
      return (
        <main class="tabby-inline-shell">
          <InlineCanvas key={canvasKey} client={tabby.clientRef.current} payload={tabby.inlinePayload} />
        </main>
      );
    }
    const retroKey = `${tabby.inlinePayload.revision}:${tabby.inlinePayload.proposals.map((p) => p.id).join(',')}:${tabby.inlinePayload.signals.map((s) => s.card_id).join(',')}`;
    return (
      <main class="tabby-inline-shell">
        <InlineRetro key={retroKey} client={tabby.clientRef.current} payload={tabby.inlinePayload} />
      </main>
    );
  }

  const canPairWithChat = Boolean(tabby.clientRef.current?.canPairWithChat());
  const layoutMode = resolveLayoutMode({
    canPairWithChat,
    isCompactViewport,
    override: layoutOverride,
  });
  const showSidePane = Boolean(tabby.board && tabby.clientRef.current && layoutMode === 'sidepane');

  return (
    <>
      {showSidePane && tabby.board && tabby.clientRef.current ? (
        <SidePaneView
          client={tabby.clientRef.current}
          board={tabby.board}
          cards={tabby.cards}
          prompts={tabby.prompts}
          showPrompts={Boolean(tabby.settings.show_prompts)}
          tags={tabby.tags}
          attention={tabby.attention}
          liveRuns={tabby.liveRuns}
          reloadRecommended={tabby.reloadRecommended}
          selectedCardId={tabby.selectedCardId}
          selectedCard={tabby.selectedCard}
          cardLoading={tabby.cardLoading}
          syncError={tabby.syncError}
          bootError={tabby.bootError}
          onReconnect={() => void tabby.refreshBoard()}
          onSelectCard={tabby.setSelectedCardId}
          onOpenSettings={() => setSettingsOpen(true)}
          onOpenNewCard={() => setNewCardOpen(true)}
          onSwitchToFullBoard={() => setLayoutOverride('full')}
          onApproveCard={async (cardId) => {
            const target = tabby.cards.find((c) => c.id === cardId);
            if (target) await tabby.handleApproveCard(target);
          }}
          onRejectCard={async (cardId, reason) => {
            const target = tabby.cards.find((c) => c.id === cardId);
            if (!target) return false;
            return tabby.handleRejectCard(target, reason);
          }}
          onMoveCard={(cardId, targetCol, opts) => tabby.handleMoveCards([cardId], targetCol, opts)}
          onCancelRun={tabby.handleCancelRun}
          onReloadCard={tabby.loadCardDetail}
          onRefreshBoard={() => tabby.refreshBoard()}
          onEditingChange={tabby.setEditing}
          onUpdateCardPairing={tabby.handleUpdateCardPairing}
          onSavePrompt={tabby.handleSavePrompt}
          onDeletePrompt={tabby.handleDeletePrompt}
          onNotify={tabby.notify}
        />
      ) : (
        <div class="kit-app tabby-app">
          <Header
            viewMode={viewMode}
            attentionCount={tabby.attention.length}
            showPrompts={Boolean(tabby.settings.show_prompts)}
            enableGCSStorage={Boolean(tabby.settings.enable_gcs_storage)}
            storage={tabby.storage}
            reloadRecommended={tabby.reloadRecommended}
            activeRunCount={tabby.liveRuns.length}
            onChangeView={setViewMode}
            onOpenSettings={() => setSettingsOpen(true)}
            onSwitchToSidePane={
              canPairWithChat ? () => setLayoutOverride('sidepane') : undefined
            }
            onNotify={tabby.notify}
          />

          {tabby.board && viewMode !== 'workflows' && viewMode !== 'tags' && viewMode !== 'prompts' && (
            <FilterBar
              searchQuery={tabby.searchQuery}
              onSearchChange={tabby.setSearchQuery}
              availableWorkspaces={tabby.availableWorkspaces}
              selectedWorkspace={tabby.selectedWorkspace}
              onSelectWorkspace={tabby.setSelectedWorkspace}
              availableTags={tabby.availableTags}
              selectedTag={tabby.selectedTag}
              onSelectTag={tabby.setSelectedTag}
              pairedOnly={tabby.pairedOnly}
              onTogglePairedOnly={() => tabby.setPairedOnly((v) => !v)}
              onClearFilters={tabby.handleClearFilters}
              showBoardActions={viewMode === 'board'}
              boardLocked={tabby.board.locked !== false}
              onToggleBoardLock={() => void tabby.handleToggleBoardLock()}
              onOpenNewCard={() => setNewCardOpen(true)}
            />
          )}

          {tabby.syncError && (
            <div class="kit-notice-banner-slot">
              <div class="kit-notice-banner kit-notice-banner-warning" role="status">
                <span class="kit-notice-banner-text">Live updates paused: {tabby.syncError}</span>
                <div class="kit-notice-banner-actions">
                  <button type="button" class="kit-btn kit-notice-banner-btn" onClick={() => void tabby.refreshBoard()}>
                    <IconRefresh size={13} />
                    <span>Reconnect</span>
                  </button>
                </div>
              </div>
            </div>
          )}

          {tabby.bootError && (
            <div class="kit-notice-banner-slot">
              <div class="kit-notice-banner kit-notice-banner-danger" role="alert">
                <span class="kit-notice-banner-text">{tabby.bootError}</span>
                <div class="kit-notice-banner-actions">
                  <button type="button" class="kit-btn kit-notice-banner-btn" onClick={() => void tabby.refreshBoard()}>
                    Retry
                  </button>
                </div>
              </div>
            </div>
          )}

          <main class={`kit-zone-stage tabby-stage${viewMode !== 'board' ? ' is-scrollable' : ''}`}>
            {tabby.phase === 'connecting' && !tabby.board && (
              <div class="tabby-empty-state">
                <p>Connecting to Tabby...</p>
              </div>
            )}

            {tabby.board && viewMode === 'board' && (
              <BoardView
                board={tabby.board}
                cards={tabby.filteredCards}
                tags={tabby.tags}
                attention={tabby.attention}
                liveRuns={tabby.liveRuns}
                selectedWorkspace={tabby.selectedWorkspace}
                selectedTag={tabby.selectedTag}
                onSelectCard={tabby.setSelectedCardId}
                onMoveCards={(ids, col) => void tabby.handleMoveCards(ids, col)}
                onClearColumn={tabby.handleClearColumn}
                onWorkspaceClick={tabby.handleWorkspaceClick}
                onTagClick={tabby.handleTagClick}
                onSetColumnState={(colId, st) => void tabby.handleSetColumnState(colId, st)}
                onOpenColumnSettings={(colId) => {
                  setAddingColumn(false);
                  setEditingColumnId(colId);
                }}
                onAddColumn={() => {
                  setEditingColumnId(null);
                  setAddingColumn(true);
                }}
                onReorderColumns={(ids) => void tabby.handleReorderColumns(ids)}
                onDraggingChange={tabby.setDragging}
              />
            )}

            {tabby.board && viewMode === 'focus' && (
              <FocusView
                board={tabby.board}
                cards={tabby.filteredCards}
                tags={tabby.tags}
                attention={tabby.attention}
                liveRuns={tabby.liveRuns}
                selectedWorkspace={tabby.selectedWorkspace}
                selectedTag={tabby.selectedTag}
                onSelectCard={tabby.setSelectedCardId}
                onMoveCard={async (cardId, col) => {
                  await tabby.handleMoveCards([cardId], col);
                }}
                onWorkspaceClick={tabby.handleWorkspaceClick}
                onTagClick={tabby.handleTagClick}
                onApproveCard={tabby.handleApproveCard}
                onRejectCard={async (card, reason) => {
                  await tabby.handleRejectCard(card, reason);
                }}
                onRetryCard={tabby.handleRetryCard}
                onCancelRun={tabby.handleCancelRun}
                onFetchRunDetail={tabby.handleFetchRunDetail}
                onSetColumnState={(colId, st) => void tabby.handleSetColumnState(colId, st)}
                onOpenColumnSettings={(colId) => {
                  setAddingColumn(false);
                  setEditingColumnId(colId);
                }}
                onNotify={tabby.notify}
              />
            )}

            {tabby.board && viewMode === 'prompts' && tabby.settings.show_prompts && (
              <PromptsView
                prompts={tabby.prompts}
                onSavePrompt={tabby.handleSavePrompt}
                onDeletePrompt={tabby.handleDeletePrompt}
                onEditingChange={tabby.setEditing}
              />
            )}

            {tabby.board && viewMode === 'workflows' && (
              <WorkflowsView
                board={tabby.board}
                workflows={tabby.workflows}
                onSaveWorkflow={tabby.handleSaveWorkflow}
                onDeleteWorkflow={tabby.handleDeleteWorkflow}
                onEditingChange={tabby.setEditing}
              />
            )}

            {tabby.board && viewMode === 'tags' && (
              <TagsView
                tags={tabby.tags}
                cards={tabby.cards}
                onSaveTag={tabby.handleSaveTag}
                onDeleteTag={tabby.handleDeleteTag}
                onEditingChange={tabby.setEditing}
              />
            )}

            {tabby.board && viewMode === 'archive' && (
              <ArchiveView
                board={tabby.board}
                cards={tabby.filteredArchivedCards}
                loading={tabby.archiveLoading}
                tags={tabby.tags}
                selectedWorkspace={tabby.selectedWorkspace}
                selectedTag={tabby.selectedTag}
                onSelectCard={tabby.setSelectedCardId}
                onRestoreCard={tabby.handleRestoreCard}
                onWorkspaceClick={tabby.handleWorkspaceClick}
                onTagClick={tabby.handleTagClick}
              />
            )}
          </main>

          {tabby.selectedCardId && tabby.board && tabby.clientRef.current && (
            <CardDrawer
              client={tabby.clientRef.current}
              board={tabby.board}
              allCards={tabby.cards}
              workspaces={tabby.workspaces}
              tags={tabby.tags}
              knownTags={tabby.availableTags}
              card={tabby.selectedCard}
              loading={tabby.cardLoading}
              liveRun={tabby.activeLiveRun}
              retryTarget={selectedRetryTarget}
              selectedTag={tabby.selectedTag}
              onSelectCard={tabby.setSelectedCardId}
              onTagClick={tabby.handleTagClick}
              onClose={() => tabby.setSelectedCardId(null)}
              onReloadCard={tabby.loadCardDetail}
              onRefreshBoard={() => tabby.refreshBoard()}
              onFetchRunDetail={tabby.handleFetchRunDetail}
              onMoveCard={(cardId, targetCol, opts) => tabby.handleMoveCards([cardId], targetCol, opts)}
              onArchiveCard={tabby.handleArchiveCard}
              onRestoreCard={tabby.handleRestoreCard}
              onRequestConfirm={setConfirmReq}
              onNotify={tabby.notify}
              onEditingChange={tabby.setEditing}
            />
          )}
        </div>
      )}

      <CreateCardModal
        open={newCardOpen}
        board={tabby.board}
        allCards={tabby.cards}
        workspaces={tabby.workspaces}
        tags={tabby.tags}
        knownTags={tabby.availableTags}
        onClose={() => setNewCardOpen(false)}
        onCreate={tabby.handleCreateCard}
        onNotify={tabby.notify}
      />

      <SettingsModal
        open={settingsOpen}
        settings={tabby.settings}
        storage={tabby.storage}
        reloadRecommended={tabby.reloadRecommended}
        activeRunCount={tabby.liveRuns.length}
        board={tabby.board}
        workspaces={tabby.workspaces}
        onClose={() => setSettingsOpen(false)}
        onSaveSettings={tabby.handleSaveGlobalSettings}
        onBackupNow={tabby.handleBackupNow}
        onRestoreBackup={tabby.handleRestoreBackup}
        onNotify={tabby.notify}
      />

      <ColumnSettingsModal
        open={addingColumn || Boolean(editingColumnInfo)}
        isNew={addingColumn}
        column={addingColumn ? null : (editingColumnInfo?.column ?? null)}
        columnIndex={editingColumnInfo?.index ?? 0}
        board={tabby.board}
        workflows={tabby.workflows}
        cardCount={editingColumnInfo?.cardCount ?? 0}
        onClose={() => {
          setAddingColumn(false);
          setEditingColumnId(null);
        }}
        onSaveColumn={tabby.handleSaveSingleColumn}
        onSaveWorkflow={tabby.handleSaveWorkflow}
        onDeleteColumn={tabby.handleDeleteColumn}
        onNotify={tabby.notify}
      />

      <ConfirmDialog
        request={confirmReq}
        onClose={() => setConfirmReq(null)}
        onNotify={tabby.notify}
      />
    </>
  );
}

const rootEl = document.getElementById('root');
if (rootEl) {
  render(<AppRoot />, rootEl);
}

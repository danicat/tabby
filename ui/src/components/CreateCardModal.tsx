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
import type { Board, CardEnvironment, CardSummary, DiscoveredWorkspace, TagDef } from '../types';
import { DependencyPicker } from './DependencyPicker';
import { GitGateStatusNotice } from './SharedControls';
import { TagPicker } from './TagPicker';
import { WorkspaceSelect } from './WorkspaceSelect';
import { FilterCombobox } from './FilterCombobox';

interface CreateCardModalProps {
  open: boolean;
  board: Board | null;
  allCards: CardSummary[];
  workspaces: DiscoveredWorkspace[];
  tags: TagDef[];
  knownTags: string[];
  onClose: () => void;
  onCreate: (input: {
    title: string;
    description: string;
    column: string;
    environment: CardEnvironment | null;
    tags: string[];
    depends_on: string[];
    paired?: boolean;
  }) => Promise<void>;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function CreateCardModal({
  open,
  board,
  allCards,
  workspaces,
  tags,
  knownTags,
  onClose,
  onCreate,
  onNotify,
}: CreateCardModalProps): JSX.Element | null {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const [title, setTitle] = useState('');
  const [description, setDescription] = useState('');
  const [column, setColumn] = useState('');
  const [environment, setEnvironment] = useState<CardEnvironment | null>(null);
  const [selectedTags, setSelectedTags] = useState<string[]>([]);
  const [dependsOn, setDependsOn] = useState<string[]>([]);
  const [paired, setPaired] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (open && board) {
      setTitle('');
      setDescription('');
      setColumn(board.columns[0]?.id ?? '');
      setEnvironment(null);
      setSelectedTags([]);
      setDependsOn([]);
      setPaired(false);
      setBusy(false);
      if (!dlg.open) dlg.showModal();
    } else if (dlg.open) {
      dlg.close();
    }
  }, [open, board?.columns[0]?.id]);

  if (!open || !board) return null;

  const canSubmit = !busy && title.trim().length > 0;

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    if (!canSubmit) return;
    setBusy(true);
    try {
      const trimmedEnv = environment?.path.trim()
        ? { path: environment.path.trim(), mode: environment.mode }
        : null;
      await onCreate({
        title: title.trim(),
        description,
        column: column || board.columns[0]?.id || '',
        environment: trimmedEnv,
        tags: selectedTags,
        depends_on: dependsOn,
        paired,
      });
      onClose();
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'Could not create card. Try again.',
      );
    } finally {
      setBusy(false);
    }
  };

  return (
    <dialog
      ref={dialogRef}
      class="kit-modal-dialog"
      closedby="any"
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onClose();
      }}
      onClick={(e) => {
        if (e.target === dialogRef.current && !busy) onClose();
      }}
    >
      <form class="kit-modal-shell" onSubmit={handleSubmit}>
        <div class="kit-modal-header">
          <h2 class="kit-modal-title">New Card</h2>
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon"
            aria-label="Close new card dialog"
            data-kit-tooltip="Close"
            data-kit-tooltip-kbd="Esc"
            disabled={busy}
            onClick={onClose}
          >
            <IconClose size={16} />
          </button>
        </div>

        <div class="kit-modal-body">
          <label class="kit-field">
            <span class="kit-label">Title *</span>
            <input
              type="text"
              class="kit-input"
              placeholder="Short outcome-focused title"
              value={title}
              required
              disabled={busy}
              onInput={(e) => setTitle((e.target as HTMLInputElement).value)}
            />
          </label>

          <div class="tabby-edit-grid">
            <div class="kit-field">
              <span class="kit-label">Column</span>
              <FilterCombobox
                value={column}
                options={board.columns.map((c) => ({ value: c.id, label: c.label }))}
                placeholder="Select column"
                ariaLabel="Column"
                disabled={busy}
                onChange={setColumn}
              />
            </div>

            <div class="kit-field">
              <span class="kit-label">Environment</span>
              <WorkspaceSelect
                value={environment}
                workspaces={workspaces}
                disabled={busy}
                onChange={setEnvironment}
              />
            </div>
          </div>

          <label class="tabby-settings-toggle-row">
            <input
              type="checkbox"
              class="tabby-inline-checkbox"
              checked={paired}
              disabled={busy}
              onChange={(e) => setPaired((e.target as HTMLInputElement).checked)}
            />
            <span class="tabby-settings-toggle-copy">
              <span class="kit-label">Paired task</span>
              <span class="tabby-muted-text">Automatic runners skip paired cards.</span>
            </span>
          </label>

          <div class="kit-field">
            <span class="kit-label">Tags</span>
            <TagPicker
              value={selectedTags}
              knownTags={knownTags}
              tags={tags}
              disabled={busy}
              onChange={setSelectedTags}
            />
          </div>

          <GitGateStatusNotice
            environment={environment}
            selectedTags={selectedTags}
            tags={tags}
          />

          <div class="kit-field">
            <span class="kit-label">Depends on</span>
            <DependencyPicker
              value={dependsOn}
              allCards={allCards}
              disabled={busy}
              onChange={setDependsOn}
            />
          </div>

          <label class="kit-field">
            <span class="kit-label">Description (Markdown)</span>
            <textarea
              class="kit-input tabby-textarea"
              rows={5}
              placeholder="Acceptance criteria, checklist items (- [ ] ...), or context"
              value={description}
              disabled={busy}
              onInput={(e) => setDescription((e.target as HTMLTextAreaElement).value)}
            />
          </label>
        </div>

        <div class="kit-modal-footer">
          <button type="button" class="kit-btn" disabled={busy} onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            class="kit-btn kit-btn-primary"
            disabled={!canSubmit}
          >
            {busy ? 'Creating...' : 'Create Card'}
          </button>
        </div>
      </form>
    </dialog>
  );
}

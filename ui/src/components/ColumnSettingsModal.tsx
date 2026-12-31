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
import { IconChevronRight, IconClose } from '../icons';
import type { Board, Column, ColumnMode, GateCmd, Workflow } from '../types';
import { GateCommandsEditor } from './column/GateCommandsEditor';
import { WorkflowInstructionsEditor } from './column/WorkflowInstructionsEditor';
import { FilterCombobox } from './FilterCombobox';

interface ColumnSettingsModalProps {
  open: boolean;
  isNew: boolean;
  column: Column | null;
  columnIndex: number;
  board: Board | null;
  workflows: Workflow[];
  cardCount: number;
  onClose: () => void;
  onSaveColumn: (updated: Column, isNew: boolean) => Promise<void>;
  onSaveWorkflow: (input: { name: string; title: string; body: string }) => Promise<void>;
  onDeleteColumn: (column: Column, cardCount: number) => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

function slugifyColumnId(label: string, existing: Set<string>): string {
  const base =
    label.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '').slice(0, 40) || 'stage';
  if (!existing.has(base)) return base;
  let n = 2;
  while (existing.has(`${base}_${n}`)) n++;
  return `${base}_${n}`;
}

interface SwitchRowProps {
  id: string;
  label: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (next: boolean) => void;
}

function SwitchRow({
  id,
  label,
  checked,
  disabled = false,
  onChange,
}: SwitchRowProps): JSX.Element {
  return (
    <div class="tabby-switch-row">
      <label for={id} class="tabby-switch-label">
        {label}
      </label>
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        class={`tabby-switch${checked ? ' is-on' : ''}`}
        onClick={() => onChange(!checked)}
      >
        <span class="tabby-switch-thumb" aria-hidden="true" />
      </button>
    </div>
  );
}

export function ColumnSettingsModal({
  open,
  isNew,
  column,
  columnIndex,
  board,
  workflows,
  cardCount,
  onClose,
  onSaveColumn,
  onSaveWorkflow,
  onDeleteColumn,
  onNotify,
}: ColumnSettingsModalProps): JSX.Element | null {
  const dialogRef = useRef<HTMLDialogElement>(null);

  const [label, setLabel] = useState('');
  const [mode, setMode] = useState<ColumnMode>('manual');
  const [marksDone, setMarksDone] = useState(false);
  const [requiresApproval, setRequiresApproval] = useState(false);
  const [workflow, setWorkflow] = useState('');
  const [draftInstructions, setDraftInstructions] = useState('');
  const [wfBusy, setWfBusy] = useState(false);

  const [model, setModel] = useState('');
  const [maxRetries, setMaxRetries] = useState(5);
  const [maxParallel, setMaxParallel] = useState(1);
  const [idleTimeoutMin, setIdleTimeoutMin] = useState<string>('');
  const [hardTimeoutMin, setHardTimeoutMin] = useState<string>('');
  const [rejectTo, setRejectTo] = useState('');
  const [requireDiff, setRequireDiff] = useState(false);
  const [requireCleanGit, setRequireCleanGit] = useState(false);
  const [autoMerge, setAutoMerge] = useState(false);
  const [gates, setGates] = useState<GateCmd[]>([]);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (open) {
      const initialWf = column?.workflow ?? '';
      const matchedWf = initialWf
        ? workflows.find((w) => w.name === initialWf) ?? null
        : null;
      const initialPrompt = column?.prompt ?? '';

      setLabel(column?.label ?? '');
      setMode(column?.mode ?? 'manual');
      setMarksDone(Boolean(column?.marks_done));
      setRequiresApproval(Boolean(column?.requires_approval));
      setWorkflow(initialWf);
      setDraftInstructions(
        initialPrompt.trim() ? initialPrompt : (matchedWf?.body ?? ''),
      );
      setModel(column?.model ?? '');
      setMaxRetries(column?.max_retries ?? 5);
      setMaxParallel(column?.max_parallel && column.max_parallel > 0 ? column.max_parallel : 1);
      setIdleTimeoutMin(
        column?.idle_timeout_sec && column.idle_timeout_sec > 0
          ? String(Math.max(1, Math.round(column.idle_timeout_sec / 60)))
          : '',
      );
      setHardTimeoutMin(
        column?.hard_timeout_sec && column.hard_timeout_sec > 0
          ? String(Math.max(1, Math.round(column.hard_timeout_sec / 60)))
          : '',
      );
      setRejectTo(column?.reject_to ?? '');
      setRequireDiff(Boolean(column?.require_diff));
      setRequireCleanGit(Boolean(column?.require_clean_git));
      setAutoMerge(Boolean(column?.auto_merge));
      setGates((column?.gates ?? []).map((g) => ({ ...g })));
      setSaving(false);
      if (!dlg.open) dlg.showModal();
    } else if (dlg.open) {
      dlg.close();
    }
  }, [open, column?.id, isNew]);

  if (!open || !board) return null;

  const busy = saving || wfBusy;
  const isAuto = mode === 'automatic';
  const totalCols = board.columns.length;
  const boardLocked = board.locked !== false;
  const canDelete = !isNew && Boolean(column) && totalCols > 1 && !boardLocked;
  const otherColumns = board.columns.filter((c) => c.id !== column?.id);
  const attachedWorkflow = workflow
    ? workflows.find((w) => w.name === workflow) ?? null
    : null;
  const trimmedDraft = draftInstructions.trim();
  const defaultModelPlaceholder = board.default_model
    ? `Default (${board.default_model})`
    : 'Inherit default';

  const activeAdvancedCount =
    (requireDiff ? 1 : 0) +
    (requireCleanGit ? 1 : 0) +
    (autoMerge ? 1 : 0) +
    gates.filter((g) => g.command.trim()).length;

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    const trimmedLabel = label.trim();
    if (!trimmedLabel) {
      onNotify('warning', 'Enter a column name before saving.');
      return;
    }

    const parsedIdleMin = idleTimeoutMin.trim() ? Number(idleTimeoutMin) : 0;
    const parsedHardMin = hardTimeoutMin.trim() ? Number(hardTimeoutMin) : 0;
    if (isAuto) {
      if (idleTimeoutMin.trim() && (!Number.isFinite(parsedIdleMin) || parsedIdleMin < 1)) {
        onNotify('warning', 'Idle timeout must be at least 1 minute (or leave blank for default 20m).');
        return;
      }
      if (hardTimeoutMin.trim() && (!Number.isFinite(parsedHardMin) || parsedHardMin < 1)) {
        onNotify('warning', 'Max timeout must be at least 1 minute (or leave blank for default 60m).');
        return;
      }
      if (parsedIdleMin > 0 && parsedHardMin > 0 && parsedHardMin < parsedIdleMin) {
        onNotify('warning', 'Max run timeout cannot be shorter than idle timeout.');
        return;
      }
    }

    setSaving(true);
    try {
      const cleanGates = gates
        .filter((g) => g.name.trim() && g.command.trim())
        .map((g) => ({
          name: g.name.trim(),
          command: g.command.trim(),
          ...(g.timeout && g.timeout > 0 ? { timeout: g.timeout } : {}),
        }));

      const colId =
        !isNew && column
          ? column.id
          : slugifyColumnId(trimmedLabel, new Set(board.columns.map((c) => c.id)));

      let nextWorkflow: string | undefined;
      let nextPrompt: string | undefined;
      if (attachedWorkflow) {
        nextWorkflow = attachedWorkflow.name;
        nextPrompt =
          trimmedDraft && trimmedDraft !== attachedWorkflow.body.trim()
            ? trimmedDraft
            : undefined;
      } else if (workflow.trim()) {
        nextWorkflow = workflow.trim();
        nextPrompt = trimmedDraft || undefined;
      } else {
        nextWorkflow = undefined;
        nextPrompt = trimmedDraft || undefined;
      }

      const next: Column = {
        ...(column ?? {}),
        id: colId,
        label: trimmedLabel,
        mode,
        state: column?.state || 'play',
        marks_done: marksDone,
        requires_approval: requiresApproval,
        workflow: nextWorkflow,
        prompt: nextPrompt,
        model: isAuto ? model.trim() || undefined : column?.model,
        max_retries: isAuto ? Math.max(0, maxRetries) : column?.max_retries,
        max_parallel: isAuto ? Math.max(1, maxParallel) : column?.max_parallel,
        idle_timeout_sec: isAuto
          ? parsedIdleMin > 0
            ? Math.round(parsedIdleMin * 60)
            : undefined
          : column?.idle_timeout_sec,
        hard_timeout_sec: isAuto
          ? parsedHardMin > 0
            ? Math.round(parsedHardMin * 60)
            : undefined
          : column?.hard_timeout_sec,
        reject_to: isAuto ? rejectTo.trim() || undefined : column?.reject_to,
        require_diff: isAuto ? requireDiff : Boolean(column?.require_diff),
        require_clean_git: isAuto ? requireCleanGit : Boolean(column?.require_clean_git),
        auto_merge: isAuto ? autoMerge : Boolean(column?.auto_merge),
        gates: isAuto ? (cleanGates.length > 0 ? cleanGates : undefined) : column?.gates,
      };

      await onSaveColumn(next, isNew);
      onClose();
    } catch (err) {
      onNotify(
        'danger',
        err instanceof Error ? err.message : 'Could not save column settings. Try again.',
      );
    } finally {
      setSaving(false);
    }
  };

  return (
    <dialog
      ref={dialogRef}
      id="col-settings-dialog"
      class="kit-modal-dialog tabby-col-settings-dialog"
      closedby="any"
      aria-label={isNew ? 'Add column' : `${column?.label ?? 'Column'} settings`}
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
          <div class="tabby-col-modal-title-group">
            <span
              class="tabby-col-swatch"
              data-col-hue={(isNew ? totalCols : Math.max(0, columnIndex)) % 6}
              aria-hidden="true"
            />
            <h2 class="kit-modal-title">
              {isNew ? 'Add column' : `${label.trim() || column?.label || 'Column'} settings`}
            </h2>
          </div>
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon"
            aria-label="Close column settings"
            data-kit-tooltip="Close"
            data-kit-tooltip-kbd="Esc"
            disabled={saving}
            onClick={onClose}
          >
            <IconClose size={16} />
          </button>
        </div>

        <div class="kit-modal-body tabby-col-modal-body">
          <div class="kit-field">
            <label for="col-label" class="kit-label">
              Column name
            </label>
            <input
              id="col-label"
              type="text"
              class="kit-input"
              placeholder="e.g. Code Review"
              value={label}
              autoFocus
              required
              disabled={busy}
              onInput={(e) => setLabel((e.target as HTMLInputElement).value)}
            />
          </div>

          <div class="kit-field">
            <span class="kit-label">Column type</span>
            <div class="tabby-col-type-row">
              <div
                class="kit-settings-scope-bar tabby-mode-toggle"
                role="radiogroup"
                aria-label="Column type"
              >
                {(['manual', 'automatic'] as const).map((opt) => (
                  <button
                    key={opt}
                    type="button"
                    role="radio"
                    aria-checked={mode === opt}
                    class="kit-settings-scope-btn"
                    disabled={saving}
                    onClick={() => setMode(opt)}
                  >
                    {opt === 'manual' ? 'Manual' : 'Automatic'}
                  </button>
                ))}
              </div>

              <div class="tabby-col-inline-flags">
                <label class="tabby-inline-check">
                  <input
                    id="col-marks-done"
                    type="checkbox"
                    checked={marksDone}
                    disabled={saving}
                    onChange={(e) => setMarksDone((e.target as HTMLInputElement).checked)}
                  />
                  <span>Marks Done</span>
                </label>
                <label class="tabby-inline-check">
                  <input
                    id="col-requires-approval"
                    type="checkbox"
                    checked={requiresApproval}
                    disabled={saving}
                    onChange={(e) =>
                      setRequiresApproval((e.target as HTMLInputElement).checked)
                    }
                  />
                  <span>Requires approval</span>
                </label>
              </div>
            </div>
          </div>

          <WorkflowInstructionsEditor
            resetKey={`${open}:${column?.id ?? 'new'}:${isNew}`}
            workflows={workflows}
            workflow={workflow}
            draftInstructions={draftInstructions}
            disabled={saving}
            onWorkflowChange={setWorkflow}
            onDraftChange={setDraftInstructions}
            onSaveWorkflow={onSaveWorkflow}
            onBusyChange={setWfBusy}
            onNotify={onNotify}
          />

          {isAuto && (
            <div id="col-auto-fields" class="tabby-col-auto-block">
              <div class="tabby-col-auto-grid">
                <label class="kit-field">
                  <span class="kit-label">Model override</span>
                  <input
                    type="text"
                    class="kit-input"
                    placeholder={defaultModelPlaceholder}
                    value={model}
                    disabled={saving}
                    onInput={(e) => setModel((e.target as HTMLInputElement).value)}
                  />
                </label>

                <label class="kit-field">
                  <span class="kit-label">Parallel runs</span>
                  <input
                    type="number"
                    min={1}
                    max={16}
                    class="kit-input"
                    value={maxParallel}
                    disabled={saving}
                    onInput={(e) =>
                      setMaxParallel(
                        Math.max(1, Math.min(16, Number((e.target as HTMLInputElement).value) || 1)),
                      )
                    }
                  />
                </label>

                <label class="kit-field">
                  <span class="kit-label">Max retries</span>
                  <input
                    type="number"
                    min={0}
                    max={50}
                    class="kit-input"
                    value={maxRetries}
                    disabled={saving}
                    onInput={(e) =>
                      setMaxRetries(
                        Math.max(0, Number((e.target as HTMLInputElement).value) || 0),
                      )
                    }
                  />
                </label>

                <label class="kit-field">
                  <span class="kit-label">Idle timeout (min)</span>
                  <input
                    type="number"
                    min={1}
                    max={480}
                    class="kit-input"
                    placeholder="20"
                    value={idleTimeoutMin}
                    disabled={saving}
                    onInput={(e) => setIdleTimeoutMin((e.target as HTMLInputElement).value)}
                  />
                </label>

                <label class="kit-field">
                  <span class="kit-label">Max timeout (min)</span>
                  <input
                    type="number"
                    min={1}
                    max={720}
                    class="kit-input"
                    placeholder="60"
                    value={hardTimeoutMin}
                    disabled={saving}
                    onInput={(e) => setHardTimeoutMin((e.target as HTMLInputElement).value)}
                  />
                </label>

                <div class="kit-field">
                  <span class="kit-label">Reject target</span>
                  <FilterCombobox
                    value={rejectTo}
                    options={otherColumns.map((other) => ({
                      value: other.id,
                      label: other.label,
                    }))}
                    placeholder="Previous manual"
                    emptyOptionLabel="Previous manual"
                    ariaLabel="Reject target"
                    disabled={saving}
                    onChange={setRejectTo}
                  />
                </div>
              </div>

              <details key={column?.id ?? 'new'} class="col-advanced">
                <summary class="col-advanced-summary">
                  <IconChevronRight size={14} class="col-advanced-chevron" />
                  <span>Advanced quality checks</span>
                  {activeAdvancedCount > 0 && (
                    <span class="col-advanced-badge">{activeAdvancedCount}</span>
                  )}
                </summary>

                <div class="col-advanced-body">
                  <div class="tabby-col-checks-list">
                    <SwitchRow
                      id="col-chk-diff"
                      label="Require code diff"
                      checked={requireDiff}
                      disabled={saving}
                      onChange={setRequireDiff}
                    />
                    <SwitchRow
                      id="col-chk-git"
                      label="Require clean git"
                      checked={requireCleanGit}
                      disabled={saving}
                      onChange={setRequireCleanGit}
                    />
                    <SwitchRow
                      id="col-chk-merge"
                      label="Auto merge"
                      checked={autoMerge}
                      disabled={saving}
                      onChange={setAutoMerge}
                    />
                  </div>

                  <GateCommandsEditor
                    gates={gates}
                    disabled={saving}
                    onChange={setGates}
                  />
                </div>
              </details>
            </div>
          )}
        </div>

        <div class="kit-modal-footer tabby-col-modal-footer">
          {!isNew && column ? (
            <button
              type="button"
              class="kit-btn kit-btn-danger"
              disabled={saving || !canDelete}
              data-kit-tooltip={
                boardLocked
                  ? 'Unlock to reconfigure the board'
                  : canDelete
                    ? `Delete ${column.label}`
                    : 'Keep at least one column on the board'
              }
              onClick={() => onDeleteColumn(column, cardCount)}
            >
              Delete column
            </button>
          ) : (
            <span />
          )}

          <div class="tabby-col-modal-footer-end">
            <button type="button" class="kit-btn" disabled={busy} onClick={onClose}>
              Cancel
            </button>
            <button
              type="submit"
              class="kit-btn kit-btn-primary"
              disabled={busy || !label.trim()}
            >
              {saving ? 'Saving...' : isNew ? 'Add column' : 'Save'}
            </button>
          </div>
        </div>
      </form>
    </dialog>
  );
}

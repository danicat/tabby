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
import { useEffect, useState } from 'preact/hooks';
import type { Workflow } from '../../types';
import { FilterCombobox } from '../FilterCombobox';

function slugifyWorkflowName(rawTitle: string, existing: Set<string>): string {
  const base =
    rawTitle
      .toLowerCase()
      .replace(/[^a-z0-9_-]+/g, '_')
      .replace(/^[^a-z0-9]+|[_-]+$/g, '')
      .slice(0, 44) || 'workflow';
  if (!existing.has(base)) return base;
  let n = 2;
  while (existing.has(`${base}_${n}`)) n++;
  return `${base}_${n}`;
}

interface WorkflowInstructionsEditorProps {
  resetKey: string;
  workflows: Workflow[];
  workflow: string;
  draftInstructions: string;
  disabled: boolean;
  onWorkflowChange: (next: string) => void;
  onDraftChange: (next: string) => void;
  onSaveWorkflow: (input: { name: string; title: string; body: string }) => Promise<void>;
  onBusyChange: (busy: boolean) => void;
  onNotify: (tone: 'info' | 'success' | 'warning' | 'danger', message: string) => void;
}

export function WorkflowInstructionsEditor({
  resetKey,
  workflows,
  workflow,
  draftInstructions,
  disabled,
  onWorkflowChange,
  onDraftChange,
  onSaveWorkflow,
  onBusyChange,
  onNotify,
}: WorkflowInstructionsEditorProps): JSX.Element {
  const [saveAsNewOpen, setSaveAsNewOpen] = useState(false);
  const [newWfName, setNewWfName] = useState('');
  const [wfSaving, setWfSaving] = useState(false);
  const [wfActionError, setWfActionError] = useState<string | null>(null);

  useEffect(() => {
    setSaveAsNewOpen(false);
    setNewWfName('');
    setWfSaving(false);
    setWfActionError(null);
  }, [resetKey]);

  useEffect(() => {
    onBusyChange(wfSaving);
    return () => onBusyChange(false);
  }, [wfSaving, onBusyChange]);

  const busy = disabled || wfSaving;
  const attachedWorkflow = workflow
    ? workflows.find((w) => w.name === workflow) ?? null
    : null;
  const attachedLabel = attachedWorkflow
    ? attachedWorkflow.title || attachedWorkflow.name
    : '';
  const hasMissingWorkflow = Boolean(workflow) && !attachedWorkflow;
  const trimmedDraft = draftInstructions.trim();
  const isModified =
    Boolean(attachedWorkflow) &&
    trimmedDraft !== (attachedWorkflow?.body.trim() ?? '');
  const canPromoteCustom = !workflow && trimmedDraft !== '';

  const handleWorkflowSelectChange = (nextWfName: string) => {
    const prevAttached = attachedWorkflow;
    onWorkflowChange(nextWfName);
    setSaveAsNewOpen(false);
    setNewWfName('');
    setWfActionError(null);
    if (nextWfName) {
      const nextWf = workflows.find((w) => w.name === nextWfName);
      onDraftChange(nextWf?.body ?? '');
    } else if (
      prevAttached &&
      draftInstructions.trim() === prevAttached.body.trim()
    ) {
      onDraftChange('');
    }
  };

  const handleUpdateAttachedWorkflow = async () => {
    if (!attachedWorkflow || busy) return;
    if (!trimmedDraft) {
      setWfActionError('Enter workflow instructions before updating.');
      return;
    }
    setWfSaving(true);
    setWfActionError(null);
    try {
      await onSaveWorkflow({
        name: attachedWorkflow.name,
        title: attachedWorkflow.title || attachedWorkflow.name,
        body: trimmedDraft,
      });
      onDraftChange(trimmedDraft);
      setSaveAsNewOpen(false);
    } catch (err) {
      const msg =
        err instanceof Error
          ? err.message
          : 'Could not update workflow. Try again.';
      setWfActionError(msg);
      onNotify('danger', msg);
    } finally {
      setWfSaving(false);
    }
  };

  const handleSaveAsNewWorkflow = async () => {
    if (busy) return;
    const trimmedTitle = newWfName.trim();
    if (!trimmedTitle) {
      setWfActionError('Enter a name for the new workflow.');
      return;
    }
    if (!trimmedDraft) {
      setWfActionError('Enter workflow instructions before saving.');
      return;
    }
    const existingNames = new Set(workflows.map((w) => w.name));
    const slug = slugifyWorkflowName(trimmedTitle, existingNames);

    setWfSaving(true);
    setWfActionError(null);
    try {
      await onSaveWorkflow({
        name: slug,
        title: trimmedTitle,
        body: trimmedDraft,
      });
      onWorkflowChange(slug);
      onDraftChange(trimmedDraft);
      setSaveAsNewOpen(false);
      setNewWfName('');
    } catch (err) {
      const msg =
        err instanceof Error
          ? err.message
          : 'Could not save new workflow. Try again.';
      setWfActionError(msg);
      onNotify('danger', msg);
    } finally {
      setWfSaving(false);
    }
  };

  const handleResetInstructions = () => {
    if (!attachedWorkflow || busy) return;
    onDraftChange(attachedWorkflow.body);
    setSaveAsNewOpen(false);
    setNewWfName('');
    setWfActionError(null);
  };

  return (
    <>
      <div class="kit-field">
        <label for="col-workflow" class="kit-label">
          Attached workflow
        </label>
        <FilterCombobox
          id="col-workflow"
          value={workflow}
          options={[
            ...workflows.map((wf) => ({
              value: wf.name,
              label: wf.title || wf.name,
              hint: wf.title ? wf.name : undefined,
            })),
            ...(hasMissingWorkflow
              ? [{ value: workflow, label: `${workflow} (not found)` }]
              : []),
          ]}
          placeholder="None"
          emptyOptionLabel="None"
          ariaLabel="Attached workflow"
          disabled={busy}
          onChange={handleWorkflowSelectChange}
        />
      </div>

      <div class="kit-field col-wf-editor-field">
        <label for="col-workflow-instructions" class="kit-label">
          Workflow instructions
        </label>
        <textarea
          id="col-workflow-instructions"
          class="kit-input tabby-textarea col-wf-textarea"
          rows={5}
          placeholder="Write instructions for this column, or attach a reusable workflow above."
          value={draftInstructions}
          disabled={busy}
          onInput={(e) => {
            onDraftChange((e.target as HTMLTextAreaElement).value);
            if (wfActionError) setWfActionError(null);
          }}
        />

        {saveAsNewOpen ? (
          <div class="col-wf-save-as-row" role="group" aria-label="Save as new workflow">
            <input
              id="col-wf-new-name"
              type="text"
              class="kit-input col-wf-new-name-input"
              placeholder="New workflow name"
              value={newWfName}
              disabled={busy}
              autoFocus
              onInput={(e) => {
                setNewWfName((e.target as HTMLInputElement).value);
                if (wfActionError) setWfActionError(null);
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void handleSaveAsNewWorkflow();
                } else if (e.key === 'Escape') {
                  e.preventDefault();
                  e.stopPropagation();
                  setSaveAsNewOpen(false);
                  setWfActionError(null);
                }
              }}
            />
            <button
              type="button"
              class="kit-btn kit-btn-primary tabby-sm-btn"
              disabled={busy || !newWfName.trim() || !trimmedDraft}
              onClick={() => void handleSaveAsNewWorkflow()}
            >
              {wfSaving ? 'Saving...' : 'Save'}
            </button>
            <button
              type="button"
              class="kit-btn tabby-sm-btn"
              disabled={busy}
              onClick={() => {
                setSaveAsNewOpen(false);
                setWfActionError(null);
              }}
            >
              Cancel
            </button>
          </div>
        ) : isModified ? (
          <div class="col-wf-actions" role="region" aria-label="Workflow instruction actions">
            <span class="col-wf-modified-badge">Modified</span>
            <div class="col-wf-actions-end">
              <button
                type="button"
                class="kit-btn tabby-sm-btn col-wf-update-btn"
                disabled={busy || !trimmedDraft}
                onClick={() => void handleUpdateAttachedWorkflow()}
              >
                {wfSaving ? 'Updating...' : `Update "${attachedLabel}"`}
              </button>
              <button
                type="button"
                class="kit-btn tabby-sm-btn"
                disabled={busy || !trimmedDraft}
                onClick={() => {
                  setNewWfName('');
                  setWfActionError(null);
                  setSaveAsNewOpen(true);
                }}
              >
                Save as new
              </button>
              <button
                type="button"
                class="kit-btn kit-btn-ghost tabby-sm-btn"
                disabled={busy}
                onClick={handleResetInstructions}
              >
                Reset
              </button>
            </div>
          </div>
        ) : canPromoteCustom ? (
          <div
            class="col-wf-actions col-wf-actions-end-only"
            role="region"
            aria-label="Workflow instruction actions"
          >
            <button
              type="button"
              class="kit-btn tabby-sm-btn"
              disabled={busy}
              onClick={() => {
                setNewWfName('');
                setWfActionError(null);
                setSaveAsNewOpen(true);
              }}
            >
              Save as workflow
            </button>
          </div>
        ) : null}

        {wfActionError && (
          <p class="col-wf-action-error" role="alert">
            {wfActionError}
          </p>
        )}
      </div>
    </>
  );
}

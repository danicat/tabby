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
import { useState } from 'preact/hooks';
import type { PromptDef } from '../types';

export interface PromptEditorFormProps {
  mode: 'new' | { edit: PromptDef };
  prompts: PromptDef[];
  compact?: boolean;
  onSave: (input: { name: string; body: string; previous_name?: string }) => Promise<void>;
  onDelete: (name: string) => Promise<void>;
  onCancel: () => void;
}

export function PromptEditorForm({
  mode,
  prompts,
  compact = false,
  onSave,
  onDelete,
  onCancel,
}: PromptEditorFormProps): JSX.Element {
  const editing = mode !== 'new' ? mode.edit : null;
  const [name, setName] = useState(editing?.name ?? '');
  const [body, setBody] = useState(editing?.body ?? '');
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    const trimmedName = name.trim();
    const trimmedBody = body.trim();
    if (!trimmedName) {
      setError('Enter a prompt name before saving.');
      return;
    }
    const duplicate = prompts.some((p) => {
      if (editing && p.name.toLowerCase() === editing.name.toLowerCase()) return false;
      return p.name.toLowerCase() === trimmedName.toLowerCase();
    });
    if (duplicate) {
      setError(`A prompt named "${trimmedName}" already exists. Edit it or choose another name.`);
      return;
    }
    if (!trimmedBody) {
      setError('Enter prompt text before saving.');
      return;
    }

    setError(null);
    setSaving(true);
    try {
      await onSave({
        name: trimmedName,
        body: trimmedBody,
        previous_name: editing?.name,
      });
      onCancel();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not save this prompt. Try again.');
    } finally {
      setSaving(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!editing || saving) return;
    setError(null);
    setSaving(true);
    try {
      await onDelete(editing.name);
      onCancel();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not delete this prompt. Try again.');
    } finally {
      setSaving(false);
    }
  };

  const btnCls = compact ? ' tabby-sm-btn' : '';

  return (
    <form
      class={compact ? 'tabby-sp-prompt-card' : 'tabby-wf-editor'}
      onSubmit={(e) => void handleSubmit(e)}
      noValidate
    >
      <div class={compact ? 'tabby-sp-prompt-head-row' : 'tabby-wf-editor-head'}>
        {compact ? (
          <span class="tabby-sp-prompt-title">
            {editing ? `Edit ${editing.name}` : 'New prompt'}
          </span>
        ) : (
          <div class="tabby-wf-editor-title-wrap">
            <h1 class="tabby-wf-heading">
              {editing ? `Edit ${editing.name}` : 'New prompt'}
            </h1>
          </div>
        )}
        <button
          type="button"
          class={compact ? 'kit-btn kit-btn-ghost tabby-sm-btn' : 'kit-btn'}
          disabled={saving}
          onClick={onCancel}
        >
          {compact ? 'Back' : 'Back to list'}
        </button>
      </div>

      {error && (
        <div
          class={
            compact
              ? 'kit-notice-banner kit-notice-banner-danger'
              : 'kit-notice-banner kit-notice-banner-danger tabby-wf-alert'
          }
          role="alert"
        >
          <span class="kit-notice-banner-text">{error}</span>
        </div>
      )}

      <label class="kit-field">
        <span class="kit-label">Name *</span>
        <input
          id={compact ? undefined : 'prompt-name-input'}
          type="text"
          class="kit-input"
          placeholder="e.g. PO: Game Studio"
          value={name}
          disabled={saving}
          required
          autoFocus={!compact && !editing}
          onInput={(e) => {
            setName((e.target as HTMLInputElement).value);
            if (error) setError(null);
          }}
        />
      </label>

      <label class="kit-field">
        <span class="kit-label">Prompt *</span>
        <textarea
          id={compact ? undefined : 'prompt-body-input'}
          class={
            compact
              ? 'kit-input tabby-textarea'
              : 'kit-input tabby-textarea tabby-wf-rules-textarea'
          }
          rows={compact ? 6 : 9}
          placeholder="Write a reusable prompt you can send or attach in the Side Pane."
          value={body}
          disabled={saving}
          required
          autoFocus={!compact && Boolean(editing)}
          onInput={(e) => {
            setBody((e.target as HTMLTextAreaElement).value);
            if (error) setError(null);
          }}
        />
      </label>

      <div class={compact ? 'tabby-sp-prompt-actions' : 'tabby-wf-editor-foot'}>
        <div class={compact ? undefined : 'tabby-wf-editor-foot-start'}>
          {editing && !confirmDelete && (
            <button
              type="button"
              class={`kit-btn kit-btn-danger${btnCls}`}
              disabled={saving}
              onClick={() => setConfirmDelete(true)}
            >
              Delete
            </button>
          )}
          {editing && confirmDelete && (
            <div class="tabby-wf-delete-guard" role="group" aria-label="Confirm prompt deletion">
              {!compact && <span class="tabby-wf-delete-prompt">Delete this prompt?</span>}
              <button
                type="button"
                class="kit-btn tabby-sm-btn"
                disabled={saving}
                onClick={() => setConfirmDelete(false)}
              >
                Keep
              </button>
              <button
                type="button"
                class="kit-btn kit-btn-danger tabby-sm-btn"
                disabled={saving}
                onClick={() => void handleConfirmDelete()}
              >
                {saving ? 'Deleting...' : 'Confirm delete'}
              </button>
            </div>
          )}
        </div>

        <div class={compact ? 'tabby-sp-prompt-actions' : 'tabby-wf-editor-foot-end'}>
          <button
            type="button"
            class={`kit-btn${btnCls}`}
            disabled={saving}
            onClick={onCancel}
          >
            Cancel
          </button>
          <button
            type="submit"
            class={`kit-btn kit-btn-primary${btnCls}`}
            disabled={saving}
          >
            {saving ? 'Saving...' : 'Save'}
          </button>
        </div>
      </div>
    </form>
  );
}

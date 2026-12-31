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
import { IconPlus } from '../icons';
import type { PromptDef } from '../types';

export const PROMPTS_HINT =
  'Prompts are just a drawer for storing, managing and sending reusable prompts to the current agent session';

interface PromptsViewProps {
  prompts: PromptDef[];
  onSavePrompt: (input: { name: string; body: string; previous_name?: string }) => Promise<void>;
  onDeletePrompt: (name: string) => Promise<void>;
  onEditingChange?: (editing: boolean) => void;
}

type EditorMode =
  | { kind: 'list' }
  | { kind: 'new' }
  | { kind: 'edit'; originalName: string };

export function PromptsView({
  prompts,
  onSavePrompt,
  onDeletePrompt,
  onEditingChange,
}: PromptsViewProps): JSX.Element {
  const [editor, setEditor] = useState<EditorMode>({ kind: 'list' });
  const [name, setName] = useState('');
  const [body, setBody] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);

  const isEditing = editor.kind !== 'list';

  useEffect(() => {
    onEditingChange?.(isEditing);
    return () => {
      onEditingChange?.(false);
    };
  }, [isEditing, onEditingChange]);

  const openNew = () => {
    setName('');
    setBody('');
    setError(null);
    setConfirmDelete(false);
    setEditor({ kind: 'new' });
  };

  const openEdit = (prompt: PromptDef) => {
    setName(prompt.name);
    setBody(prompt.body);
    setError(null);
    setConfirmDelete(false);
    setEditor({ kind: 'edit', originalName: prompt.name });
  };

  const backToList = () => {
    if (saving) return;
    setError(null);
    setConfirmDelete(false);
    setEditor({ kind: 'list' });
  };

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    const trimmedName = name.trim();
    const trimmedBody = body.trim();
    if (!trimmedName) {
      setError('Enter a prompt name before saving.');
      return;
    }
    const duplicate = prompts.some((p) => {
      if (editor.kind === 'edit' && p.name.toLowerCase() === editor.originalName.toLowerCase()) {
        return false;
      }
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
      await onSavePrompt({
        name: trimmedName,
        body: trimmedBody,
        previous_name: editor.kind === 'edit' ? editor.originalName : undefined,
      });
      setConfirmDelete(false);
      setEditor({ kind: 'list' });
    } catch (err) {
      setError(
        err instanceof Error ? err.message : 'Could not save this prompt. Try again.',
      );
    } finally {
      setSaving(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (editor.kind !== 'edit' || saving) return;
    setError(null);
    setSaving(true);
    try {
      await onDeletePrompt(editor.originalName);
      setConfirmDelete(false);
      setEditor({ kind: 'list' });
    } catch (err) {
      setError(
        err instanceof Error ? err.message : 'Could not delete this prompt. Try again.',
      );
    } finally {
      setSaving(false);
    }
  };

  if (editor.kind !== 'list') {
    return (
      <section class="tabby-workflows" aria-label="Prompt editor">
        <form class="tabby-wf-editor" onSubmit={handleSubmit} noValidate>
          <div class="tabby-wf-editor-head">
            <div class="tabby-wf-editor-title-wrap">
              <h1 class="tabby-wf-heading">
                {editor.kind === 'new' ? 'New prompt' : `Edit ${editor.originalName}`}
              </h1>
            </div>
            <button
              type="button"
              class="kit-btn"
              disabled={saving}
              onClick={backToList}
            >
              Back to list
            </button>
          </div>

          {error && (
            <div class="kit-notice-banner kit-notice-banner-danger tabby-wf-alert" role="alert">
              <span class="kit-notice-banner-text">{error}</span>
            </div>
          )}

          <label class="kit-field">
            <span class="kit-label">Name *</span>
            <input
              id="prompt-name-input"
              type="text"
              class="kit-input"
              placeholder="e.g. PO: Game Studio"
              value={name}
              disabled={saving}
              required
              autoFocus={editor.kind === 'new'}
              onInput={(e) => {
                setName((e.target as HTMLInputElement).value);
                if (error) setError(null);
              }}
            />
          </label>

          <label class="kit-field">
            <span class="kit-label">Prompt *</span>
            <textarea
              id="prompt-body-input"
              class="kit-input tabby-textarea tabby-wf-rules-textarea"
              rows={9}
              placeholder="Write a reusable prompt you can send or attach in the Side Pane."
              value={body}
              disabled={saving}
              required
              autoFocus={editor.kind === 'edit'}
              onInput={(e) => {
                setBody((e.target as HTMLTextAreaElement).value);
                if (error) setError(null);
              }}
            />
          </label>

          <div class="tabby-wf-editor-foot">
            <div class="tabby-wf-editor-foot-start">
              {editor.kind === 'edit' && !confirmDelete && (
                <button
                  type="button"
                  class="kit-btn kit-btn-danger"
                  disabled={saving}
                  onClick={() => setConfirmDelete(true)}
                >
                  Delete
                </button>
              )}

              {editor.kind === 'edit' && confirmDelete && (
                <div class="tabby-wf-delete-guard" role="group" aria-label="Confirm prompt deletion">
                  <span class="tabby-wf-delete-prompt">Delete this prompt?</span>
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

            <div class="tabby-wf-editor-foot-end">
              <button
                type="button"
                class="kit-btn"
                disabled={saving}
                onClick={backToList}
              >
                Cancel
              </button>
              <button
                type="submit"
                class="kit-btn kit-btn-primary"
                disabled={saving}
              >
                {saving ? 'Saving...' : 'Save'}
              </button>
            </div>
          </div>
        </form>
      </section>
    );
  }

  return (
    <section class="tabby-workflows" aria-label="Reusable prompts">
      <div class="tabby-wf-topbar">
        <div class="tabby-wf-title-block">
          <h1 class="tabby-wf-heading">Prompts</h1>
          <p class="tabby-wf-subtitle">{PROMPTS_HINT}</p>
        </div>

        <button
          type="button"
          class="kit-btn kit-btn-primary"
          onClick={openNew}
        >
          <IconPlus size={15} />
          <span>New prompt</span>
        </button>
      </div>

      {prompts.length === 0 ? (
        <div class="tabby-wf-empty">
          <p class="tabby-wf-empty-title">No prompts saved yet.</p>
          <p class="tabby-wf-empty-detail">{PROMPTS_HINT}.</p>
          <button
            type="button"
            class="kit-btn kit-btn-primary"
            onClick={openNew}
          >
            <IconPlus size={15} />
            <span>New prompt</span>
          </button>
        </div>
      ) : (
        <div class="tabby-wf-list">
          {prompts.map((prompt) => (
            <article key={prompt.name} class="tabby-wf-card" data-prompt-name={prompt.name}>
              <div class="tabby-wf-card-head">
                <div class="tabby-wf-card-meta">
                  <h2 class="tabby-wf-card-title">{prompt.name}</h2>
                </div>
                <div class="tabby-wf-card-end">
                  <button
                    type="button"
                    class="kit-btn tabby-wf-edit-btn"
                    onClick={() => openEdit(prompt)}
                  >
                    Edit
                  </button>
                </div>
              </div>

              <p class="tabby-wf-card-body">{prompt.body}</p>
            </article>
          ))}
        </div>
      )}
    </section>
  );
}

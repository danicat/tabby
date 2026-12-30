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
import { useEffect, useMemo, useState } from 'preact/hooks';
import { IconPlus } from '../icons';
import type { Board, Workflow } from '../types';

const WORKFLOW_ID_RE = /^[a-z0-9][a-z0-9_-]{0,47}$/;

interface WorkflowsViewProps {
  board: Board;
  workflows: Workflow[];
  onSaveWorkflow: (input: { name: string; title: string; body: string }) => Promise<void>;
  onDeleteWorkflow: (name: string) => Promise<void>;
  onEditingChange?: (editing: boolean) => void;
}

type EditorMode =
  | { kind: 'list' }
  | { kind: 'new' }
  | { kind: 'edit'; originalName: string; originalTitle: string };

export function WorkflowsView({
  board,
  workflows,
  onSaveWorkflow,
  onDeleteWorkflow,
  onEditingChange,
}: WorkflowsViewProps): JSX.Element {
  const [editor, setEditor] = useState<EditorMode>({ kind: 'list' });
  const [name, setName] = useState('');
  const [title, setTitle] = useState('');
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

  const columnsByWorkflow = useMemo(() => {
    const map = new Map<string, string[]>();
    for (const col of board.columns) {
      const wf = col.workflow?.trim();
      if (!wf) continue;
      const list = map.get(wf);
      if (list) {
        list.push(col.label);
      } else {
        map.set(wf, [col.label]);
      }
    }
    return map;
  }, [board.columns]);

  const openNew = () => {
    setName('');
    setTitle('');
    setBody('');
    setError(null);
    setConfirmDelete(false);
    setEditor({ kind: 'new' });
  };

  const openEdit = (wf: Workflow) => {
    setName(wf.name);
    setTitle(wf.title ?? '');
    setBody(wf.body);
    setError(null);
    setConfirmDelete(false);
    setEditor({
      kind: 'edit',
      originalName: wf.name,
      originalTitle: wf.title || wf.name,
    });
  };

  const backToList = () => {
    if (saving) return;
    setError(null);
    setConfirmDelete(false);
    setEditor({ kind: 'list' });
  };

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    const normalizedName = name.trim().toLowerCase();
    const trimmedTitle = title.trim();
    const trimmedBody = body.trim();

    if (!WORKFLOW_ID_RE.test(normalizedName)) {
      setError(
        'Workflow ID must start with a lowercase letter or digit and use only lowercase letters, digits, hyphens, or underscores (1 to 48 characters).',
      );
      return;
    }

    if (
      editor.kind === 'new' &&
      workflows.some((w) => w.name === normalizedName)
    ) {
      setError(
        `A workflow with ID "${normalizedName}" already exists. Edit it from the list or choose another ID.`,
      );
      return;
    }

    if (!trimmedBody) {
      setError('Enter workflow rules before saving.');
      return;
    }

    setError(null);
    setSaving(true);
    try {
      await onSaveWorkflow({
        name: normalizedName,
        title: trimmedTitle,
        body: trimmedBody,
      });
      setConfirmDelete(false);
      setEditor({ kind: 'list' });
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : 'Could not save this workflow. Check your input and try again.',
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
      await onDeleteWorkflow(editor.originalName);
      setConfirmDelete(false);
      setEditor({ kind: 'list' });
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : 'Could not delete this workflow. Try again.',
      );
    } finally {
      setSaving(false);
    }
  };

  if (editor.kind !== 'list') {
    const attachedCols =
      editor.kind === 'edit' ? (columnsByWorkflow.get(editor.originalName) ?? []) : [];

    return (
      <section class="tabby-workflows" aria-label="Workflow editor">
        <form class="tabby-wf-editor" onSubmit={handleSubmit} noValidate>
          <div class="tabby-wf-editor-head">
            <div class="tabby-wf-editor-title-wrap">
              <h1 class="tabby-wf-heading">
                {editor.kind === 'new'
                  ? 'New workflow'
                  : `Edit ${title.trim() || editor.originalTitle}`}
              </h1>
              {editor.kind === 'edit' && (
                <span class="tabby-wf-slug">{editor.originalName}</span>
              )}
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

          <div class="tabby-wf-meta-grid">
            <label class="kit-field">
              <span class="kit-label">Workflow ID</span>
              <input
                id="wf-id-input"
                type="text"
                class="kit-input tabby-wf-mono-input"
                placeholder="e.g. code_review"
                value={name}
                disabled={editor.kind === 'edit' || saving}
                required
                autoFocus={editor.kind === 'new'}
                onInput={(e) => {
                  setName((e.target as HTMLInputElement).value);
                  if (error) setError(null);
                }}
              />
            </label>

            <label class="kit-field">
              <span class="kit-label">Title</span>
              <input
                id="wf-title-input"
                type="text"
                class="kit-input"
                placeholder="e.g. Code Review"
                value={title}
                disabled={saving}
                autoFocus={editor.kind === 'edit'}
                onInput={(e) => setTitle((e.target as HTMLInputElement).value)}
              />
            </label>
          </div>

          <label class="kit-field">
            <span class="kit-label">Workflow rules</span>
            <textarea
              id="wf-body-input"
              class="kit-input tabby-textarea tabby-wf-rules-textarea"
              rows={10}
              placeholder="Write plain-English steps that agents or people follow in columns using this workflow."
              value={body}
              disabled={saving}
              required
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
                <div class="tabby-wf-delete-guard" role="group" aria-label="Confirm workflow deletion">
                  <span class="tabby-wf-delete-prompt">
                    {attachedCols.length > 0
                      ? `Detach from ${attachedCols.join(', ')} and delete?`
                      : 'Delete this workflow?'}
                  </span>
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
    <section class="tabby-workflows" aria-label="Workflows">
      <div class="tabby-wf-topbar">
        <div class="tabby-wf-title-block">
          <h1 class="tabby-wf-heading">Workflows</h1>
          <p class="tabby-wf-subtitle">Reusable rules attached to board columns.</p>
        </div>

        <button
          type="button"
          class="kit-btn kit-btn-primary"
          onClick={openNew}
        >
          <IconPlus size={15} />
          <span>New workflow</span>
        </button>
      </div>

      {workflows.length === 0 ? (
        <div class="tabby-wf-empty">
          <p class="tabby-wf-empty-title">No workflows yet.</p>
          <p class="tabby-wf-empty-detail">
            Create a reusable workflow to attach consistent rules to any board column.
          </p>
          <button
            type="button"
            class="kit-btn kit-btn-primary"
            onClick={openNew}
          >
            <IconPlus size={15} />
            <span>New workflow</span>
          </button>
        </div>
      ) : (
        <div class="tabby-wf-list">
          {workflows.map((wf) => {
            const attachedCols = columnsByWorkflow.get(wf.name) ?? [];
            return (
              <article key={wf.name} class="tabby-wf-card" data-workflow-name={wf.name}>
                <div class="tabby-wf-card-head">
                  <div class="tabby-wf-card-meta">
                    <h2 class="tabby-wf-card-title">{wf.title || wf.name}</h2>
                  </div>
                  <div class="tabby-wf-card-end">
                    <span class="tabby-wf-usage">
                      {attachedCols.length > 0
                        ? `Used in: ${attachedCols.join(', ')}`
                        : 'Unused'}
                    </span>
                    <button
                      type="button"
                      class="kit-btn tabby-wf-edit-btn"
                      onClick={() => openEdit(wf)}
                    >
                      Edit
                    </button>
                  </div>
                </div>

                <p class="tabby-wf-card-body">{wf.body}</p>
              </article>
            );
          })}
        </div>
      )}
    </section>
  );
}

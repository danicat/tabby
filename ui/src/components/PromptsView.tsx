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
import { PromptEditorForm } from './PromptEditorForm';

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
  | { kind: 'edit'; prompt: PromptDef };

export function PromptsView({
  prompts,
  onSavePrompt,
  onDeletePrompt,
  onEditingChange,
}: PromptsViewProps): JSX.Element {
  const [editor, setEditor] = useState<EditorMode>({ kind: 'list' });

  const isEditing = editor.kind !== 'list';

  useEffect(() => {
    onEditingChange?.(isEditing);
    return () => {
      onEditingChange?.(false);
    };
  }, [isEditing, onEditingChange]);

  const openNew = () => setEditor({ kind: 'new' });
  const openEdit = (prompt: PromptDef) => setEditor({ kind: 'edit', prompt });
  const backToList = () => setEditor({ kind: 'list' });

  if (editor.kind !== 'list') {
    return (
      <section class="tabby-workflows" aria-label="Prompt editor">
        <PromptEditorForm
          key={editor.kind === 'new' ? 'new' : editor.prompt.name}
          mode={editor.kind === 'new' ? 'new' : { edit: editor.prompt }}
          prompts={prompts}
          onSave={onSavePrompt}
          onDelete={onDeletePrompt}
          onCancel={backToList}
        />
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

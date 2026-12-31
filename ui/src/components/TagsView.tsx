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
import {
  HEX_COLOR_RE,
  normalizeTagKey,
  renderTagPill,
  TAG_PRESETS,
  validateTagName,
} from '../tags';
import type { CardSummary, TagDef } from '../types';

const DEFAULT_TEXT_PICKER = '#4a356e';
const DEFAULT_BG_PICKER = '#f0ecfa';

interface TagsViewProps {
  tags: TagDef[];
  cards: CardSummary[];
  onSaveTag: (input: {
    name: string;
    color?: string;
    background?: string;
    description?: string;
    skip_git_gates?: boolean;
  }) => Promise<void>;
  onDeleteTag: (name: string) => Promise<void>;
  onEditingChange?: (editing: boolean) => void;
}

type EditorMode =
  | { kind: 'list' }
  | { kind: 'new'; prefilled?: boolean }
  | { kind: 'edit'; originalName: string };

function formatCardCount(count: number): string {
  return count === 1 ? '1 card' : `${count} cards`;
}

export function TagsView({
  tags,
  cards,
  onSaveTag,
  onDeleteTag,
  onEditingChange,
}: TagsViewProps): JSX.Element {
  const [editor, setEditor] = useState<EditorMode>({ kind: 'list' });
  const [name, setName] = useState('');
  const [color, setColor] = useState('');
  const [background, setBackground] = useState('');
  const [description, setDescription] = useState('');
  const [skipGitGates, setSkipGitGates] = useState(false);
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

  const cardCountByTag = useMemo(() => {
    const counts = new Map<string, number>();
    for (const card of cards) {
      if (!card.tags) continue;
      const seenOnCard = new Set<string>();
      for (const raw of card.tags) {
        const key = normalizeTagKey(raw);
        if (!key || seenOnCard.has(key)) continue;
        seenOnCard.add(key);
        counts.set(key, (counts.get(key) ?? 0) + 1);
      }
    }
    return counts;
  }, [cards]);

  const configuredKeys = useMemo(() => {
    const set = new Set<string>();
    for (const t of tags) {
      set.add(normalizeTagKey(t.name));
    }
    return set;
  }, [tags]);

  const unstyledTags = useMemo(() => {
    const items: Array<{ name: string; count: number }> = [];
    cardCountByTag.forEach((count, key) => {
      if (!configuredKeys.has(key)) {
        items.push({ name: key, count });
      }
    });
    return items.sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));
  }, [cardCountByTag, configuredKeys]);

  const openNew = (prefillName = '') => {
    setName(prefillName);
    setColor('');
    setBackground('');
    setDescription('');
    setSkipGitGates(false);
    setError(null);
    setConfirmDelete(false);
    setEditor({ kind: 'new', prefilled: Boolean(prefillName) });
  };

  const openEdit = (tag: TagDef) => {
    setName(tag.name);
    setColor(tag.color ?? '');
    setBackground(tag.background ?? '');
    setDescription(tag.description ?? '');
    setSkipGitGates(Boolean(tag.skip_git_gates));
    setError(null);
    setConfirmDelete(false);
    setEditor({ kind: 'edit', originalName: tag.name });
  };

  const backToList = () => {
    if (saving) return;
    setError(null);
    setConfirmDelete(false);
    setEditor({ kind: 'list' });
  };

  const applyPreset = (presetColor: string, presetBg: string) => {
    setColor(presetColor);
    setBackground(presetBg);
    if (error) setError(null);
  };

  const resetColors = () => {
    setColor('');
    setBackground('');
    if (error) setError(null);
  };

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    const displayName = name.trim();
    const normalizedKey = normalizeTagKey(displayName);
    const trimmedColor = color.trim().toLowerCase();
    const trimmedBg = background.trim().toLowerCase();
    const trimmedDesc = description.trim();

    const nameErr = validateTagName(displayName);
    if (nameErr) {
      setError(nameErr);
      return;
    }

    if (
      editor.kind === 'new' &&
      tags.some((t) => normalizeTagKey(t.name) === normalizedKey)
    ) {
      setError(
        `A style for "${displayName}" already exists. Edit it from the list or choose another tag name.`,
      );
      return;
    }

    if (trimmedColor && !HEX_COLOR_RE.test(trimmedColor)) {
      setError('Text color must be a 6-digit hex value like #3e3582, or left blank for default.');
      return;
    }

    if (trimmedBg && !HEX_COLOR_RE.test(trimmedBg)) {
      setError('Background color must be a 6-digit hex value like #eeecfc, or left blank for default.');
      return;
    }

    setError(null);
    setSaving(true);
    try {
      await onSaveTag({
        name: displayName,
        color: trimmedColor,
        background: trimmedBg,
        description: trimmedDesc,
        skip_git_gates: skipGitGates,
      });
      setConfirmDelete(false);
      setEditor({ kind: 'list' });
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : 'Could not save this tag style. Check your input and try again.',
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
      await onDeleteTag(editor.originalName);
      setConfirmDelete(false);
      setEditor({ kind: 'list' });
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : 'Could not delete this tag style. Try again.',
      );
    } finally {
      setSaving(false);
    }
  };

  if (editor.kind !== 'list') {
    const previewName = name.trim() || 'tag-name';
    const previewDef: TagDef = {
      name: previewName,
      color: HEX_COLOR_RE.test(color.trim()) ? color.trim().toLowerCase() : undefined,
      background: HEX_COLOR_RE.test(background.trim())
        ? background.trim().toLowerCase()
        : undefined,
      description: description.trim() || undefined,
    };
    const pickerColor = HEX_COLOR_RE.test(color.trim())
      ? color.trim().toLowerCase()
      : DEFAULT_TEXT_PICKER;
    const pickerBg = HEX_COLOR_RE.test(background.trim())
      ? background.trim().toLowerCase()
      : DEFAULT_BG_PICKER;
    const hasCustomColors = Boolean(color.trim() || background.trim());

    return (
      <section class="tabby-tags-view" aria-label="Tag editor">
        <form class="tabby-wf-editor tabby-tag-editor" onSubmit={handleSubmit} noValidate>
          <div class="tabby-wf-editor-head">
            <div class="tabby-wf-editor-title-wrap">
              <h1 class="tabby-wf-heading">
                {editor.kind === 'new'
                  ? editor.prefilled
                    ? `Customize ${name}`
                    : 'New tag'
                  : `Edit ${editor.originalName}`}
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

          <div class="tabby-tag-preview-box">
            <span class="tabby-tag-preview-label">Preview</span>
            <div class="tabby-tag-preview-stage">
              {renderTagPill({
                name: previewName,
                def: previewDef,
                class: 'tabby-tag-preview-pill',
              })}
              {skipGitGates && (
                <span class="tabby-tag-gate-badge">Skips Git gates</span>
              )}
              {description.trim() && (
                <span class="tabby-tag-preview-desc">{description.trim()}</span>
              )}
            </div>
          </div>

          <label class="kit-field">
            <span class="kit-label">Tag name</span>
            <input
              id="tag-name-input"
              type="text"
              class="kit-input tabby-wf-mono-input"
              placeholder="e.g. bug, ui, release/v1"
              value={name}
              disabled={editor.kind === 'edit' || saving}
              required
              autoFocus={editor.kind === 'new' && !editor.prefilled}
              onInput={(e) => {
                setName((e.target as HTMLInputElement).value);
                if (error) setError(null);
              }}
            />
          </label>

          <div class="kit-field">
            <div class="tabby-tag-field-head">
              <span class="kit-label">Color presets</span>
              {hasCustomColors && (
                <button
                  type="button"
                  class="tabby-link-btn"
                  disabled={saving}
                  onClick={resetColors}
                >
                  Reset to default
                </button>
              )}
            </div>
            <div class="tabby-tag-presets" role="group" aria-label="Color presets">
              {TAG_PRESETS.map((preset) => {
                const isSelected =
                  color.trim().toLowerCase() === preset.color &&
                  background.trim().toLowerCase() === preset.background;
                return (
                  <button
                    key={preset.id}
                    type="button"
                    class={`tabby-tag-preset-btn${isSelected ? ' is-selected' : ''}`}
                    style={{
                      color: preset.color,
                      backgroundColor: preset.background,
                    }}
                    aria-pressed={isSelected}
                    disabled={saving}
                    onClick={() => applyPreset(preset.color, preset.background)}
                  >
                    {preset.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div class="tabby-tag-color-grid">
            <label class="kit-field">
              <span class="kit-label">Text color</span>
              <div class="tabby-color-input-row">
                <input
                  type="color"
                  class="tabby-color-swatch"
                  aria-label="Pick text color"
                  value={pickerColor}
                  disabled={saving}
                  onInput={(e) => {
                    setColor((e.target as HTMLInputElement).value.toLowerCase());
                    if (error) setError(null);
                  }}
                />
                <input
                  id="tag-color-input"
                  type="text"
                  class="kit-input tabby-wf-mono-input"
                  placeholder={DEFAULT_TEXT_PICKER}
                  maxLength={7}
                  value={color}
                  disabled={saving}
                  onInput={(e) => {
                    setColor((e.target as HTMLInputElement).value);
                    if (error) setError(null);
                  }}
                />
              </div>
            </label>

            <label class="kit-field">
              <span class="kit-label">Background</span>
              <div class="tabby-color-input-row">
                <input
                  type="color"
                  class="tabby-color-swatch"
                  aria-label="Pick background color"
                  value={pickerBg}
                  disabled={saving}
                  onInput={(e) => {
                    setBackground((e.target as HTMLInputElement).value.toLowerCase());
                    if (error) setError(null);
                  }}
                />
                <input
                  id="tag-bg-input"
                  type="text"
                  class="kit-input tabby-wf-mono-input"
                  placeholder={DEFAULT_BG_PICKER}
                  maxLength={7}
                  value={background}
                  disabled={saving}
                  onInput={(e) => {
                    setBackground((e.target as HTMLInputElement).value);
                    if (error) setError(null);
                  }}
                />
              </div>
            </label>
          </div>

          <label class="tabby-settings-toggle-row">
            <input
              id="tag-skip-git-gates-input"
              type="checkbox"
              class="tabby-inline-checkbox"
              checked={skipGitGates}
              disabled={saving}
              onChange={(e) => {
                setSkipGitGates((e.target as HTMLInputElement).checked);
                if (error) setError(null);
              }}
            />
            <span class="tabby-settings-toggle-copy">
              <span class="kit-label">Skip Git gates</span>
              <span class="tabby-muted-text">
                Cards with this tag skip diff, clean-tree, and auto-merge checks. Column verification commands still run.
              </span>
            </span>
          </label>

          <label class="kit-field">
            <span class="kit-label">Description</span>
            <textarea
              id="tag-desc-input"
              class="kit-textarea tabby-tag-desc-input"
              rows={5}
              placeholder="Shown on hover and included in the task prompt when an agent runs a card with this tag"
              value={description}
              disabled={saving}
              autoFocus={editor.kind === 'edit' || Boolean(editor.kind === 'new' && editor.prefilled)}
              onInput={(e) => {
                setDescription((e.target as HTMLTextAreaElement).value);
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
                <div class="tabby-wf-delete-guard" role="group" aria-label="Confirm tag deletion">
                  <span class="tabby-wf-delete-prompt">
                    Remove custom style? Cards keep this tag.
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
    <section class="tabby-tags-view" aria-label="Tags">
      <div class="tabby-wf-topbar">
        <div class="tabby-wf-title-block">
          <h1 class="tabby-wf-heading">Tags</h1>
          <p class="tabby-wf-subtitle">
            Set colors and descriptions for tags on your board.
          </p>
        </div>

        <button
          type="button"
          class="kit-btn kit-btn-primary"
          onClick={() => openNew()}
        >
          <IconPlus size={15} />
          <span>New tag</span>
        </button>
      </div>

      {tags.length === 0 ? (
        <div class="tabby-wf-empty">
          <p class="tabby-wf-empty-title">No custom tag styles yet.</p>
          <p class="tabby-wf-empty-detail">
            Give your most-used tags distinct colors and hover descriptions so cards scan at a glance.
          </p>
          <button
            type="button"
            class="kit-btn kit-btn-primary"
            onClick={() => openNew()}
          >
            <IconPlus size={15} />
            <span>New tag</span>
          </button>
        </div>
      ) : (
        <div class="tabby-tag-list">
          {tags.map((tag) => {
            const count = cardCountByTag.get(normalizeTagKey(tag.name)) ?? 0;
            return (
              <article key={tag.name} class="tabby-tag-card" data-tag-name={tag.name}>
                <div class="tabby-tag-card-start">
                  {renderTagPill({ name: tag.name, def: tag, class: 'tabby-tag-row-pill' })}
                  {tag.skip_git_gates && (
                    <span class="tabby-tag-gate-badge">Skips Git gates</span>
                  )}
                  {tag.description ? (
                    <span class="tabby-tag-card-desc">{tag.description}</span>
                  ) : (
                    <span class="tabby-tag-card-desc is-empty">No description</span>
                  )}
                </div>
                <div class="tabby-tag-card-end">
                  <span class="tabby-tag-card-count">{formatCardCount(count)}</span>
                  <button
                    type="button"
                    class="kit-btn tabby-wf-edit-btn"
                    onClick={() => openEdit(tag)}
                  >
                    Edit
                  </button>
                </div>
              </article>
            );
          })}
        </div>
      )}

      {unstyledTags.length > 0 && (
        <section class="tabby-unstyled-tags" aria-label="Tags on cards without custom styles">
          <div class="tabby-unstyled-head">
            <h2 class="tabby-unstyled-title">Tags on cards without custom styles</h2>
            <span class="tabby-unstyled-count">{unstyledTags.length}</span>
          </div>

          <div class="tabby-unstyled-grid">
            {unstyledTags.map((item) => (
              <div key={item.name} class="tabby-unstyled-row">
                <div class="tabby-unstyled-row-start">
                  {renderTagPill({ name: item.name })}
                  <span class="tabby-tag-card-count">{formatCardCount(item.count)}</span>
                </div>
                <button
                  type="button"
                  class="kit-btn tabby-sm-btn"
                  onClick={() => openNew(item.name)}
                >
                  Customize
                </button>
              </div>
            ))}
          </div>
        </section>
      )}
    </section>
  );
}

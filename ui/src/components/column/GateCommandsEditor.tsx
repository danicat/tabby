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
import { IconPlus, IconTrash } from '../../icons';
import type { GateCmd } from '../../types';

const NS_PER_SEC = 1_000_000_000;

interface GateCommandsEditorProps {
  gates: GateCmd[];
  disabled: boolean;
  onChange: (next: GateCmd[]) => void;
}

export function GateCommandsEditor({
  gates,
  disabled,
  onChange,
}: GateCommandsEditorProps): JSX.Element {
  const updateGate = (idx: number, patch: Partial<GateCmd>) => {
    onChange(gates.map((g, i) => (i === idx ? { ...g, ...patch } : g)));
  };

  return (
    <div class="tabby-gates-editor">
      <div class="tabby-gates-head">
        <span class="kit-label">Verification commands</span>
        <button
          type="button"
          class="kit-btn kit-btn-ghost tabby-sm-btn"
          disabled={disabled}
          onClick={() =>
            onChange([
              ...gates,
              { name: 'tests', command: '', timeout: 120 * NS_PER_SEC },
            ])
          }
        >
          <IconPlus size={12} />
          <span>Add command</span>
        </button>
      </div>

      {gates.map((gate, gIdx) => (
        <div key={gIdx} class="tabby-gate-edit-row">
          <input
            type="text"
            class="kit-input"
            placeholder="Name"
            value={gate.name}
            disabled={disabled}
            onInput={(e) =>
              updateGate(gIdx, { name: (e.target as HTMLInputElement).value })
            }
          />
          <input
            type="text"
            class="kit-input"
            placeholder="Command (e.g. go test ./...)"
            value={gate.command}
            disabled={disabled}
            onInput={(e) =>
              updateGate(gIdx, { command: (e.target as HTMLInputElement).value })
            }
          />
          <input
            type="number"
            min={0}
            class="kit-input"
            placeholder="Sec"
            aria-label="Command timeout in seconds"
            value={gate.timeout ? Math.round(gate.timeout / NS_PER_SEC) : ''}
            disabled={disabled}
            onInput={(e) => {
              const secs = Number((e.target as HTMLInputElement).value);
              updateGate(gIdx, {
                timeout: secs > 0 ? Math.round(secs * NS_PER_SEC) : 0,
              });
            }}
          />
          <button
            type="button"
            class="kit-btn kit-btn-ghost kit-btn-icon tabby-xs-icon-btn"
            aria-label="Remove verification command"
            data-kit-tooltip="Remove command"
            disabled={disabled}
            onClick={() => onChange(gates.filter((_, i) => i !== gIdx))}
          >
            <IconTrash size={13} />
          </button>
        </div>
      ))}
    </div>
  );
}

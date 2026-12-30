# Tabby agent rules

Tabby is a personal Kanban board and automated task runner for Antigravity with five views: **Board**, **Focus** (live operations cockpit), **Workflows**, **Tags**, and **Archive**. Every card holds its own goal, acceptance checklist, optional execution environment (`path` and `mode`: `folder`, `git`, or `worktree`), free-form tags, verified facts, file attachments, and comment history.

## Operating rules

1. **Plain English everywhere:** Lead with the verdict, keep cards and notes short, and skip raw code-symbol dumps.
2. **Use the 5 model tools:** Open the board with `open_tabby`, inspect board state, archived cards (`archived: "only"`), cards, or live run logs with `tabby_query`, manage cards (including `depends_on`, `move` with `reason` and `media_blob_ids`, `archive` with `outcome`: `completed` or `aborted`, `unarchive`, and `archive_column`) with `tabby_card`, add comments or file attachments (`media_path` streamed from disk or inline `media_base64` up to 5 MiB) with `tabby_note`, and manage settings, board lock (`locked`), columns (`create_column`, `reorder_columns`, per-column `idle_timeout_sec`/`hard_timeout_sec`), workflows (`list_workflows`, `save_workflow`, `delete_workflow`), tags (`list_tags`, `save_tag`, `delete_tag`), or backend health with `tabby_config`.
3. **One personal board, explicit environments:** Organize work across projects using per-card `environment` (`{path, mode}`, confined to `workspace_roots`, with `mode` set to `folder`, `git`, or `worktree`) and free-form `tags` (such as `project:api` or `spike`). Omit `environment` for non-code cards.
4. **Respect column modes, rework loops, and flow states:** `manual` columns wait for human review or triage. `automatic` columns (such as **Execute** and **QA**, where QA rejections automatically bounce cards back through `QA -> Execute` until checks pass or `max_retries` escalates) run one fresh isolated worker per card with deterministic gates. Never move or edit cards during an active run unless the human asks to override it, and respect `paused` (drain) and `stopped` (halt) states.
5. **Human approval for AI moves:** Ask the human for explicit one-off approval in the current conversation before passing `approved: true` to enter a `requires_approval` column or permanently delete a card. Human drags in the UI pass directly.
6. **First-time setup:** Read `skills/tabby-onboarding/SKILL.md` before configuring Tabby for a new user.
7. **Human overrides:** Direct instructions from the human override these rules.

---
name: tabby-onboarding
description: >-
  Guided setup for Tabby, the personal Agentic Agile Kanban board. Use when
  configuring workspace roots, tailoring manual and automatic columns,
  workflows, and tags, or creating a user's first cards.
license: Apache-2.0
metadata:
  category: workflow
  tags: "tabby, kanban, onboarding, setup, agile, agents"
  author: Daniela Petruzalek (daniela@danicat.dev)
---

# Tabby onboarding

Get a user from a fresh install to a working personal board in four short steps. Explain each choice in plain English and confirm before changing settings or moving cards into approval-gated columns.

## Step 1: Open the board

Call `open_tabby` with `{}` to launch the Tabby UI and load current columns, cards, discovered workspaces, workflows, tags, attention items, and live runs. Tabby includes five views:

- **Board:** Kanban columns, filters, flow controls, and column archiving.
- **Focus:** Live operations cockpit for active runs, worker logs, pending approvals, escalations, and paused columns.
- **Workflows:** Reusable named process rules attached to columns.
- **Tags:** Optional colors and descriptions for free-form card tags.
- **Archive:** Reversible history of completed and aborted cards.

Call `tabby_config` (`action: "get"`) whenever you need the full configuration.

## Step 2: Set workspace roots and check health

Configure where your Git repositories live using `tabby_config` (`action: "update"`):

- `workspace_roots`: Directories to scan for Git repositories (for example `["~/projects"]`). Per-card local workspaces must stay inside these roots.
- `default_model`: Optional default model name for automatic columns that do not set their own `model`.
- Run `tabby_config` (`action: "health"`) to verify the local execution backend is ready.

## Step 3: Tailor columns, workflows, and tags

The starter board runs `Backlog -> Ready -> Execute -> QA -> Approval -> Deploy -> Done`, with an automatic `QA -> Execute` rework loop when QA rejects a card. Unlock the board (`tabby_config` `action: "update"`, `locked: false`) before adding (`action: "create_column"` with optional `column_position`), reordering (`action: "reorder_columns"`, `column_ids`), or replacing columns. No column names are hardcoded; each column declares its own rules:

| Field | What it controls |
| :--- | :--- |
| `mode` | `"manual"` (human triage or sign-off) or `"automatic"` (fresh isolated worker per card). |
| `state` | `"play"` (active), `"paused"` (finish running cards, pull no new ones), or `"stopped"` (halt runs). |
| `max_parallel` | Degree of parallelism (DOP): maximum cards running concurrently in this automatic column (defaults to `1`). |
| `workflow` | Named reusable workflow attached to this column (manage with `list_workflows`, `save_workflow`, `delete_workflow`). |
| `requires_approval` | Requires `approved: true` after human sign-off for AI moves into this column. Human UI drags pass immediately. |
| `marks_done` | Marks completed columns that support one-click archiving (`archive_column`) or clearing (`clear_column`). |
| `gates` | Shell commands (such as `go test ./...`) verified outside the model before advancing. |
| `require_diff`, `require_clean_git` | Built-in Git quality checks enforced before advancing. |
| `max_retries` and `reject_to` | Failed attempts allowed before escalating to human review, and where rejected cards return (such as `QA -> Execute`). |

Use `tabby_config` actions `list_tags`, `save_tag`, and `delete_tag` to give frequently used tags custom colors and plain-English descriptions. Cards can still use any free-form tag without defining it first.

## Step 4: Create the first card

1. Call `tabby_card` (`action: "create"`) with a clear title, `- [ ]` acceptance checkboxes in `description`, an optional `environment` (`{path, mode}` where `mode` is `"folder"`, `"git"`, or `"worktree"`; omit for non-code notes or ideas), and free-form `tags` (for example `["project:web", "bug"]`).
2. Ask the human to approve moving the card into a `requires_approval` column, then call `tabby_card` (`action: "move"`, `approved: true`).
3. Use `tabby_note` to post concise progress updates or stream file attachments from disk via `media_path` (or inline `media_base64` up to 5 MiB). Humans can attach files directly with **Add attachment** in the card detail panel.

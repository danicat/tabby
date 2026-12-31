<p align="center">
  <img src="assets/wordmark.png" width="380" alt="Tabby" />
</p>

<p align="center">
  A personal Kanban board for Antigravity that runs fresh, isolated coding agents on each task and checks real build and Git gates before asking for your review.
</p>

Long chat threads accumulate stale context and bury real problems. Tabby puts each task's specification, checklist, execution environment, verified Git facts, attachments, and review history directly on a card. When a card enters an automatic column, Tabby prepares the requested environment, starts a fresh agent with only that card's context, runs your checks outside the model, and surfaces only decisions that need human attention.

---

## Setup and Quickstart

### Prerequisites

- **Antigravity 2.0 App** (macOS, Linux, or Windows on `amd64` / `arm64`).
- **Node.js 18+** on your `PATH` (runs the lightweight launcher that downloads and verifies the prebuilt Tabby binary on first launch).
- **HTTPS access to `github.com`** on first launch and version upgrades (offline after the binary is cached).
- **`agy` CLI** on your `PATH` to run automatic columns (manual Kanban use works without it).
- **`git`** on your `PATH` for Git and Worktree card environments (plain Folder environments and non-code cards work without Git).

No Go toolchain or local build steps are required to install or use Tabby.

### Install

```bash
agy plugin install https://github.com/danicat/tabby
```

Open **Tabby** from the Antigravity sidebar or ask your agent to open your board. Tabby opens directly into a starter pipeline (`Backlog`, `Ready`, `Execute`, `QA`, `Approval`, `Deploy`, `Done`) that you can edit at any time.

### First five minutes

The fastest way to set up Tabby is to run `/tabby-onboarding` in any Antigravity chat. The built-in onboarding skill walks you through adding your workspace roots, checking backend health, tailoring your pipeline, and creating your first card.

You can also configure everything directly in the UI:

1. Open **Settings** and add one or more parent directories (such as `~/projects`) as your allowed workspace roots so Tabby discovers your local repositories.
2. Click **+ New card** to add a task, pick a local folder or repository, and choose its environment mode (`Folder`, `Git`, or `Worktree`).
3. Move the card into **Execute** to watch an isolated agent work in **Focus**, inspect its full prompt, live conversation, and logs, and review verified results in **Approval**.

### Built-in Skills

| Skill | Purpose |
| :--- | :--- |
| `/tabby-onboarding` | Guided first-time setup for workspace roots, pipeline columns, workflows, tags, and your first card. |
| `/tabby-pair` | Workflow-driven human-agent pairing for `Paired` cards that follows your board's real column workflows, verification checks, isolated subagent QA reviews, human shortcuts, and approval gates. |
| `/tabby-plan` | Interactive sprint and backlog triage powered by `tabby_plan`: flags stale or overlapping cards, splits oversized ideas into sequenced `depends_on` cards, stages recommendations, and kicks off settled autonomous sprints straight into execution. |
| `/tabby-auto` | Timer-driven delegated execution and monitoring for a named card set, project tag, or dependency chain, with full autopilot (default) and watch-only (`/tabby-auto watch`) modes. |
| `/tabby-retro` | Evidence-backed board retrospective that audits recent Done, Archive, bounced, and escalated cards (including QA showcase gaps, AI-to-UI parity misses, and false gate escalations) and proposes concrete workflow, column, and tag updates for your approval. |

---

## How Tabby Works

Tabby stores your personal board, cards, workflows, tags, and attachments inside Antigravity's plugin data directory (`${PLUGIN_DATA}`, overridable with `--data-dir` or `TABBY_DATA_DIR`). Every column declares its own behavior, with no hardcoded column names:

- **Manual columns** wait for human triage, review, or sign-off.
- **Automatic columns** pull ready cards up to each column's configured parallel limit, run a fresh isolated agent per card with scoped card tools to read task context, post notes, and attach files, verify deterministic checks (shell commands, code diffs, and clean Git status), and advance or bounce the card automatically.
- **Explicit card environments:** Every code card chooses how Tabby prepares its workspace:
  - **Folder:** Plain local directory with no Git checks or worktrees.
  - **Git:** Existing Git repository run in place without creating a worktree.
  - **Worktree:** Isolated per-card Git worktree and branch, with optional auto-merge on advance.
  - Cards with no environment act as plain notes, ideas, or planning items.
- **Automatic rework loops:** In the starter pipeline, **Execute** implements changes and **QA** reviews them independently. When QA finds defects, the card bounces back to **Execute** until checks pass or the retry limit escalates it to you.
- **Flow controls and approval gates:** Every automatic column supports **Play**, **Pause** (finish active runs, pull no new cards), and **Stop** (cancel active runs). Moving cards into protected columns or deleting cards from an AI agent requires your explicit approval, while human drags in the UI apply immediately.
- **Streaming attachments and in-app previews:** Attach screenshots, videos, audio clips, PDFs, HTML mockups, CSV tables, JSON, logs, or Markdown files to any card with content deduplication, preview them right inside Tabby, and save files to any local folder you pick.
- **Paired mode, 4-zone Side Pane, and optional Prompts drawer:** Flag creative or strategic cards as **Paired** so automatic columns skip them, open Tabby in the **Side Pane** beside any conversation to browse swimlanes, multi-select cards, and **Attach** or **Send** them to Host AI from the bottom Agent Dock, and optionally enable the **Prompts** drawer in Settings to store reusable prompts.
- **Five core views (plus optional Prompts):**
  - **Board:** Drag-and-drop cards, unlockable drag-and-drop column reordering, search, workspace, tag, and Paired filters, column flow controls, and one-click archiving for completed columns.
  - **Focus:** Live operations cockpit showing items needing your decision, active agent runs, prompt/conversation/log inspection, and in-flight cards.
  - **Prompts (opt-in in Settings):** Blank drawer for storing, managing, and sending reusable prompts to your active chat.
  - **Workflows:** Reusable plain-English instructions attached to columns and edited in one place.
  - **Tags:** Free-form card labels with optional custom colors and descriptions that also inject task guidance into automated runner prompts.
  - **Archive:** Searchable history of archived cards that can be inspected or restored to the board at any time.

### MCP Tools

Everything available in the UI is also exposed to your Antigravity chat agent through eight tools and two subscribable resources (`tabby://board` and `tabby://cards/{card_id}`):

| Tool | Purpose |
| :--- | :--- |
| `open_tabby` | Open the Tabby board UI and return columns, cards, workspaces, workflows, tags, attention items, and active runs. |
| `tabby_plan` | Render a compact 3-tab inline planner (`Backlog`, `Ready`, `Discuss`) directly in chat so you can move cards between tabs, add new ideas to discuss, and send your plan back to the agent. |
| `tabby_review` | Render a compact inline review card directly in chat for cards waiting on human approval or escalation triage so you can pick `Approve`, `Reject` (with reason), `Discuss`, or `Hold` per card and send all decisions in one reply. |
| `tabby_releases` | Render a compact 3-tab inline release snapshot (`Pending`, `In Progress`, `Released`) across discovered Git workspaces and active release cards so you can queue version bumps or flag releases to discuss. |
| `tabby_query` | Read filtered or paged board state, a full card with event history, or live run prompts, conversations, and logs. |
| `tabby_card` | Create, update, move, reorder, delete, clear completed columns, cancel an active run, or retry a card. |
| `tabby_note` | Add plain-English comments or streaming file attachments from disk (up to 5 MiB for inline base64). |
| `tabby_config` | Read or update theme, Prompts tab visibility, inline mini-app toggles (`mini_apps`), default model, workspace roots, board lock state, columns (create, reorder, replace), workflows, tags, reusable prompts, and backend health. |

Inline chat mini-apps (`tabby_plan`, `tabby_review`, and `tabby_releases`) are enabled by default out of the box. You can disable all inline mini-apps or toggle individual ones in **Settings → Inline mini-apps** or via `tabby_config` (`mini_apps`). Disabling a mini-app unregisters its MCP tool immediately and notifies connected clients (`tools/list_changed`) so your agent routes cleanly to plain chat or an external canvas with zero tool conflicts; re-enabling restores the tool without restarting Tabby.

---

## Local Development

Contributors building Tabby from source need **Go 1.26+** and **Node.js 22+**:

```bash
# Typecheck, build the embedded single-file UI, and run UI tests
npm --prefix ui test

# Build the Go binary with the embedded UI and check its version
go build -o bin/tabby .
./bin/tabby --version

# Run static checks and race-enabled Go tests
go vet ./...
go test -race -count=1 ./...
golangci-lint run ./...
```

To test a local checkout inside Antigravity without publishing a release:

```bash
ln -s "$(pwd)" ~/.gemini/config/plugins/tabby
agy plugin validate --strict ~/.gemini/config/plugins/tabby
```

---

## License

Licensed under the [Apache License, Version 2.0](LICENSE).

---

## Disclaimer

This is not an officially supported Google product.

---

<p align="center">
  <a href="https://github.com/danicat/speedgrapher">← Speedgrapher</a>
  &nbsp;&nbsp;|&nbsp;&nbsp;
  <a href="https://danicat.dev">=^.^= Cat-Verse Plugins</a>
  &nbsp;&nbsp;|&nbsp;&nbsp;
  <a href="https://github.com/danicat/catwalk">Catwalk →</a>
</p>

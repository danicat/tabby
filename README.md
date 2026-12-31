<p align="center">
  <img src="assets/wordmark.png" width="380" alt="Tabby" />
</p>

<p align="center">
  A personal Kanban board for Antigravity that runs fresh, isolated coding agents on each card and checks real build and Git gates before asking for your review.
</p>

<p align="center">
  <img src="assets/docs/tabby-demo.gif" width="880" alt="Tabby walkthrough showing the Kanban board, Focus cockpit, card drawer with attachment preview, and one-click approval" />
</p>

---

## Setup & Install

### Prerequisites

- **Antigravity 2.0 App** on macOS, Linux, or Windows (`amd64` or `arm64`).
- **Node.js 18+** on your `PATH` (downloads and verifies the prebuilt Tabby binary on first launch).
- **HTTPS access to `github.com`** on first launch and version upgrades (works offline once cached).
- **`agy` CLI** on your `PATH` for automatic columns (manual Kanban use works without it).
- **`git`** on your `PATH` for Git and Worktree card environments (plain folders and non-code cards work without Git).

No Go toolchain or local build step is required to install or use Tabby.

### Install

```bash
agy plugin install https://github.com/danicat/tabby
```

Open **Tabby** from the Antigravity sidebar or ask your agent to open your board. Tabby starts with an editable pipeline (`Backlog`, `Ready`, `Execute`, `QA`, `Approval`, `Deploy`, `Done`).

---

## Quickstart

Run `/tabby-onboarding` in any Antigravity chat for guided setup. It configures your workspace folders, checks backend health, tailors your pipeline, and creates your first card.

To set up manually in the UI:

1. Open **Settings** and add one or more parent directories (such as `~/projects`) as workspace roots so Tabby discovers your local repositories.
2. Click **+ New card**, pick a folder or repository, and choose an environment mode (`Folder`, `Git`, or `Worktree`).
3. Move the card into **Execute**. Tabby starts a fresh agent with only that card's context, runs your checks outside the model, and moves verified results into **Approval**.

![Tabby Kanban Board](assets/docs/board.png)

Use **Focus** to watch active agent runs, inspect live prompts and logs, and approve or reject cards waiting on your decision.

![Tabby Focus Cockpit](assets/docs/focus.png)

---

## Supported Workflows

### Autonomous pipeline

Every column declares its own behavior, with no hardcoded column names:

- **Manual columns** hold cards waiting on human triage, review, or sign-off.
- **Automatic columns** pull ready cards up to each column's parallel limit, run an isolated agent per card, verify deterministic checks (shell commands, code diffs, and clean Git status), and advance or bounce the card automatically.
- **Automatic rework loops:** In the starter pipeline, **Execute** implements changes and **QA** reviews them independently. If QA finds defects, the card bounces back to **Execute** until checks pass or the retry limit escalates it to you.
- **Flow controls and approval gates:** Every automatic column supports **Play**, **Pause** (finish active runs, pull no new cards), and **Stop** (cancel active runs). Moving cards into protected columns or deleting cards from an agent requires human approval.

### Paired mode and Side Pane

Flag creative, exploratory, or strategic cards as **Paired** so automatic columns skip them while you work alongside your agent.

Open **Side Pane** beside any Antigravity chat to track cards without leaving the conversation:

- Browse **Needs Attention**, **Paired**, and **Board** swimlanes, or multi-select cards to **Attach** or **Send** them to your active chat.
- Inspect visual deliverables in the **Attachments** tab and review key decisions in the **Highlights** tab.
- Control active work directly from the card header with **Stop run**, explicit **Move**, inline comments, and a **Full board** switch.

<p align="center">
  <img src="assets/docs/side-pane.png" width="380" alt="Tabby Side Pane showing card details, Attachments showcase preview, Highlights tab, Move control, and Host AI dock" />
</p>

### Card environments

Each card chooses how Tabby prepares its workspace:

| Mode | Behavior |
| :--- | :--- |
| **Worktree** | Creates an isolated per-card Git worktree and branch, with optional auto-merge on advance. |
| **Git** | Runs inside an existing Git repository in place without creating a worktree. |
| **Folder** | Uses a plain local directory with no Git checks or worktrees. |
| **None** | Plain note, idea, or planning card with no local workspace attached. |

### Per-tag Git gate bypass

In **Tags**, you can configure any tag (such as `docs` or `research`) to bypass Git diff and clean-tree checks. Cards with that tag still run their assigned agent workflows without failing Git gates designed for code changes.

---

## Inline Mini-Apps

Tabby renders interactive mini-apps directly inside Antigravity chat so you can triage, review, and release without switching windows:

| Mini-App | Purpose |
| :--- | :--- |
| `tabby_plan` | Sort cards across `Backlog`, `Ready`, and `Discuss`, add new ideas, and send your sprint plan back in one reply. |
| `tabby_review` | Review cards waiting on approval or escalation triage and pick `Approve`, `Reject` (with feedback), `Discuss`, or `Hold` per card. |
| `tabby_releases` | Release Control Center with single-project Workbench (live readiness checklist, version picker, and composing cards), multi-project Release Wave tabs, and Portfolio stage steering (`Ship`, `Rework`, `Discuss`, `Hide`). |
| `tabby_retro` | Audit friction signals from recent cards (bounces, escalations, and missing QA showcases) and choose which workflow updates to apply. |

<p align="center">
  <img src="assets/docs/mini-app-plan.png" width="700" alt="tabby_plan inline sprint planner mini-app" />
</p>

<p align="center">
  <img src="assets/docs/mini-app-review.png" width="700" alt="tabby_review inline approval and escalation triage mini-app" />
</p>

<p align="center">
  <img src="assets/docs/mini-app-releases.png" width="700" alt="tabby_releases inline Release Control Center mini-app showing Release Wave tabs, composing cards, readiness checklist, and version controls" />
</p>

### Enabling or disabling mini-apps

Inline mini-apps are enabled by default. Open **Settings → Inline mini-apps** to turn all mini-apps off at once or toggle individual mini-apps on and off without restarting Tabby. You can also hide scratch or archived repositories from `tabby_releases` in **Settings → Hidden release repositories**.

---

## Built-in Skills

Invoke Tabby's built-in skills from any Antigravity chat:

| Skill | When to use it |
| :--- | :--- |
| `/tabby-onboarding` | First-time setup for workspace roots, pipeline columns, workflows, tags, and your first card. |
| `/tabby-plan` | Interactive backlog and sprint triage using `tabby_plan` to flag stale cards, split large tasks into sequenced dependencies, and launch ready work. |
| `/tabby-pair` | Guided human-agent pairing on `Paired` cards that follows your board's workflows, verification checks, isolated QA reviews, and approval gates. |
| `/tabby-auto` | Timer-driven delegated execution for a set of cards, tag, or dependency chain. Runs full autopilot by default; use `/tabby-auto watch` to monitor without advancing cards. |
| `/tabby-retro` | Evidence-backed retrospective using `tabby_retro` that reviews recent completed, bounced, and escalated cards and proposes workflow or tag improvements for your approval. |

---

## Remote Boards & Backup (GCS)

Tabby stores your board locally by default. You can enable Google Cloud Storage in **Settings → Enable Google Cloud Storage** to mirror backups or share a remote board across machines:

- **Local:** Default local-only storage.
- **GCS Backup:** Keeps your local board as primary and mirrors changes to a GCS bucket, with **Back up now** and **Restore from GCS** actions in Settings.
- **GCS Remote:** Uses a GCS bucket directly so multiple machines can work against the same board.

You can also configure storage at startup with flags or environment variables:

```bash
# Mirror local board to GCS (add --gcs-restore to pull down before opening)
tabby --storage-mode backup --gcs-bucket my-tabby-bucket --gcs-prefix tabby

# Connect directly to a remote GCS board
TABBY_STORAGE_MODE=remote TABBY_GCS_BUCKET=my-tabby-bucket tabby
```

Authentication uses your standard Google Cloud Application Default Credentials (`gcloud auth application-default login` or `GOOGLE_APPLICATION_CREDENTIALS`).

---

## Local Development

Building from source requires **Go 1.26+** and **Node.js 22+**:

```bash
# Typecheck, build the embedded UI, and run unit and Playwright E2E tests
npm --prefix ui test

# Build the Go binary and verify its version
go build -o bin/tabby .
./bin/tabby --version

# Run static checks and race-enabled Go tests
go vet ./...
go test -race -count=1 ./...
golangci-lint run ./...
```

To test a local checkout in Antigravity:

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

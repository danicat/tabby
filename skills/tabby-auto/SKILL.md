---
name: tabby-auto
description: >-
  Delegate timer-driven end-to-end monitoring and execution of a named Tabby
  card set, project tag, or dependency chain. Supports full autopilot (default)
  and watch-only mode with explicit scoped delegation, dependency promotion,
  Approval inspection, hard-stop safety boundaries, and automatic timer
  cancellation.
license: Apache-2.0
metadata:
  category: workflow
  tags: "tabby, autopilot, automation, schedule, kanban, delegation, agile"
  author: Daniela Petruzalek (daniela@danicat.dev)
---

# Tabby autopilot

Delegate end-to-end monitoring and execution of a specific set of Tabby cards to this chat on a recurring timer. Every action stays strictly inside the cards named at invocation; never touch any other card on the board.

## Modes

Choose one explicit mode when invoked:

- **Full autopilot (default, `/tabby-auto <scope>`):** Locks a scoped delegation contract for the named cards, runs a recurring `schedule` wakeup timer (default every 10 minutes), promotes unblocked cards as dependencies reach Done, inspects **Approval** cards to approve verified work into **Deploy** or bounce defective work back with concrete rework notes, and pauses for human input on true blockers, ambiguous product decisions, or repeated failures.
- **Watch-only (`/tabby-auto watch <scope>`):** Monitors the named cards on the same recurring timer and reports progress, unblocked cards ready for promotion, escalations, and cards waiting in **Approval**. Never moves cards, passes `approved: true`, or crosses `requires_approval` gates on its own.

---

## Step 1: Lock the scope and delegation contract

1. **Read board structure:** Call `tabby_config` (`action: "get"`) to identify the board's column IDs, `mode`, `state`, `requires_approval`, `marks_done`, and `reject_to` rules. Never assume column IDs are hardcoded.
2. **Resolve the target cards:** Call `tabby_query` (`view: "board"`, using `tag` or `query` when helpful) to resolve the exact card IDs named at invocation (explicit card IDs, a `project:*` tag, or a dependency chain traced through `depends_on`).
   - If the user did not specify any target cards, tag, or dependency chain, ask for the scope before starting. Never default to the whole board.
3. **Establish the delegation contract:** Before starting the timer or crossing any approval gate, post a short contract stating:
   - Active mode (`full autopilot` or `watch-only`).
   - Exact watched card IDs (frozen as the scope for this run).
   - Timer cadence (default every 10 minutes, or the interval the user requested).
   - Authorized actions for these cards only (in full autopilot: promoting unblocked cards into execution and approving verified **Approval** cards into **Deploy**; in watch-only: monitoring and surfacing decisions without moving cards or passing `approved: true`).
   - If resolving a tag or dependency chain expanded into cards the user did not list by ID, ask the user to confirm the resolved list before crossing any `requires_approval` gate in full autopilot.

---

## Step 2: Start the recurring timer

1. Call `schedule` with a recurring `CronExpression` (default `*/10 * * * *` for every 10 minutes, `ExactTiming: false`, `IsDaemon: false`). Set `Prompt` to name the active mode, the exact watched card IDs, and the instruction to run the next wakeup cycle.
2. Run the first cycle immediately so ready work starts without waiting for the first timer tick, then end your turn and let `schedule` notifications wake you. Never use shell `sleep` loops or manual polling.

---

## Step 3: Run each wakeup cycle

On every wakeup, read the board with `tabby_query` (`view: "board"`, passing `since_revision` from the previous cycle when available) and filter strictly to the watched card IDs.

### 1. Promote unblocked cards (`Ready -> Execute`)

A watched card waiting in a manual ready column is promotable when:
- `paired` is not `true` (leave paired cards for human-agent pairing).
- No active automated run holds the card.
- `blocked_by` is empty (Tabby computes `blocked_by` across both `marks_done` columns and `completed` archived cards, whereas `tabby_query` `view: "board"` excludes archived cards by default).
- The destination automatic column is in `play` state (never push cards into a `paused` or `stopped` column).

In **full autopilot**, move unblocked cards into the next automatic execution column (`tabby_card`, `action: "move"`, passing `approved: true` only if that column has `requires_approval: true`). In **watch-only** mode, never move cards; report unblocked cards as ready for human promotion.

### 2. Inspect cards in Approval

For every watched card sitting in **Approval** (or any manual review column before **Deploy** / **Done**), call `tabby_query` (`view: "card"`, `card_id: "..."`, `event_limit: 10`). Always pass `event_limit` (for example `10`) on `tabby_query` `view: "card"` polling checks so long cards stay compact and never spill tool output into temp files; omit `event_limit` only when you need the full event history.

Inspect:
- Acceptance criteria in the description.
- Engine-verified `fact_strip` (`head_sha`, `diff_stat`, and `gate_results`).
- QA verdict comments and attached evidence (screenshots, showcase videos, logs, reports, or documented non-UI proof).
- **Visual inspection of UI attachments:** Before approving any UI card into **Deploy**, inspect attached screenshots and showcase videos directly with `read_file` using the `blob_path` returned by `tabby_query`. If `blob_path` is omitted (for example on a remote-only board where blobs are not stored locally), note that visual media could not be inspected locally.

Then act according to the active mode:

- **Watch-only:** Post a concise summary of the QA verdict, verified facts, and attachments, and ask the human to approve or bounce the card. Never pass `approved: true`.
- **Full autopilot (approve into Deploy):** Move the card forward (`Approval -> Deploy`) with `approved: true` and a brief plain-English `reason` only when all of the following hold:
  - Every acceptance criterion is satisfied.
  - Engine-verified gates passed (and Git state is clean for code cards).
  - QA passed with concrete evidence or an explicit, valid exemption.
  - For UI cards, attached screenshots and showcase videos have been visually inspected via `read_file` using `blob_path` (when available locally) and match the acceptance criteria.
  - No unresolved product questions, security concerns, or unexpected side effects remain.
- **Full autopilot (bounce back for rework):** Move the card back (`Approval -> Execute`, or the column's `reject_to` target) with a concrete, numbered `reason` naming the exact missing criteria, failed checks, or defects to fix. Never bounce with vague feedback.

### 3. Check escalations and active runs

- Review `attention` items for any watched card that escalated due to retry limits, gate failures, timeouts, or merge conflicts.
- Never edit or move a card while an automated run is active (`override_lease` is forbidden unless the human explicitly requests an override).

---

## Step 4: Hard-stop safety boundaries

Pause progress on the affected card and notify the human immediately when any of the following happen:

- **Out-of-scope protection:** Never create, edit, move, archive, or delete any card outside the delegated card list.
- **No destructive or config changes:** Never delete cards, clear or archive columns, edit board/column/workflow/tag settings, unpause `paused`/`stopped` columns, or override an active run lease.
- **True blockers and repeated failures:** A watched card hits `max_retries`, fails with a merge conflict, lacks credentials or permissions, or bounces twice for the same root cause.
- **Ambiguous product or design decisions:** Acceptance criteria conflict, trade-offs require a human product decision, or the implementation introduces unexpected scope or breaking changes.
- **Watch-only boundary:** In watch-only mode, never move any card or pass `approved: true`.

---

## Step 5: Auto-cancel the timer and report the verdict

At the end of every cycle, check whether the run is finished:
- Every watched card has reached a `marks_done` column (or been archived as `completed`), **or**
- Every remaining non-done watched card is waiting on human input (escalated, blocked, `paired: true`, or waiting in **Ready** / **Approval** during watch-only mode) with no active runs and no unblocked work left to promote in full autopilot.

When either condition holds:
1. Cancel the recurring `schedule` job immediately using `manage_task` (`Action: "list"` to locate the schedule `TaskId`, then `Action: "kill"` with that `TaskId`).
2. Post a verdict-first final summary (2 to 4 plain-English lines) followed by a compact table:

| Card | Column / Status | Outcome or Next Human Action |
| :--- | :--- | :--- |
| `T-0001` | Done | Merged and verified |
| `T-0002` | Approval | Waiting on human decision (watch-only) |

### Quiet no-op check-ins

While work is still running between wakeups:
- When nothing moved or changed, post a single concise one-line check-in (for example, `Autopilot check-in: no movement; T-0001 still running in Execute.`) and skip tables or repeated summaries.
- When a card moves, promotes, approves, or bounces, report the state change in one or two concise lines.

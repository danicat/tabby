---
name: tabby-retro
description: >-
  Run an evidence-backed board and workflow retrospective for Tabby. Audits
  recent Done, Archive, Approval, bounced, and escalated cards to surface
  procedural gaps (rework loops, missing or excused QA showcases, AI-to-UI
  parity misses, false Git-gate escalations, and workflow drift) and proposes
  concrete, numbered improvements to Tabby workflows, column checks, and tags.
license: Apache-2.0
metadata:
  category: workflow
  tags: "tabby, retrospective, retro, workflows, qa, process, agile, kanban"
  author: Daniela Petruzalek (daniela@danicat.dev)
---

# Tabby retrospective

Audit how your Tabby pipeline is actually behaving, uncover recurring procedural failures from real card history, and propose concrete improvements to your workflows, column quality checks, and tags.

**Read-only first:** Never modify workflows, columns, tags, or cards during analysis. Present numbered, evidence-backed proposals and apply only the edits the user explicitly approves.

---

## Step 1: Gather board evidence

1. **Read current rules:** Call `tabby_config` (`action: "get"`) and `tabby_config` (`action: "list_workflows"`) to inspect column modes, quality checks (`require_diff`, `require_clean_git`, `auto_merge`, `gates`), retry limits, reject targets, workflow instructions, and tag descriptions.
2. **Collect candidate cards:** Call `tabby_query` (`view: "board"`) and `tabby_query` (`view: "board"`, `archived: "only"`). Scope to a specific project tag, time window, or card list if the user asks; otherwise focus on the most recent 15 to 25 cards across **Approval**, **Done**, **Archive**, and any **escalated** or **in-progress** cards with bounces.
3. **Inspect card histories:** Call `tabby_query` (`view: "card"`, `card_id: "..."`) on cards with bounces, escalations, high revision counts, zero attachments in QA/Approval, or friction the user named. When auditing more than 10 cards, delegate the read-only card inspection to a subagent so the main conversation stays focused.

Never invent patterns from memory. Every finding must cite concrete card IDs and observed events.

---

## Step 2: Run the 5 procedural audits

Evaluate the evidence across five failure classes:

1. **Rework & bounce loops (`QA -> Execute`, `Deploy -> Ready`):**
   - Group recurring rejection reasons (missing checks, untested edge cases, formatting/lint slips, scope drift, unverified builds).
   - Trace each pattern back to the upstream workflow (such as `backlog` or `in_progress`) that failed to prevent it before QA ran.
2. **QA showcase & visual proof gaps:**
   - Compare every card that passed QA against its attached media and QA verdict.
   - Flag **excused or missing showcases** where QA skipped visual proof on CLI, API, or backend-only cards without a clear alternative proof rule (such as terminal capture, example output, or explicit exemption criteria).
   - Flag **silent 1:1 AI-to-UI parity misses** where QA skipped a showcase because the implementation added backend/MCP capabilities without the matching UI surface, or claimed "no UI change" on a feature that required one.
3. **False deterministic-gate escalations:**
   - Identify non-code, research, documentation, or spike cards blocked by `require_diff`, `require_clean_git`, or `auto_merge` due to workspace mode (`git` or `worktree` instead of `folder`) or missing `no-code` tag guidance.
4. **Workflow & tag instruction drift:**
   - Catch contradictory rules across columns, stale tool names, vague acceptance criteria, missing verification commands, or instructions that workers repeatedly ignore.
5. **Pipeline flow & coordination bottlenecks:**
   - Flag mismatched parallelism (`max_parallel`), overly aggressive or loose `max_retries` / timeouts, missing `depends_on` links causing premature runs, or paired cards left stagnant in `Ready`.

---

## Step 3: Present verdict-first proposals

Lead with a 2 to 3 line executive verdict naming the highest-leverage procedural fix.

Check `settings.mini_apps` from Step 1's `tabby_config` (`action: "get"`):

- **When inline mini-apps and `tabby_retro` are enabled (default):** Invoke `tabby_retro` with your structured `proposals` (`id`, `title`, `target`, `evidence_card_ids`, `summary`), optional `title` and one-sentence `prompt`, and matching `tag`, `limit`, or `card_ids` filters so the user sees the Go-computed **Signals** tab alongside one-click **Apply**, **Discuss**, or **Skip** controls in the **Proposals** tab. Keep the chat reply brief alongside the widget and wait for the user's `[Tabby · Retro]` submission.
- **When inline mini-apps or `tabby_retro` are disabled in Settings:** Fall back cleanly to plain-English Markdown tables without calling `tabby_retro`:

| # | Pattern | Evidence (Cards) | Root Cause | Target & Proposed Fix |
| :--- | :--- | :--- | :--- | :--- |
| 1 | Short name | `T-0123`, `T-0128` | Concrete rule or gap | `Workflow: qa`: exact plain-English change |

Below the table, show the exact wording change or setting update for each numbered proposal (one short block per proposal). Separate **process/config fixes** (editable via `tabby_config` right now) from **Tabby product enhancements** (which belong as new Backlog cards), and ask the user which numbered items to apply (for example `"apply all"`, `"apply 1, 3"`, `"discuss 2"`, or `"skip"`).

---

## Step 4: Apply approved changes

When the user submits a `[Tabby · Retro]` message (or replies in plain text), apply **only** items marked **Apply**, discuss any items marked **Discuss** before mutating them, and ignore items marked **Skip**:

1. Apply approved config updates using `tabby_config`:
   - Workflow wording updates: `action: "save_workflow"` with `workflow_name`, `workflow_title`, and `workflow_body` (preserve the existing `workflow_name` and `workflow_title`).
   - Tag description updates: `action: "save_tag"` with `tag_name`, `tag_description`, and the tag's existing `tag_color` and `tag_background` from `tabby_config` (`action: "get"`), because `save_tag` replaces the full tag record and omitting colors resets them.
   - Column settings or quality checks: `action: "update"` with `column_patch` (`{id, ...}`) for single-column changes, or the full `columns` array cloned from `tabby_config` (`action: "get"`) preserving every persisted column field (`require_diff`, `require_clean_git`, `auto_merge`, `max_parallel`, `idle_timeout_sec`, `hard_timeout_sec`, `prompt`, `gates`, `workflow`, `model`, `state`, `max_retries`, `reject_to`, `requires_approval`, and `marks_done`). If adding, deleting, or reordering columns, unlock the board (`locked: false`) first.
2. If the user approves filing Backlog cards for Tabby product bugs or missing features discovered in the retro, create them via `tabby_card` (`action: "create"`, omitting `column` to use the board's first column or passing the board's intake column ID from `tabby_config`).
3. Reply with a concise confirmation listing every change applied and what to watch on the next batch of cards to verify the fix worked.

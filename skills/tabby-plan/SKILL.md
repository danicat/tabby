---
name: tabby-plan
description: >-
  Run a fast, repeatable sprint and backlog planning ritual in Tabby using the
  interactive tabby_plan inline mini-app. Inspects Backlog and Ready, flags
  stale or overlapping cards, splits oversized ideas into sequenced depends_on
  cards, launches tabby_plan with crisp recommendations, handles the submitted
  plan envelope, and kicks off settled autonomous sprints into execution
  without leaving them idle in Ready.
license: Apache-2.0
metadata:
  category: workflow
  tags: "tabby, planning, sprint, backlog, triage, kanban, agile"
  author: Daniela Petruzalek (daniela@danicat.dev)
---

# Tabby sprint and backlog planning

Turn backlog triage and sprint kickoff into a fast, repeatable ritual powered by the interactive `tabby_plan` inline mini-app.

**Ready is only a temporary planning gate.** Use it to stage approved cards while open discussion items are still being refined. Never let a settled sprint sit idle in Ready.

---

## Step 1: Inspect Backlog and Ready

1. Call `tabby_query` (`view: "board"`) to read the current columns, cards, active runs, and attention items. Pass `tag` (for example a project tag) or `query` (focus area) when the user scopes the session.
2. Identify the board's active lanes dynamically from `board.columns` (never hardcode column IDs):
   - **Intake column:** First `manual`, non-done column (such as **Backlog**).
   - **Staging column:** Second `manual`, non-done column (such as **Ready**).
   - **First execution column:** First `automatic` column (such as **Execute**).
3. For candidate cards whose title alone is unclear or whose scope looks large, call `tabby_query` (`view: "card"`, `card_id: "..."`) to check descriptions, `- [ ]` acceptance checklists, `paired` flags, and `depends_on` links.

---

## Step 2: Triage before launching the planner

Give the user a brief verdict-first summary (a short headline plus a compact table or tight bullets, never a wall of text) covering:

- **Stale or overlapping cards:** Flag duplicates, obsolete items, or work already shipped so the user can merge, update, or archive them (`tabby_card` `action: "archive"`, `outcome: "aborted"` after sign-off).
- **Oversized ideas:** Point out broad or multi-part cards that should be split into smaller, sequenced cards linked with `depends_on`.
- **Recommended buckets:**
  - `recommended_ready`: Crisp, well-scoped cards with clear acceptance criteria and satisfied (or sequenced) prerequisites.
  - `recommended_discuss`: Ambiguous, oversized, overlapping, stale, or blocked cards that need refinement before execution.

---

## Step 3: Launch `tabby_plan`

Call `tabby_plan` to open the inline 3-tab planner (`Backlog`, `Ready`, `Discuss`) directly in chat:

- `title`: Short sprint or focus heading (for example `"Sprint Plan"` or `"API Backlog Triage"`).
- `prompt`: One-sentence planning question or focus note shown above the tabs.
- `tag`, `query`, `columns`, or `card_ids`: Match the user's requested scope (when omitted, `tabby_plan` loads the first two manual non-done columns).
- `recommended_ready`: Card IDs pre-staged in the **Ready** tab.
- `recommended_discuss`: Card IDs pre-staged in the **Discuss** tab.

Wait for the user to adjust tabs, add any new ideas, and submit the `[Tabby · Plan]` message. Do not move or archive cards until the user submits their plan.

---

## Step 4: Apply the submitted `[Tabby · Plan]` envelope

When the user submits `[Tabby · Plan]`, inspect every section present (`Move to <Ready>`, `Move to <Backlog>`, `Discuss / Refine`, `New cards to discuss / refine`, and `Note`) and apply it cleanly:

1. **Return demoted cards:** Move every card under `Move to <Backlog>` back to the intake column via `tabby_card` (`action: "move"`).
2. **Capture new ideas:** Create every item under `New cards to discuss / refine` in Backlog via `tabby_card` (`action: "create"`, omitting `column` or passing the intake column ID) so every idea is tracked while you refine it.
3. **Kick off or stage approved cards based on whether open discussion remains:**

### When zero `Discuss / Refine` or new items remain (settled plan)

- Treat the submitted `[Tabby · Plan]` as explicit sprint sign-off.
- Move all approved autonomous cards (`paired != true`, excluding any card the user's `Note` explicitly asks to hold) **straight into the board's first automatic execution column** (such as **Execute**) using `tabby_card` (`action: "move"`, `card_ids: [...]`, `column: "<first_auto_column_id>"`, `approved: true`). Include autonomous cards already staged in Ready that belong to this settled sprint.
- Keep `paired: true` cards (and any explicitly held cards) in **Ready** so automatic workers do not claim them.
- Reply in 2 to 4 lines listing what started in execution, what returned to Backlog, and any paired or held cards waiting in Ready.

### When `Discuss / Refine` or new items remain

- Stage the approved `Move to <Ready>` cards in **Ready** via `tabby_card` (`action: "move"`).
- Resolve every open `Discuss / Refine` card and newly created idea with the user in chat:
  - Clarify scope and tighten `- [ ]` acceptance checklists (`tabby_card` `action: "update"`).
  - Split oversized cards into sequenced child cards wired with `depends_on` (`tabby_card` `action: "create"` and `action: "update"`).
  - Archive confirmed stale or duplicate cards (`tabby_card` `action: "archive"`, `outcome: "aborted"`).
  - Move each settled sprint card to **Ready** and leave deferred cards in **Backlog**.
- **Immediate kickoff trigger:** The exact moment the final open discussion item is settled, **immediately ask `"Start sprint?"`** and list the autonomous Ready cards ready to enter the first automatic execution column (noting any `paired: true` cards that will stay held for pairing). Never let a settled sprint sit idle in **Ready**.
- As soon as the user confirms, move all autonomous Ready cards (`paired != true`) into the board's first automatic execution column (such as **Execute**) using `tabby_card` (`action: "move"`, `card_ids: [...]`, `column: "<first_auto_column_id>"`, `approved: true`) and confirm the kickoff concisely.

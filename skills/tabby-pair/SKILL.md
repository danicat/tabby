---
name: tabby-pair
description: >-
  Workflow-driven human-agent pairing for Tabby cards. Use when collaborating
  in a persistent chat on a Paired card so work follows the board's real column
  workflows, verification checks, isolated QA review, human shortcuts, and
  approval gates instead of skipping the pipeline.
license: Apache-2.0
metadata:
  category: workflow
  tags: "tabby, pairing, kanban, workflows, qa, review, agile"
  author: Daniela Petruzalek (daniela@danicat.dev)
---

# Tabby pairing

Collaborate with the human on a `Paired` card inside a persistent chat while following the board's real column workflows and verification gates. Keep the card's lane, checklist, and notes synchronized with reality at every stage.

---

## Step 1: Orient on the card and board rules

1. **Load the card:** Call `tabby_query` (`view: "card"`, `card_id: "..."`) to inspect the card's goal, `- [ ]` acceptance checklist, environment (`path` and `mode`), tags, attachments, and event history. If no card ID was provided, call `tabby_query` (`view: "board"`) to find the right card or ask the human which card to pair on.
2. **Load board workflows and checks:** Call `tabby_config` (`action: "get"`) and `tabby_config` (`action: "list_workflows"`) to read the board's real column order, `mode`, `requires_approval`, `marks_done`, quality checks (`gates`, `require_diff`, `require_clean_git`, `auto_merge`), tag descriptions, and each column's attached workflow body. Never guess workflow rules or assume hardcoded column names.
3. **Ensure paired mode:** Verify `paired: true` on the card (or set it with `tabby_card` `action: "update"`, `paired: true`) so automatic columns skip it and no background worker claims it mid-session. If an automated run is already active on the card, ask the human before canceling or overriding it.

---

## Step 2: Follow each column workflow lane-by-lane

Drive the card through the board's actual pipeline (such as `Backlog -> Ready -> Execute -> QA -> Approval -> Deploy -> Done`) instead of skipping straight to completion.

At every lane:

1. **Execute the column workflow:** Follow the current column's attached workflow instructions and any tag guidance on the card interactively with the human.
2. **Run column checks:** Run the column's configured `gates` and Git checks (`require_diff`, `require_clean_git`) locally in the card's workspace before moving on.
3. **Keep the card current:** Check off completed `- [ ]` acceptance items with `tabby_card` (`action: "update"`), and record concise plain-English progress notes or proof files (`media_path`) with `tabby_note`.
4. **Advance on transition:** Move the card with `tabby_card` (`action: "move"`, `column: "<next_column_id>"`, `reason: "..."`) as work progresses (for example, to Execute when coding starts, QA when ready for review, Approval when ready for sign-off, and Done once shipped). Never leave active or finished paired work sitting in Backlog or Ready.

---

## Step 3: Isolate QA and review with a native subagent

Persistent pairing chats build shared assumptions. When the card reaches a QA or review stage (or before asking for Approval), preserve impartiality by delegating code review, acceptance verification, and simplification audits to a fresh native `invoke_subagent` rather than an ACP worker.

1. **Send a cold-reader brief:** Pass only the card's goal, acceptance checklist, the column's QA workflow instructions, the workspace path, and the relevant diff or changed files. Omit chat history and persuasive framing.
2. **Surface raw findings first:** Present the subagent's verdict and raw findings to the human before editing code.
3. **Close the loop:** Fix agreed defects, re-run verification checks, and record the QA verdict and any visual or terminal proof on the card via `tabby_note`.

---

## Step 4: Honor explicit human shortcuts

Direct instructions from the human override the default pipeline immediately. Examples include *"skip QA"*, *"local commit only"*, *"stop at Approval"*, or *"skip the subagent review"*.

Apply the requested shortcut right away without pushback, and log what was skipped and why in the move `reason` or a short `tabby_note` comment so the card's history stays accurate.

---

## Step 5: Enforce one-off human approval gates

Ask the human for explicit one-off permission in the current conversation before any of the following actions:

| Action | Required guardrail |
| :--- | :--- |
| Entering a `requires_approval` column | Ask first, then call `tabby_card` (`action: "move"`, `approved: true`). |
| Deleting a card | Ask first, then call `tabby_card` (`action: "delete"`, `approved: true`). |
| Git commits, pushes, or tags | Show the proposed change or target ref and wait for explicit sign-off before running `git commit`, `git push`, or `git tag`. |
| Deploying or releasing | Confirm the target environment or release step before executing it. |

Treat each approval as one-off for that specific action unless the human explicitly approves a broader batch. Prompt for commit checkpoints between cards so uncommitted changes do not pile up across tasks.

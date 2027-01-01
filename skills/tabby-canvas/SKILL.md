---
name: tabby-canvas
description: >
  Assemble flexible A2UI v1.0 inline chat surfaces directly inside Tabby using
  tabby_canvas (compact Express syntax or raw A2UI v1.0 wire JSON). Covers
  layout, Details disclosures, tables, SVG charts, safe images/SVG sketches,
  reactive forms, DecisionCard, CommentBox, and TaskCard.
license: Apache-2.0
metadata:
  category: ui
  tags: "tabby, a2ui, canvas, inline, charts, decision-card, task-card"
  author: Daniela Petruzalek (daniela@danicat.dev)
  version: "0.4.0"
---

# Tabby Canvas (`tabby_canvas`)

Use `tabby_canvas` to render compact, self-contained A2UI v1.0 inline surfaces (`<= 800 px`, zero inner scrollboxes) directly in chat when a conversation needs a custom layout, comparison, chart, SVG sketch, disclosure, form, or decision gate.

Read MCP resource `tabby://canvas/catalog` whenever you need exact property schemas for every component.

## Composition guidelines

1. **Self-contained surfaces:** Put the full comparison, report, or decision inside the canvas surface. Follow with at most a one-line chat pointer instead of repeating tables or breakdowns in Markdown prose.
2. **Plain English:** Lead with the decision or takeaway, use short labels, and drop vanity counters.
3. **Zero inner scrollboxes:** Keep surfaces concise (`<= 800 px`) and group multi-section views with `Tabs`.
4. **No 1-line ellipsis clipping:** Use `TaskCard` for wrapping card titles and `Details` for expandable bounce logs, diffs, or long notes.

## Compact Express syntax (`express`)

Pass `express` for concise, token-efficient surfaces (or `messages` for raw A2UI v1.0 wire JSON). Both compile into identical validated A2UI v1.0 envelopes with line-numbered errors on invalid input.

```text
surface release-check "Release Readiness" mode=inline lock=true
root = Column(hdr, card1, chart1, pct, prog, dec, bar, gap=sm)
hdr = Heading(/meta/title, 2)
card1 = TaskCard("T-0469", "Build tabby_canvas A2UI v1.0 inline mini-app", "Approval", "All Go and UI checks passed.", tags=["project:tabby", "feature"], detailsSummary="Check log", reasons=["go test -race passed", "Playwright Light & Dark contrast passed"])
chart1 = Chart(bar, /metrics/velocity, "Cards Shipped", "cards")
pct = Slider("Canary rollout", /form/pct, 0, 100, 5, "%")
prog = Progress(/form/pct, "Rollout target", 100, success)
dec = DecisionCard("Release channel", /decision/channel, [{"id":"canary","label":"Canary","summary":"Roll out to 20% first","pros":["Lower blast radius"],"cons":["Extra gate"]},{"id":"full","label":"Full","summary":"Ship to all users now","pros":["Single step"],"cons":["Higher exposure"]}])
bar = ActionBar(btn-check, btn-ship, align=end, gap=sm)
btn-check = Button("Dry Run", dry_run, secondary, false)
btn-ship = Button("Approve", approve_release, primary, true)
data /meta/title = "Release Readiness"
data /form/pct = 20
data /decision/channel = "canary"
data /metrics/velocity = [{"label":"W1","value":5},{"label":"W2","value":8}]
```

Unquoted `/pointer` tokens on bindable properties (`Heading`, `Text`, `Badge`, `Callout`, `Details`, `Card`, `CodeBlock`, `Progress`, `Chart`, `Image`, `Video`, `Audio`, `TaskCard`) compile into `{"path": "/pointer"}` bindings automatically and update live on form edits.

## Component catalog

| Category | Components |
| :--- | :--- |
| **Layout & Disclosure** | `Column`, `Row`, `Card`, `Grid`, `Tabs`, `Divider`, `Callout`, `Details` |
| **Typography & Data** | `Heading`, `Text`, `Badge`, `List`, `Table`, `KeyValue`, `Progress`, `CodeBlock`, `Chart` (`bar`, `horizontalBar`, `line`, `pie`, `donut`) |
| **Media & Sketches** | `Image` (`data:`, `blob:`, loopback only; sanitized inline SVG supported), `Video`, `Audio` |
| **Forms & Decisions** | `TextField`, `TextArea`, `Select`, `Checkbox`, `Switch`, `Slider`, `Button`, `ActionBar`, `DecisionCard`, `CommentBox` |
| **Tabby Primitive** | `TaskCard` (card ID, wrapping title, status pill, tags, badges, expandable details/reasons) |

## Action dispatch & locking

- `Button` with `submit: false` posts `[Tabby · Canvas · Action]` via `ui/message` without locking the surface.
- `Button` with `submit: true` (or `CommentBox` Send) posts `[Tabby · Canvas]` with the action name and full reactive `State` JSON, then locks the surface read-only immediately with a receipt banner when `lockOnSend` is `true` (default).
- `tabby_canvas` never mutates board state silently; act on the returned chat envelope using `tabby_card`, `tabby_note`, or `tabby_config`.

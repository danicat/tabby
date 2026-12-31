# Changelog

All notable user-facing changes to Tabby are documented in this file.

## v0.3.0 (2026-12-31)

### Added
- **Google Cloud Storage backend:** Added `GCS Backup` (local primary with cloud mirror, manual backup, and restore) and `GCS Remote` (shared remote board) modes configurable in Settings or via CLI flags and environment variables.
- **Inline chat mini-apps:** Added `tabby_review` (approval and escalation decisions), `tabby_releases` (Release Control Center with single-project Workbench, multi-project Release Wave tabs, and Portfolio stage steering), and `tabby_retro` (friction signals and retrospective proposals).
- **Mini-app toggles and hidden release repos in Settings:** Added global and per-mini-app switches in **Settings → Inline mini-apps** (taking effect immediately without restarting Tabby) and **Settings → Hidden release repositories** to exclude scratch or archived repos from `tabby_releases`.
- **Side Pane v2:** Added `Attachments` tab with inline showcase previews, `Highlights`-only activity tab, `Stop run` button, explicit `Move` action panel, inline comments, and a `Full board` switch.
- **Built-in skills:** Added `/tabby-pair`, `/tabby-plan`, `/tabby-auto` (with autopilot and `/tabby-auto watch` modes), and `/tabby-retro`.
- **Per-tag Git gate bypass:** Tags can now be configured to skip Git diff and clean-tree checks for non-code or documentation cards.
- **Playwright UI smoke suite:** Added end-to-end Playwright coverage for Board, Card Drawer, Side Pane, Inline Planner, Release Control Center, and theme contrast in CI.

### Changed
- **Escalated QA retries:** Retrying an escalated QA card now routes back to the column's configured `reject_to` stage instead of retrying in place.
- **Showcase attachment naming:** Standardized showcase attachment filenames and defaulted attachment lists to **Latest** with a version toggle.
- **Orphaned attachment cleanup:** Added reference-counted garbage collection to remove unreferenced attachment blobs automatically.
- **Query ergonomics:** Added local `blob_path` and `event_limit` options to `tabby_query`.

### Fixed
- Hardened Git release inspection in `tabby_releases` against Git option injection, empty workspace paths, and transient inspection errors.
- Improved Side Pane keyboard tab navigation and attachment row layout.
- Stabilized leader-lock contention handling and graceful shutdown behavior.

## v0.2.0 (2026-12-31)

### Added
- **Inline sprint planner (`tabby_plan`):** Added a compact inline chat mini-app for organizing cards across `Backlog`, `Ready`, and `Discuss` and sending sprint plans back to the agent.
- **Paired mode and Side Pane:** Added `Paired` card mode for human-agent collaboration, the compact Side Pane view with Host AI dock, and an opt-in **Prompts** drawer.
- **Starter tags and release rules:** Added sanitized starter tags and default deploy release rules.

### Changed
- Upgraded UI components to `mcp-app-kit` v0.6.0 and documented `/tabby-onboarding` setup in `README.md`.

### Fixed
- Resolved audit findings across Side Pane, Inline Planner, worker tools, storage, and clean-`HOME` CI test runs.

## v0.1.0 (2026-12-30)

### Added
- Initial release of Tabby, a personal Kanban board for Antigravity.
- Customizable manual and automatic pipeline columns with parallel limits, flow controls (`Play`, `Pause`, `Stop`), rework loops, and human approval gates.
- Isolated per-card agent runs with deterministic shell and Git verification checks.
- Explicit card environments (`Worktree`, `Git`, `Folder`, or non-code cards).
- **Board**, **Focus**, **Workflows**, **Tags**, and **Archive** views, streaming card attachments with in-app previews, and the `/tabby-onboarding` skill.

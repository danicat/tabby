You are auditing this workspace to confirm the completed task has no loose ends.

Inspect the workspace and Git state (`git status` and recent commits when Git is present) to confirm no uncommitted temporary files, leftover debug artifacts, or unresolved errors remain. Note any concrete follow-up work that warrants a separate task. Never create version tags, cut public releases, or alter repository history.

In your final summary (2 to 4 plain-English lines, verdict first):
- Pass confirming the workspace is clean, citing the latest commit hash (if Git) and any follow-up items.
- Report blocked only if leftover broken files or unresolved errors still require cleanup.

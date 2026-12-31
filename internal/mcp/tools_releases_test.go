// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tabbymcp "github.com/danicat/tabby/internal/mcp"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func mustRunGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Tabby Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Tabby Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s failed: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
}

func initTestRepo(t *testing.T, root, name string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	mustRunGit(t, dir, "init", "-b", "main")
	mustRunGit(t, dir, "config", "user.name", "Tabby Test")
	mustRunGit(t, dir, "config", "user.email", "test@example.com")
	return dir
}

func commitFile(t *testing.T, dir, fileName, content, msg string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", fileName, err)
	}
	mustRunGit(t, dir, "add", fileName)
	mustRunGit(t, dir, "commit", "-m", msg)
}

func TestTabbyReleasesPortfolioWorkbenchAndExclusions(t *testing.T) {
	h := newTestHarness(t)
	sess := connectClient(t, h.srv, true, nil)

	wsRoot := t.TempDir()

	// 1. Released repo: tagged v1.0.0 at HEAD, clean working tree.
	alphaDir := initTestRepo(t, wsRoot, "alpha-released")
	commitFile(t, alphaDir, "README.md", "# Alpha\n", "chore: initial commit")
	mustRunGit(t, alphaDir, "tag", "v1.0.0")

	// 2. Pending (patch) + dirty working tree.
	betaDir := initTestRepo(t, wsRoot, "beta-patch")
	commitFile(t, betaDir, "main.go", "package main\n", "chore: init")
	mustRunGit(t, betaDir, "tag", "v0.2.0")
	commitFile(t, betaDir, "fix.go", "package main\n// fix\n", "fix: guard nil pointer")
	if err := os.WriteFile(filepath.Join(betaDir, "scratch.tmp"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatalf("write dirty file: %v", err)
	}

	// 3. Pending (minor) due to feat: commit, clean working tree, with CHANGELOG.md.
	gammaDir := initTestRepo(t, wsRoot, "gamma-minor")
	commitFile(t, gammaDir, "app.ts", "export const x = 1;\n", "chore: init")
	commitFile(t, gammaDir, "CHANGELOG.md", "# Changelog\n", "docs: add changelog")
	mustRunGit(t, gammaDir, "tag", "v1.2.3")
	commitFile(t, gammaDir, "releases.ts", "export const y = 2;\n", "feat(ui): add inline releases view")

	// 4. Untagged repo: committed but no tags.
	deltaDir := initTestRepo(t, wsRoot, "delta-untagged")
	commitFile(t, deltaDir, "notes.txt", "hello\n", "chore: bootstrap repo")

	// 5. Non-semver tagged repo (e.g. workshop-2026 / gceu26): filtered out by default.
	workshopDir := initTestRepo(t, wsRoot, "workshop-demo")
	commitFile(t, workshopDir, "slides.md", "# Slides\n", "chore: init slides")
	mustRunGit(t, workshopDir, "tag", "gceu26")
	commitFile(t, workshopDir, "notes.md", "# Notes\n", "docs: add notes")

	// 6. In-progress release repo: ahead of tag AND has an active release card in Approval (blocked by a prerequisite).
	epsilonDir := initTestRepo(t, wsRoot, "epsilon-active")
	commitFile(t, epsilonDir, "lib.go", "package lib\n", "chore: init")
	mustRunGit(t, epsilonDir, "tag", "v0.5.0")
	commitFile(t, epsilonDir, "feature.go", "package lib\n// v0.6\n", "feat: add snapshot API")

	// 7. Empty unborn repo (zero commits) should be skipped gracefully.
	_ = initTestRepo(t, wsRoot, "zeta-empty")

	// Configure workspace root on board.
	cfgRes, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":          "update",
		"workspace_roots": []string{wsRoot},
	})
	if cfgRes.IsError {
		t.Fatalf("configure workspace_roots failed: %+v", cfgRes)
	}

	// Create composing cards + active release card for epsilon-active and gamma-minor.
	_, prereq := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Finish QA audit",
		"column":      "in_progress",
		"environment": map[string]any{"path": epsilonDir, "mode": "worktree"},
	})
	_, doneGammaCard := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Ship inline releases widget",
		"column":      "done",
		"environment": map[string]any{"path": gammaDir, "mode": "worktree"},
	})
	_, backlogGammaCard := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Future backlog idea",
		"column":      "backlog",
		"environment": map[string]any{"path": gammaDir, "mode": "worktree"},
	})
	_ = backlogGammaCard

	_, relCard := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Release epsilon v0.6.0",
		"column":      "approval",
		"tags":        []string{"release"},
		"depends_on":  []string{prereq.Card.ID},
		"environment": map[string]any{"path": epsilonDir, "mode": "git"},
	})
	// Attach a visual proof note to the approval release card.
	_, _ = callToolJSON[tabbymcp.NoteOutput](t, sess, "tabby_note", map[string]any{
		"card_id":      relCard.Card.ID,
		"body":         "QA passed cleanly. Release notes drafted.",
		"media_name":   "showcase.mp4",
		"media_base64": "AAAA",
	})
	// A release card sitting in Backlog or Done must NOT count as In Progress.
	_, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Future beta v0.3.0",
		"column":      "backlog",
		"tags":        []string{"release"},
		"environment": map[string]any{"path": betaDir, "mode": "git"},
	})
	_, _ = callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Release alpha v1.0.0",
		"column":      "done",
		"tags":        []string{"release"},
		"environment": map[string]any{"path": alphaDir, "mode": "git"},
	})

	// 1) Default unscoped Portfolio call (include_untagged=false).
	res, out := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{})
	if res.IsError {
		t.Fatalf("tabby_releases {} returned error: %+v", res)
	}
	if out.Surface != "releases" || out.Mode != "portfolio" {
		t.Fatalf("Surface/Mode = %q/%q, want releases/portfolio", out.Surface, out.Mode)
	}
	if out.Title != "Releases" {
		t.Fatalf("Title = %q, want Releases", out.Title)
	}

	// Verify Pending: beta-patch + gamma-minor (delta-untagged and non-semver workshop-demo excluded by default).
	if len(out.Pending) != 2 {
		t.Fatalf("got %d pending repos (%+v), want 2", len(out.Pending), out.Pending)
	}
	beta := out.Pending[0]
	if beta.Name != "beta-patch" || beta.LatestTag != "v0.2.0" || beta.AheadCount != 1 ||
		beta.SuggestedBump != "patch" || beta.SuggestedVersion != "v0.2.1" || beta.DirtyCount != 1 {
		t.Fatalf("unexpected beta pending repo: %+v", beta)
	}
	gamma := out.Pending[1]
	if gamma.Name != "gamma-minor" || gamma.LatestTag != "v1.2.3" || gamma.AheadCount != 1 ||
		gamma.SuggestedBump != "minor" || gamma.SuggestedVersion != "v1.3.0" || gamma.DirtyCount != 0 {
		t.Fatalf("unexpected gamma pending repo: %+v", gamma)
	}

	// Verify In Progress: enriched epsilon-active release card in Approval.
	if len(out.InProgress) != 1 {
		t.Fatalf("got %d in_progress cards (%+v), want 1", len(out.InProgress), out.InProgress)
	}
	ip := out.InProgress[0]
	if ip.CardID != relCard.Card.ID || ip.TargetVersion != "v0.6.0" || ip.ColumnID != "approval" ||
		ip.Stage != "approval" || !ip.NeedsAction || ip.MediaCount != 1 {
		t.Fatalf("unexpected in_progress entry: %+v", ip)
	}
	if len(ip.BlockedBy) != 1 || ip.BlockedBy[0] != prereq.Card.ID {
		t.Fatalf("BlockedBy = %v, want [%s]", ip.BlockedBy, prereq.Card.ID)
	}

	// Verify Released: alpha-released at v1.0.0.
	if len(out.Released) != 1 || out.Released[0].Name != "alpha-released" {
		t.Fatalf("unexpected released repos: %+v", out.Released)
	}

	// Verify text summary mentions counts and repos.
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	text := sb.String()
	for _, want := range []string{"1 in progress", "2 pending", "1 released", "beta-patch", "gamma-minor", relCard.Card.ID, "alpha-released"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in text summary, got:\n%s", want, text)
		}
	}

	// 2) IncludeUntagged=true surfaces delta-untagged and non-semver workshop-demo in Pending.
	_, withUntagged := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"include_untagged": true,
	})
	if len(withUntagged.Pending) != 4 {
		t.Fatalf("with include_untagged got %d pending repos (%+v), want 4", len(withUntagged.Pending), withUntagged.Pending)
	}

	// 3) Persisted Hide ignore list via tabby_config(excluded_release_workspaces).
	hideRes, hideOut := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":                      "update",
		"excluded_release_workspaces": []string{"beta-patch"},
	})
	if hideRes.IsError || hideOut.Settings == nil || len(hideOut.Settings.ExcludedReleaseWorkspaces) != 1 {
		t.Fatalf("expected excluded_release_workspaces to persist, got %+v", hideOut)
	}
	_, afterHide := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{})
	if len(afterHide.Pending) != 1 || afterHide.Pending[0].Name != "gamma-minor" {
		t.Fatalf("expected beta-patch hidden from Pending, got %+v", afterHide.Pending)
	}

	// 4) Single-project Release Workbench via workspace:"gamma-minor".
	wbRes, wbOut := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"workspace": "gamma-minor",
	})
	if wbRes.IsError {
		t.Fatalf("single-project workbench returned error: %+v", wbRes)
	}
	if wbOut.Mode != "workbench" || len(wbOut.Workbench) != 1 {
		t.Fatalf("expected single-project workbench, got mode=%q len=%d", wbOut.Mode, len(wbOut.Workbench))
	}
	gWB := wbOut.Workbench[0]
	if gWB.Name != "gamma-minor" || gWB.PatchVersion != "v1.2.4" || gWB.MinorVersion != "v1.3.0" || gWB.MajorVersion != "v2.0.0" {
		t.Fatalf("unexpected gamma workbench versions: %+v", gWB)
	}
	if !gWB.Checklist.HasChangelog || !gWB.Checklist.WorkingTreeClean || gWB.Checklist.DoneCards != 1 || gWB.Checklist.OpenCards != 0 {
		t.Fatalf("unexpected gamma checklist: %+v", gWB.Checklist)
	}
	if len(gWB.ComposingCards) != 1 || gWB.ComposingCards[0].CardID != doneGammaCard.Card.ID {
		t.Fatalf("expected only non-backlog gamma card %s, got %+v", doneGammaCard.Card.ID, gWB.ComposingCards)
	}

	// 5) Single-project Release Workbench via card_id.
	cardWBRes, cardWBOut := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"card_id": relCard.Card.ID,
	})
	if cardWBRes.IsError || cardWBOut.Mode != "workbench" || len(cardWBOut.Workbench) != 1 {
		t.Fatalf("card_id workbench failed: %+v", cardWBOut)
	}
	eWB := cardWBOut.Workbench[0]
	if eWB.ActiveCard == nil || eWB.ActiveCard.CardID != relCard.Card.ID || eWB.TargetVersion != "v0.6.0" {
		t.Fatalf("unexpected card_id workbench item: %+v", eWB)
	}
	if !eWB.Checklist.HasVisualProof || len(eWB.Checklist.Attachments) != 1 || eWB.Checklist.Attachments[0] != "showcase.mp4" {
		t.Fatalf("expected visual proof showcase.mp4 on epsilon checklist, got %+v", eWB.Checklist)
	}
	if eWB.Checklist.OpenCards != 1 {
		t.Fatalf("expected 1 open prerequisite card on epsilon checklist, got %+v", eWB.Checklist)
	}

	// 6) Multi-project Release Wave via workspaces:[...] preserves order and scopes strictly.
	waveRes, waveOut := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"workspaces": []string{"gamma-minor", "epsilon-active", "alpha-released"},
	})
	if waveRes.IsError || waveOut.Mode != "workbench" || waveOut.Title != "Release Wave" {
		t.Fatalf("multi-project wave failed: %+v", waveOut)
	}
	if len(waveOut.Workbench) != 3 ||
		waveOut.Workbench[0].Name != "gamma-minor" ||
		waveOut.Workbench[1].Name != "epsilon-active" ||
		waveOut.Workbench[2].Name != "alpha-released" {
		t.Fatalf("unexpected wave workbench order: %+v", waveOut.Workbench)
	}

	// 7) Portfolio query filter still matches highlights and cards.
	_, filteredQ := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"query": "inline releases",
	})
	if len(filteredQ.Pending) != 1 || filteredQ.Pending[0].Name != "gamma-minor" ||
		len(filteredQ.InProgress) != 0 || len(filteredQ.Released) != 0 {
		t.Fatalf("unexpected query filter result: %+v", filteredQ)
	}

	// 8) Workbench path fallback must stay confined to board.WorkspaceRoots.
	outsideRoot := t.TempDir()
	outsideDir := initTestRepo(t, outsideRoot, "outside-secret")
	commitFile(t, outsideDir, "README.md", "# Outside\n", "chore: init")
	mustRunGit(t, outsideDir, "tag", "v1.0.0")
	outsideRes, _ := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"workspace": outsideDir,
	})
	if !outsideRes.IsError {
		t.Fatalf("expected error for workspace outside workspace_roots, got success")
	}

	// Nested repo inside workspace_roots is allowed via path fallback and classifies breaking commits as major.
	nestedDir := initTestRepo(t, filepath.Join(wsRoot, "nested"), "breaking-api")
	commitFile(t, nestedDir, "api.go", "package api\n", "chore: init")
	mustRunGit(t, nestedDir, "tag", "v1.2.3")
	commitFile(t, nestedDir, "api.go", "package api\n// v2\n", "feat(api)!: drop legacy endpoint")
	nestedRes, nestedOut := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"workspace": nestedDir,
	})
	if nestedRes.IsError || len(nestedOut.Workbench) != 1 {
		t.Fatalf("expected nested repo inside workspace_roots to succeed, got res=%+v out=%+v", nestedRes, nestedOut)
	}
	if nestedOut.Workbench[0].SuggestedBump != "major" || nestedOut.Workbench[0].SuggestedVersion != "v2.0.0" {
		t.Fatalf("expected feat(api)!: to suggest major v2.0.0, got bump=%q ver=%q",
			nestedOut.Workbench[0].SuggestedBump, nestedOut.Workbench[0].SuggestedVersion)
	}
}

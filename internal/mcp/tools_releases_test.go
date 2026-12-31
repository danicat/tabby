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

func TestTabbyReleasesSnapshotBucketsAndFilters(t *testing.T) {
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

	// 3. Pending (minor) due to feat: commit, clean working tree.
	gammaDir := initTestRepo(t, wsRoot, "gamma-minor")
	commitFile(t, gammaDir, "app.ts", "export const x = 1;\n", "chore: init")
	mustRunGit(t, gammaDir, "tag", "v1.2.3")
	commitFile(t, gammaDir, "releases.ts", "export const y = 2;\n", "feat(ui): add inline releases view")

	// 4. Untagged repo: committed but no tags.
	deltaDir := initTestRepo(t, wsRoot, "delta-untagged")
	commitFile(t, deltaDir, "notes.txt", "hello\n", "chore: bootstrap repo")

	// 5. In-progress release repo: ahead of tag AND has an active release card in Approval (blocked by a prerequisite).
	epsilonDir := initTestRepo(t, wsRoot, "epsilon-active")
	commitFile(t, epsilonDir, "lib.go", "package lib\n", "chore: init")
	mustRunGit(t, epsilonDir, "tag", "v0.5.0")
	commitFile(t, epsilonDir, "feature.go", "package lib\n// v0.6\n", "feat: add snapshot API")

	// 6. Empty unborn repo (zero commits) should be skipped gracefully.
	_ = initTestRepo(t, wsRoot, "zeta-empty")

	// Configure workspace root on board.
	cfgRes, _ := callToolJSON[tabbymcp.ConfigOutput](t, sess, "tabby_config", map[string]any{
		"action":          "update",
		"workspace_roots": []string{wsRoot},
	})
	if cfgRes.IsError {
		t.Fatalf("configure workspace_roots failed: %+v", cfgRes)
	}

	// Create prerequisite card + active release card for epsilon-active.
	_, prereq := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action": "create",
		"title":  "Finish QA audit",
		"column": "backlog",
	})
	_, relCard := callToolJSON[tabbymcp.CardOutput](t, sess, "tabby_card", map[string]any{
		"action":      "create",
		"title":       "Release epsilon v0.6.0",
		"column":      "approval",
		"tags":        []string{"release"},
		"depends_on":  []string{prereq.Card.ID},
		"environment": map[string]any{"path": epsilonDir, "mode": "git"},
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

	// Default call (include_untagged=false).
	res, out := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{})
	if res.IsError {
		t.Fatalf("tabby_releases {} returned error: %+v", res)
	}
	if out.Surface != "releases" {
		t.Fatalf("Surface = %q, want releases", out.Surface)
	}
	if out.Title != "Releases" {
		t.Fatalf("Title = %q, want Releases", out.Title)
	}

	// Verify Pending: beta-patch + gamma-minor (delta-untagged excluded by default, epsilon-active in In Progress).
	if len(out.Pending) != 2 {
		t.Fatalf("got %d pending repos (%+v), want 2", len(out.Pending), out.Pending)
	}
	beta := out.Pending[0]
	if beta.Name != "beta-patch" || beta.LatestTag != "v0.2.0" || beta.AheadCount != 1 ||
		beta.SuggestedBump != "patch" || beta.SuggestedVersion != "v0.2.1" || beta.DirtyCount != 1 {
		t.Fatalf("unexpected beta pending repo: %+v", beta)
	}
	if len(beta.Highlights) != 1 || beta.Highlights[0] != "fix: guard nil pointer" {
		t.Fatalf("unexpected beta highlights: %+v", beta.Highlights)
	}

	gamma := out.Pending[1]
	if gamma.Name != "gamma-minor" || gamma.LatestTag != "v1.2.3" || gamma.AheadCount != 1 ||
		gamma.SuggestedBump != "minor" || gamma.SuggestedVersion != "v1.3.0" || gamma.DirtyCount != 0 {
		t.Fatalf("unexpected gamma pending repo: %+v", gamma)
	}

	// Verify In Progress: only epsilon-active release card in Approval.
	if len(out.InProgress) != 1 {
		t.Fatalf("got %d in_progress cards (%+v), want 1", len(out.InProgress), out.InProgress)
	}
	ip := out.InProgress[0]
	if ip.CardID != relCard.Card.ID || ip.TargetVersion != "v0.6.0" || ip.ColumnID != "approval" || ip.ColumnLabel != "Approval" {
		t.Fatalf("unexpected in_progress entry: %+v", ip)
	}
	if len(ip.BlockedBy) != 1 || ip.BlockedBy[0] != prereq.Card.ID {
		t.Fatalf("BlockedBy = %v, want [%s]", ip.BlockedBy, prereq.Card.ID)
	}

	// Verify Released: alpha-released at v1.0.0.
	if len(out.Released) != 1 {
		t.Fatalf("got %d released repos (%+v), want 1", len(out.Released), out.Released)
	}
	alpha := out.Released[0]
	if alpha.Name != "alpha-released" || alpha.LatestTag != "v1.0.0" || alpha.AheadCount != 0 || alpha.ReleasedAt == "" {
		t.Fatalf("unexpected released repo: %+v", alpha)
	}

	// Verify text summary mentions counts and repos.
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdkmcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	text := sb.String()
	for _, want := range []string{"2 pending", "1 in progress", "1 released", "beta-patch", "gamma-minor", relCard.Card.ID, "alpha-released"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in text summary, got:\n%s", want, text)
		}
	}

	// IncludeUntagged=true surfaces delta-untagged in Pending.
	resUntagged, withUntagged := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"include_untagged": true,
	})
	if resUntagged.IsError {
		t.Fatalf("tabby_releases include_untagged returned error: %+v", resUntagged)
	}
	if len(withUntagged.Pending) != 3 {
		t.Fatalf("with include_untagged got %d pending repos (%+v), want 3", len(withUntagged.Pending), withUntagged.Pending)
	}
	var foundDelta bool
	for _, r := range withUntagged.Pending {
		if r.Name == "delta-untagged" {
			foundDelta = true
			if !r.Untagged || r.AheadCount != 1 || r.SuggestedBump != "minor" || r.SuggestedVersion != "v0.1.0" {
				t.Fatalf("unexpected untagged repo: %+v", r)
			}
		}
	}
	if !foundDelta {
		t.Fatalf("delta-untagged missing when include_untagged=true: %+v", withUntagged.Pending)
	}

	// Workspaces filter restricts results cleanly.
	_, filteredWS := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"workspaces": []string{"gamma-minor", "alpha-released"},
	})
	if len(filteredWS.Pending) != 1 || filteredWS.Pending[0].Name != "gamma-minor" ||
		len(filteredWS.InProgress) != 0 ||
		len(filteredWS.Released) != 1 || filteredWS.Released[0].Name != "alpha-released" {
		t.Fatalf("unexpected workspaces filter result: %+v", filteredWS)
	}

	// Query filter matches highlights, tags, and release cards.
	_, filteredQ := callToolJSON[tabbymcp.ReleasesOutput](t, sess, "tabby_releases", map[string]any{
		"query": "nil pointer",
	})
	if len(filteredQ.Pending) != 1 || filteredQ.Pending[0].Name != "beta-patch" ||
		len(filteredQ.InProgress) != 0 || len(filteredQ.Released) != 0 {
		t.Fatalf("unexpected query filter result: %+v", filteredQ)
	}
}

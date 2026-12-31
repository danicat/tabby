// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/danicat/tabby/internal/domain"
)

func TestInspectGitReleaseRepoFailClosedAndEarlyUntaggedSkip(t *testing.T) {
	t.Parallel()

	ws := domain.DiscoveredWorkspace{Name: "demo", Path: "/tmp/demo"}

	t.Run("tagged repo fails closed on git status error", func(t *testing.T) {
		t.Parallel()
		runner := func(_ context.Context, _ string, args ...string) (string, error) {
			switch args[0] {
			case "rev-parse":
				return "deadbeef\n", nil
			case "describe":
				return "v1.2.3\n", nil
			case "status":
				return "", errors.New("status failed")
			default:
				t.Fatalf("unexpected git command %v", args)
				return "", nil
			}
		}
		if repo, ok := inspectGitReleaseRepoWith(context.Background(), ws, false, runner); ok {
			t.Fatalf("expected ok=false when git status fails, got repo=%+v", repo)
		}
	})

	t.Run("tagged repo fails closed on rev-list error", func(t *testing.T) {
		t.Parallel()
		runner := func(_ context.Context, _ string, args ...string) (string, error) {
			switch args[0] {
			case "rev-parse":
				return "deadbeef\n", nil
			case "describe":
				return "v1.2.3\n", nil
			case "status":
				return "", nil
			case "rev-list":
				return "", context.DeadlineExceeded
			default:
				t.Fatalf("unexpected git command %v", args)
				return "", nil
			}
		}
		if repo, ok := inspectGitReleaseRepoWith(context.Background(), ws, false, runner); ok {
			t.Fatalf("expected ok=false when rev-list fails, got repo=%+v", repo)
		}
	})

	t.Run("tagged repo fails closed on invalid rev-list count", func(t *testing.T) {
		t.Parallel()
		runner := func(_ context.Context, _ string, args ...string) (string, error) {
			switch args[0] {
			case "rev-parse":
				return "deadbeef\n", nil
			case "describe":
				return "v1.2.3\n", nil
			case "status":
				return "", nil
			case "rev-list":
				return "not-a-number\n", nil
			default:
				t.Fatalf("unexpected git command %v", args)
				return "", nil
			}
		}
		if repo, ok := inspectGitReleaseRepoWith(context.Background(), ws, false, runner); ok {
			t.Fatalf("expected ok=false when rev-list output is invalid, got repo=%+v", repo)
		}
	})

	t.Run("untagged repo skips git status early when includeUntagged is false", func(t *testing.T) {
		t.Parallel()
		var calls []string
		runner := func(_ context.Context, _ string, args ...string) (string, error) {
			calls = append(calls, args[0])
			switch args[0] {
			case "rev-parse":
				return "deadbeef\n", nil
			case "describe":
				return "", errors.New("fatal: No names found")
			default:
				t.Fatalf("expected early exit before %v", args)
				return "", nil
			}
		}
		if repo, ok := inspectGitReleaseRepoWith(context.Background(), ws, false, runner); ok {
			t.Fatalf("expected ok=false for excluded untagged repo, got repo=%+v", repo)
		}
		if !slices.Equal(calls, []string{"rev-parse", "describe"}) {
			t.Fatalf("calls = %v, want [rev-parse describe]", calls)
		}
	})

	t.Run("untagged repo fails closed on status or rev-list error when includeUntagged is true", func(t *testing.T) {
		t.Parallel()
		for _, failCmd := range []string{"status", "rev-list"} {
			runner := func(_ context.Context, _ string, args ...string) (string, error) {
				switch args[0] {
				case "rev-parse":
					return "deadbeef\n", nil
				case "describe":
					return "", errors.New("fatal: No names found")
				case "status":
					if failCmd == "status" {
						return "", context.DeadlineExceeded
					}
					return "", nil
				case "rev-list":
					if failCmd == "rev-list" {
						return "", context.DeadlineExceeded
					}
					return "3\n", nil
				default:
					t.Fatalf("unexpected git command %v", args)
					return "", nil
				}
			}
			if repo, ok := inspectGitReleaseRepoWith(context.Background(), ws, true, runner); ok {
				t.Fatalf("failCmd=%s: expected ok=false, got repo=%+v", failCmd, repo)
			}
		}
	})

	t.Run("canceled context during describe fails closed even when includeUntagged is true", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		runner := func(_ context.Context, _ string, args ...string) (string, error) {
			switch args[0] {
			case "rev-parse":
				return "deadbeef\n", nil
			case "describe":
				cancel()
				return "", context.Canceled
			default:
				t.Fatalf("unexpected git command %v", args)
				return "", nil
			}
		}
		if repo, ok := inspectGitReleaseRepoWith(ctx, ws, true, runner); ok {
			t.Fatalf("expected ok=false on canceled describe, got repo=%+v", repo)
		}
	})
}

func TestExtractTargetVersionRuneSafe(t *testing.T) {
	t.Parallel()

	// 390 multi-byte runes (> 1100 bytes) followed by a version still within 400 runes.
	descWithin400Runes := strings.Repeat("日", 390) + " v2.3.4"
	if got := extractTargetVersion("Prepare release", descWithin400Runes); got != "v2.3.4" {
		t.Fatalf("extractTargetVersion within 400 runes = %q, want v2.3.4", got)
	}

	// Version past 400 runes should not be matched.
	descPast400Runes := strings.Repeat("日", 410) + " v9.9.9"
	if got := extractTargetVersion("Prepare release", descPast400Runes); got != "" {
		t.Fatalf("extractTargetVersion past 400 runes = %q, want empty", got)
	}
}

func TestInspectGitReleaseRepoOptionInjectionAndEndOfOptions(t *testing.T) {
	t.Parallel()

	ws := domain.DiscoveredWorkspace{Name: "demo", Path: "/tmp/demo"}

	t.Run("rejects leading-dash tag before invoking status, rev-list, or log", func(t *testing.T) {
		t.Parallel()
		var calls []string
		runner := func(_ context.Context, _ string, args ...string) (string, error) {
			calls = append(calls, args[0])
			switch args[0] {
			case "rev-parse":
				return "deadbeef\n", nil
			case "describe":
				return "--output=pwned\n", nil
			default:
				t.Fatalf("unexpected git command %v after leading-dash tag", args)
				return "", nil
			}
		}
		if repo, ok := inspectGitReleaseRepoWith(context.Background(), ws, true, runner); ok {
			t.Fatalf("expected ok=false for leading-dash tag, got repo=%+v", repo)
		}
		if !slices.Equal(calls, []string{"rev-parse", "describe"}) {
			t.Fatalf("calls = %v, want [rev-parse describe]", calls)
		}
	})

	t.Run("real git repo with leading-dash tag ref is rejected without writing files", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		runGit := func(args ...string) {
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
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
			}
		}
		runGit("init", "-b", "main")
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# demo\n"), 0o644); err != nil {
			t.Fatalf("write README: %v", err)
		}
		runGit("add", "README.md")
		runGit("commit", "-m", "chore: init")
		runGit("update-ref", "refs/tags/--output=pwned", "HEAD")

		if repo, ok := inspectGitReleaseRepo(context.Background(), domain.DiscoveredWorkspace{Name: "pwn", Path: dir}, true); ok {
			t.Fatalf("expected ok=false for repo with leading-dash tag, got repo=%+v", repo)
		}
		if _, err := os.Stat(filepath.Join(dir, "pwned")); !os.IsNotExist(err) {
			t.Fatalf("expected no pwned file to be created, stat err = %v", err)
		}
	})

	t.Run("pending repo passes --end-of-options and skips ReleasedAt git log", func(t *testing.T) {
		t.Parallel()
		var allCalls [][]string
		runner := func(_ context.Context, _ string, args ...string) (string, error) {
			allCalls = append(allCalls, slices.Clone(args))
			switch args[0] {
			case "rev-parse":
				return "deadbeef\n", nil
			case "describe":
				return "v1.0.0\n", nil
			case "status":
				return "", nil
			case "rev-list":
				return "2\n", nil
			case "log":
				if slices.Contains(args, "--format=%cs") {
					t.Fatalf("unexpected ReleasedAt git log call on pending repo: %v", args)
				}
				return "feat: add feature\nfix: patch bug\n", nil
			default:
				t.Fatalf("unexpected git command %v", args)
				return "", nil
			}
		}

		repo, ok := inspectGitReleaseRepoWith(context.Background(), ws, false, runner)
		if !ok {
			t.Fatalf("expected ok=true for pending repo")
		}
		if repo.ReleasedAt != "" {
			t.Fatalf("expected empty ReleasedAt on pending repo, got %q", repo.ReleasedAt)
		}
		if repo.AheadCount != 2 || repo.SuggestedBump != "minor" || repo.SuggestedVersion != "v1.1.0" {
			t.Fatalf("unexpected pending repo: %+v", repo)
		}
		for _, call := range allCalls {
			switch call[0] {
			case "rev-parse", "rev-list", "log":
				idx := slices.Index(call, "--end-of-options")
				if idx < 0 || idx != len(call)-2 {
					t.Fatalf("expected --end-of-options immediately before revision arg in %v", call)
				}
			}
		}
	})

	t.Run("released repo passes --end-of-options and fetches ReleasedAt", func(t *testing.T) {
		t.Parallel()
		var allCalls [][]string
		runner := func(_ context.Context, _ string, args ...string) (string, error) {
			allCalls = append(allCalls, slices.Clone(args))
			switch args[0] {
			case "rev-parse":
				return "deadbeef\n", nil
			case "describe":
				return "v1.0.0\n", nil
			case "status":
				return "", nil
			case "rev-list":
				return "0\n", nil
			case "log":
				return "2026-04-01\n", nil
			default:
				t.Fatalf("unexpected git command %v", args)
				return "", nil
			}
		}

		repo, ok := inspectGitReleaseRepoWith(context.Background(), ws, false, runner)
		if !ok {
			t.Fatalf("expected ok=true for released repo")
		}
		if repo.ReleasedAt != "2026-04-01" {
			t.Fatalf("ReleasedAt = %q, want 2026-04-01", repo.ReleasedAt)
		}
		for _, call := range allCalls {
			switch call[0] {
			case "rev-parse", "rev-list", "log":
				idx := slices.Index(call, "--end-of-options")
				if idx < 0 || idx != len(call)-2 {
					t.Fatalf("expected --end-of-options immediately before revision arg in %v", call)
				}
			}
		}
	})
}

func TestCanonicalReleasePathEmptyInput(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"", "   ", "\t\n"} {
		if got := canonicalReleasePath(raw); got != "" {
			t.Fatalf("canonicalReleasePath(%q) = %q, want empty string", raw, got)
		}
	}
}

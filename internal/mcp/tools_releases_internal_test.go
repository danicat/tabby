// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"errors"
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

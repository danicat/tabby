// SPDX-License-Identifier: Apache-2.0

package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/danicat/tabby/internal/domain"
)

// WorktreeManager manages per-card git worktrees, git invariants, and serialized merges.
type WorktreeManager struct {
	root      string
	mu        sync.Mutex
	repoLocks map[string]*sync.Mutex
}

// NewWorktreeManager creates a worktree manager rooted at root.
func NewWorktreeManager(root string) (*WorktreeManager, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("worktree root must not be empty")
	}
	abs, err := domain.ExpandAbsPath(root)
	if err != nil {
		return nil, fmt.Errorf("resolve worktree root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("create worktree root: %w", err)
	}
	return &WorktreeManager{root: abs, repoLocks: make(map[string]*sync.Mutex)}, nil
}

func (m *WorktreeManager) repoLock(repoDir string) *sync.Mutex {
	key, err := filepath.Abs(repoDir)
	if err != nil {
		key = repoDir
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if l := m.repoLocks[key]; l != nil {
		return l
	}
	l := &sync.Mutex{}
	m.repoLocks[key] = l
	return l
}

// WorktreePath returns the flat per-card worktree directory (<root>/<cardID>).
func (m *WorktreeManager) WorktreePath(cardID string) string {
	return filepath.Join(m.root, cardID)
}

// BranchName returns the canonical per-card branch name.
func BranchName(cardID string) string { return "tabby/" + cardID }

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return strings.TrimSpace(out.String()), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// EnsureGitInstalled verifies the git executable is available on PATH.
func EnsureGitInstalled() error {
	if _, err := exec.LookPath("git"); err != nil {
		return errors.New("git CLI not found on PATH: install git before running cards with Git or Worktree environments")
	}
	return nil
}

// ValidateGitRepo verifies git is installed and repoDir exists inside a git repository,
// returning its top-level path.
func (m *WorktreeManager) ValidateGitRepo(ctx context.Context, repoDir string) (string, error) {
	if err := EnsureGitInstalled(); err != nil {
		return "", err
	}
	repoDir = strings.TrimSpace(repoDir)
	if repoDir == "" {
		return "", errors.New("environment path is empty; configure a local directory on the card")
	}
	absDir, err := domain.ExpandAbsPath(repoDir)
	if err != nil {
		return "", fmt.Errorf("resolve environment path %q: %w", repoDir, err)
	}
	info, err := os.Stat(absDir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("environment directory %q does not exist or is not a directory", repoDir)
	}
	top, err := runGit(ctx, absDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("environment %q is not a Git repository; initialize Git or switch the card environment mode to Folder", repoDir)
	}
	return top, nil
}

// EnsureWorktree creates or reuses the per-card git worktree at <root>/<cardID>.
func (m *WorktreeManager) EnsureWorktree(ctx context.Context, repoDir, cardID string) (string, string, error) {
	if !domain.IsSafePathSegment(cardID) {
		return "", "", fmt.Errorf("invalid worktree path segment %q", cardID)
	}
	top, err := m.ValidateGitRepo(ctx, repoDir)
	if err != nil {
		return "", "", err
	}
	lock := m.repoLock(top)
	lock.Lock()
	defer lock.Unlock()

	workDir := m.WorktreePath(cardID)
	branch := BranchName(cardID)
	if _, err := os.Stat(filepath.Join(workDir, ".git")); err == nil {
		return workDir, branch, nil
	}
	if err := os.MkdirAll(filepath.Dir(workDir), 0o755); err != nil {
		return "", "", fmt.Errorf("create worktree parent: %w", err)
	}
	_, _ = runGit(ctx, top, "worktree", "prune")
	if _, err := runGit(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		if _, err := runGit(ctx, top, "worktree", "add", workDir, branch); err != nil {
			return "", "", err
		}
		return workDir, branch, nil
	}
	if _, err := runGit(ctx, top, "worktree", "add", "-b", branch, workDir, "HEAD"); err != nil {
		return "", "", err
	}
	return workDir, branch, nil
}

// IsGitRepo reports whether dir is inside a Git repository.
func (m *WorktreeManager) IsGitRepo(ctx context.Context, dir string) bool {
	_, err := m.ValidateGitRepo(ctx, dir)
	return err == nil
}

// HasCommits reports whether dir is a Git repository with at least one commit on HEAD.
func (m *WorktreeManager) HasCommits(ctx context.Context, dir string) bool {
	top, err := m.ValidateGitRepo(ctx, dir)
	if err != nil {
		return false
	}
	_, err = runGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD")
	return err == nil
}

// HasRemote reports whether the Git repository at repoDir has at least one remote configured.
func (m *WorktreeManager) HasRemote(ctx context.Context, repoDir string) (bool, error) {
	top, err := m.ValidateGitRepo(ctx, repoDir)
	if err != nil {
		return false, err
	}
	out, err := runGit(ctx, top, "remote")
	if err != nil {
		return false, fmt.Errorf("check git remotes: %w", err)
	}
	return strings.TrimSpace(out) != "", nil
}

// PrepareWorkspace prepares the execution directory strictly according to the card's
// declared Environment mode (folder, git, or worktree) with zero silent fallbacks.
func (m *WorktreeManager) PrepareWorkspace(ctx context.Context, env domain.Environment, cardID string) (workDir, branch string, usedWorktree bool, err error) {
	norm, err := domain.NormalizeEnvironment(&env)
	if err != nil {
		return "", "", false, err
	}
	if norm == nil {
		return "", "", false, errors.New("card environment path is empty; assign a folder before running an automatic stage")
	}
	absDir, err := domain.ExpandAbsPath(norm.Path)
	if err != nil {
		return "", "", false, fmt.Errorf("resolve environment path %q: %w", norm.Path, err)
	}

	switch norm.Mode {
	case domain.EnvModeFolder:
		info, statErr := os.Stat(absDir)
		if statErr != nil {
			if !os.IsNotExist(statErr) {
				return "", "", false, fmt.Errorf("inspect folder %q: %w", norm.Path, statErr)
			}
			if err := os.MkdirAll(absDir, 0o755); err != nil {
				return "", "", false, fmt.Errorf("create folder %q: %w", norm.Path, err)
			}
			return absDir, "", false, nil
		}
		if !info.IsDir() {
			return "", "", false, fmt.Errorf("environment path %q is not a directory", norm.Path)
		}
		return absDir, "", false, nil

	case domain.EnvModeGit:
		if _, err := m.ValidateGitRepo(ctx, absDir); err != nil {
			return "", "", false, err
		}
		return absDir, "", false, nil

	case domain.EnvModeWorktree:
		top, err := m.ValidateGitRepo(ctx, absDir)
		if err != nil {
			return "", "", false, err
		}
		if _, err := runGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
			return "", "", false, fmt.Errorf("repository %q has no commits yet; switch the card environment mode to Git or Folder, or make an initial commit first", norm.Path)
		}
		if _, err := runGit(ctx, top, "symbolic-ref", "--quiet", "HEAD"); err != nil {
			return "", "", false, fmt.Errorf("repository %q is on a detached HEAD; check out a branch before running in Worktree mode", norm.Path)
		}
		wtDir, br, wtErr := m.EnsureWorktree(ctx, absDir, cardID)
		if wtErr != nil {
			return "", "", false, wtErr
		}
		return wtDir, br, true, nil

	default:
		return "", "", false, fmt.Errorf("invalid environment mode %q: must be folder, git, or worktree", norm.Mode)
	}
}

// CleanupWorktree removes a card's worktree directory and prunes git metadata.
func (m *WorktreeManager) CleanupWorktree(ctx context.Context, repoDir, cardID string) error {
	if !domain.IsSafePathSegment(cardID) {
		return nil
	}
	workDir := m.WorktreePath(cardID)
	if strings.TrimSpace(repoDir) != "" {
		if top, err := m.ValidateGitRepo(ctx, repoDir); err == nil {
			lock := m.repoLock(top)
			lock.Lock()
			defer lock.Unlock()
			_, _ = runGit(ctx, top, "worktree", "remove", "--force", workDir)
			_, _ = runGit(ctx, top, "worktree", "prune")
			_, _ = runGit(ctx, top, "branch", "-d", BranchName(cardID))
			if err := os.RemoveAll(workDir); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
	}
	if err := os.RemoveAll(workDir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// SweepOrphans removes any flat worktree directories whose cards are no longer active.
func (m *WorktreeManager) SweepOrphans(ctx context.Context, isActive func(cardID string) bool) error {
	entries, err := os.ReadDir(m.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, c := range entries {
		if !c.IsDir() || isActive(c.Name()) {
			continue
		}
		workDir := filepath.Join(m.root, c.Name())
		repoDir := discoverMainRepo(ctx, workDir)
		_ = m.CleanupWorktree(ctx, repoDir, c.Name())
	}
	return nil
}

func discoverMainRepo(ctx context.Context, workDir string) string {
	common, err := runGit(ctx, workDir, "rev-parse", "--git-common-dir")
	if err != nil || common == "" {
		return ""
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(workDir, common)
	}
	return filepath.Dir(filepath.Clean(common))
}

// CheckCleanGit verifies the working tree at workDir has no uncommitted or untracked files.
// Untracked symlinks to directories matched by a trailing-slash `.gitignore` rule (such as
// `node_modules` symlinked from the primary checkout when `.gitignore` lists `node_modules/`)
// are treated as ignored rather than dirty.
func (m *WorktreeManager) CheckCleanGit(ctx context.Context, workDir string) (bool, string, error) {
	out, err := runGit(ctx, workDir, "status", "--porcelain")
	if err != nil {
		return false, out, err
	}
	if strings.TrimSpace(out) == "" {
		return true, "", nil
	}
	mainRepo := discoverMainRepo(ctx, workDir)
	var dirty []string
	for line := range strings.SplitSeq(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if after, ok := strings.CutPrefix(line, "?? "); ok {
			rel := strings.Trim(after, "\"")
			if isIgnoredDirSymlink(ctx, workDir, mainRepo, rel) {
				continue
			}
		}
		dirty = append(dirty, line)
	}
	if len(dirty) == 0 {
		return true, "", nil
	}
	return false, strings.Join(dirty, "\n"), nil
}

func isIgnoredDirSymlink(ctx context.Context, workDir, mainRepo, rel string) bool {
	if rel == "" || strings.HasSuffix(rel, "/") {
		return false
	}
	full := filepath.Join(workDir, filepath.FromSlash(rel))
	linfo, err := os.Lstat(full)
	if err != nil || linfo.Mode()&os.ModeSymlink == 0 {
		return false
	}
	tinfo, err := os.Stat(full)
	if err != nil || !tinfo.IsDir() {
		return false
	}
	if mainRepo != "" && mainRepo != workDir {
		if _, err := runGit(ctx, mainRepo, "check-ignore", "-q", "--no-index", rel+"/"); err == nil {
			return true
		}
	}
	if _, err := runGit(ctx, workDir, "check-ignore", "-q", "--no-index", rel); err == nil {
		return true
	}
	return false
}

// CheckDiff verifies non-empty committed or working-tree changes relative to the main repo base ref.
func (m *WorktreeManager) CheckDiff(ctx context.Context, workDir string) (bool, string, string, error) {
	headSHA, err := runGit(ctx, workDir, "rev-parse", "HEAD")
	if err != nil {
		return false, "", "", err
	}
	base := resolveBaseRef(ctx, workDir)
	var stat string
	if base != "" {
		if s, err := runGit(ctx, workDir, "diff", "--stat", base+"...HEAD"); err == nil && s != "" {
			stat = s
		}
	}
	if stat != "" {
		return true, stat, headSHA, nil
	}
	status, err := runGit(ctx, workDir, "status", "--porcelain")
	if err != nil {
		return false, "", headSHA, err
	}
	if strings.TrimSpace(status) != "" {
		wtStat, _ := runGit(ctx, workDir, "diff", "--stat")
		if wtStat == "" {
			wtStat = status
		}
		return true, wtStat, headSHA, nil
	}
	return false, "", headSHA, nil
}

func resolveBaseRef(ctx context.Context, workDir string) string {
	if mainRepo := discoverMainRepo(ctx, workDir); mainRepo != "" {
		if cur, err := runGit(ctx, mainRepo, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && cur != "" && cur != "HEAD" {
			return cur
		}
		if sha, err := runGit(ctx, mainRepo, "rev-parse", "HEAD"); err == nil && sha != "" {
			return sha
		}
	}
	for _, candidate := range []string{"main", "master"} {
		if _, err := runGit(ctx, workDir, "rev-parse", "--verify", "--quiet", candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// AutoMerge merges tabby/<cardID> into the repository's checked-out branch, serialized per repo,
// records the resulting HEAD SHA and diff stat, and cleans up the card's worktree.
func (m *WorktreeManager) AutoMerge(ctx context.Context, repoDir, cardID string) (string, string, error) {
	if !domain.IsSafePathSegment(cardID) {
		return "", "", fmt.Errorf("invalid worktree path segment %q", cardID)
	}
	top, err := m.ValidateGitRepo(ctx, repoDir)
	if err != nil {
		return "", "", err
	}
	lock := m.repoLock(top)
	lock.Lock()
	defer lock.Unlock()

	branch := BranchName(cardID)
	workDir := m.WorktreePath(cardID)
	if _, err := os.Stat(filepath.Join(workDir, ".git")); err == nil {
		clean, statusOut, err := m.CheckCleanGit(ctx, workDir)
		if err != nil {
			return "", "", fmt.Errorf("check worktree git status: %w", err)
		}
		if !clean {
			return "", "", fmt.Errorf("card worktree has uncommitted changes; commit before merge:\n%s", statusOut)
		}
	}
	if _, err := runGit(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
		sha, shaErr := runGit(ctx, top, "rev-parse", "HEAD")
		if shaErr != nil {
			return "", "", shaErr
		}
		return sha, "", nil
	}
	cleanRepo, repoStatus, err := m.CheckCleanGit(ctx, top)
	if err != nil {
		return "", "", fmt.Errorf("check repository git status: %w", err)
	}
	if !cleanRepo {
		return "", "", fmt.Errorf("target repository has uncommitted changes; clean %s before auto-merge:\n%s", top, repoStatus)
	}
	if _, err := runGit(ctx, top, "symbolic-ref", "-q", "HEAD"); err != nil {
		return "", "", fmt.Errorf("target repository %s is in detached HEAD state; check out a branch before auto-merge", top)
	}
	preSHA, err := runGit(ctx, top, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}
	if _, err := runGit(ctx, top, "merge", "--no-edit", branch); err != nil {
		abortCtx, abortCancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, abortErr := runGit(abortCtx, top, "merge", "--abort")
		abortCancel()
		if abortErr != nil {
			return "", "", fmt.Errorf("merge %s failed (%w) and git merge --abort also failed (%v); inspect %s manually", branch, err, abortErr, top)
		}
		return "", "", fmt.Errorf("merge %s failed (aborted cleanly): %w", branch, err)
	}
	headSHA, err := runGit(ctx, top, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}
	diffStat, _ := runGit(ctx, top, "diff", "--stat", preSHA+".."+headSHA)
	_, _ = runGit(ctx, top, "worktree", "remove", "--force", workDir)
	_, _ = runGit(ctx, top, "worktree", "prune")
	_, _ = runGit(ctx, top, "branch", "-d", branch)
	_ = os.RemoveAll(workDir)
	return headSHA, diffStat, nil
}

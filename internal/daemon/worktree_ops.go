//go:build !android && !ios

package daemon

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"amate/internal/protocol"
)

func worktreeUnmergedCount(ctx context.Context, repoRoot, branch string) int {
	if branch == "" {
		return 0
	}
	out, err := runGit(ctx, repoRoot, "rev-list", "--count", "HEAD.."+branch)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n
}

func deleteWorktreeBranch(ctx context.Context, repoRoot, branch string) error {
	if branch == "" {
		return errors.New("worktree branch is unknown")
	}
	if !runGitOK(ctx, repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch) {
		return nil
	}
	if n := worktreeUnmergedCount(ctx, repoRoot, branch); n > 0 {
		return fmt.Errorf("branch %q has %d unmerged commit(s); delete it manually if intended", branch, n)
	}
	_, err := runGit(ctx, repoRoot, "branch", "-d", "--", branch)
	return err
}

// PreviewWorktreeRemoval describes the changes in a managed worktree and
// whether its branch can be safely deleted before removal.
func (m *Manager) PreviewWorktreeRemoval(ctx context.Context, id string) (protocol.WorktreeRemovalPreview, error) {
	m.checkoutMu.Lock()
	defer m.checkoutMu.Unlock()
	preview := protocol.WorktreeRemovalPreview{SessionID: id, Changes: []protocol.DiffFile{}}
	info, ok := m.GetSession(id)
	if ok {
		preview.Path = info.WorktreePath
		if info.WorktreePath == "" {
			preview.Reason = "session has no managed worktree"
			return preview, nil
		}
		preview.IsLive = true
		preview.RepoRoot = filepath.Dir(filepath.Dir(info.WorktreePath))
		preview.Branch = currentBranch(ctx, info.WorktreePath)
		preview.CanRemove = false
		preview.Reason = "stop the session before removing its worktree"
		if diff, err := ReadWorkspaceDiff(ctx, info.WorktreePath); err == nil {
			preview.Changes = diff.Files
			preview.Dirty = len(diff.Files) > 0
		}
		return preview, nil
	}
	stored, err := m.store.LoadSession(id)
	if err != nil {
		return preview, err
	}
	info = stored
	preview.Path = info.WorktreePath
	preview.RepoRoot = filepath.Dir(filepath.Dir(info.WorktreePath))
	if info.WorktreePath == "" {
		preview.Reason = "session has no managed worktree"
		return preview, nil
	}
	if filepath.Base(filepath.Dir(info.WorktreePath)) != WorktreesDir {
		preview.Reason = "worktree path is not a managed worktree"
		return preview, nil
	}
	if info.Status != protocol.StatusStopped {
		preview.Reason = fmt.Sprintf("session metadata is still %q, not stopped; stop that session from its daemon before removing the worktree", info.Status)
		return preview, nil
	}
	preview.Branch = currentBranch(ctx, info.WorktreePath)
	if settings, serr := ReadWorktreeSettings(ctx, preview.RepoRoot); serr == nil {
		preview.TeardownConfigured = strings.TrimSpace(settings.Teardown) != ""
	}
	preview.Unmerged = worktreeUnmergedCount(ctx, preview.RepoRoot, preview.Branch)
	if diff, derr := ReadWorkspaceDiff(ctx, info.WorktreePath); derr == nil {
		if diff.Files != nil {
			preview.Changes = diff.Files
		}
		preview.Dirty = len(diff.Files) > 0
	}
	if other, inUse := m.liveWorktreeUser(id, info.WorktreePath); inUse {
		preview.Reason = fmt.Sprintf("worktree is in use by live session %s", other)
		return preview, nil
	}
	if other, serr := m.storedWorktreeUser(id, info.WorktreePath); serr != nil {
		preview.Reason = "check stored sessions: " + serr.Error()
		return preview, nil
	} else if other != "" {
		preview.Reason = fmt.Sprintf("worktree is in use by session %s", other)
		return preview, nil
	}
	preview.CanRemove = true
	return preview, nil
}

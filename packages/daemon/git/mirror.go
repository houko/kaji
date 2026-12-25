//go:build !js

package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workspace mirrors recreate a workspace of another host in a local checkout with the session-move parts (see session_move.go): the source fingerprints its working state so an unchanged workspace is not packed again, and the target applies the parts on a kaji-mirror/<branch> branch after checking that the user has not edited the checkout since the last apply.

// Reasons a checkout cannot take a mirror.
var (
	ErrMirrorNotCheckout     = errors.New("the folder is not a git checkout")
	ErrMirrorOtherRepository = errors.New("the checkout is of another repository; no remote matches the source's")
	ErrMirrorDirty           = errors.New("the checkout has uncommitted changes; commit, stash or discard them first")
	ErrMirrorBusy            = errors.New("the checkout is in the middle of a merge, rebase, cherry-pick or revert")
)

// MirrorCheckout is a local checkout a mirror writes to and where it was before the mirror started.
type MirrorCheckout struct {
	Top    string
	Branch string
	Head   string
}

// WorkingStateHash fingerprints the working state of the checkout containing cwd: HEAD and its branch, the staged and unstaged changes against HEAD (binary diffs), and the untracked files that are not ignored with their size, mode and modification time. Two checkouts in the same state on the same machine hash alike; any edit, stage, commit or branch switch changes it.
func (s *Service) WorkingStateHash(ctx context.Context, cwd string) (string, error) {
	topOut, err := runGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", ErrMirrorNotCheckout
	}
	top := strings.TrimSpace(topOut)
	h := sha256.New()
	head, _ := runGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD")
	branch, _ := runGit(ctx, top, "symbolic-ref", "--quiet", "HEAD")
	fmt.Fprintf(h, "head %s\nbranch %s\n", strings.TrimSpace(head), strings.TrimSpace(branch))
	if strings.TrimSpace(head) != "" {
		h.Write([]byte("staged\n"))
		if err := streamGit(ctx, top, h, "diff", "--cached", "--binary", "--no-color", "--no-ext-diff", "--no-textconv", "HEAD"); err != nil {
			return "", err
		}
		h.Write([]byte("unstaged\n"))
		if err := streamGit(ctx, top, h, "diff", "--binary", "--no-color", "--no-ext-diff", "--no-textconv", "HEAD"); err != nil {
			return "", err
		}
	}
	untracked, err := runGit(ctx, top, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	h.Write([]byte("untracked\n"))
	for _, p := range nulPaths(untracked) {
		info, err := os.Lstat(filepath.Join(top, filepath.FromSlash(p)))
		if err != nil {
			// A file removed while it was listed is a change the next hash sees.
			fmt.Fprintf(h, "%s\x00gone\n", p)
			continue
		}
		fmt.Fprintf(h, "%s\x00%d\x00%o\x00%d\n", p, info.Size(), info.Mode(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// streamGit runs git in cwd and writes its output to w instead of buffering it.
func streamGit(ctx context.Context, cwd string, w io.Writer, args ...string) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	cmd.Env = gitEnv()
	var stderr bytes.Buffer
	cmd.Stdout = w
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return &gitCmdError{args: args, stderr: stderr.String(), err: err}
	}
	return nil
}

// MirrorSourceInfo reads the git state a mirror of the checkout containing cwd follows, without packing anything.
func (s *Service) MirrorSourceInfo(ctx context.Context, cwd string) (protocol.SessionMoveGit, error) {
	var g protocol.SessionMoveGit
	topOut, err := runGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return g, ErrMirrorNotCheckout
	}
	top := strings.TrimSpace(topOut)
	head, err := runGit(ctx, top, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return g, errors.New("the repository has no commits")
	}
	g.HeadSHA = strings.TrimSpace(head)
	g.RemoteURL = s.RemoteURL(ctx, top)
	if g.RemoteURL == "" {
		return g, errors.New("the repository has no origin remote")
	}
	if out, err := runGit(ctx, top, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		g.Branch = strings.TrimSpace(out)
	}
	return g, nil
}

// CheckMirrorTarget checks that dir is a clean checkout of the repository at remoteURL with no merge or rebase in progress, and returns its top level and where it is now.
func (s *Service) CheckMirrorTarget(ctx context.Context, dir, remoteURL string) (MirrorCheckout, error) {
	var c MirrorCheckout
	topOut, err := runGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return c, ErrMirrorNotCheckout
	}
	c.Top = strings.TrimSpace(topOut)
	if s.MoveRemoteName(ctx, c.Top, remoteURL) == "" {
		return c, ErrMirrorOtherRepository
	}
	for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		p, err := runGit(ctx, c.Top, "rev-parse", "--git-path", marker)
		if err != nil {
			return c, err
		}
		p = strings.TrimSpace(p)
		if !filepath.IsAbs(p) {
			p = filepath.Join(c.Top, p)
		}
		if _, err := os.Stat(p); err == nil {
			return c, ErrMirrorBusy
		}
	}
	status, err := runGit(ctx, c.Top, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return c, err
	}
	if strings.TrimSpace(status) != "" {
		return c, ErrMirrorDirty
	}
	if out, err := runGit(ctx, c.Top, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		c.Head = strings.TrimSpace(out)
	}
	if out, err := runGit(ctx, c.Top, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		c.Branch = strings.TrimSpace(out)
	}
	return c, nil
}

// MirrorTargetState reports the HEAD and branch of a mirror's checkout and whether it has no changes at all.
func (s *Service) MirrorTargetState(ctx context.Context, top string) (head, branch string, clean bool, err error) {
	status, err := runGit(ctx, top, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return "", "", false, err
	}
	if out, err := runGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		head = strings.TrimSpace(out)
	}
	if out, err := runGit(ctx, top, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		branch = strings.TrimSpace(out)
	}
	return head, branch, strings.TrimSpace(status) == "", nil
}

// MirrorBranchName returns the local branch a mirror of sourceBranch checks out in repo: kaji-mirror/<sourceBranch>, or kaji-mirror/detached for a detached source or a name git rejects.
func (s *Service) MirrorBranchName(ctx context.Context, repo, sourceBranch string) string {
	if sourceBranch != "" {
		name := protocol.MirrorBranchPrefix + sourceBranch
		if _, err := runGit(ctx, repo, "check-ref-format", "--branch", name); err == nil {
			return name
		}
	}
	return protocol.MirrorBranchPrefix + "detached"
}

// mirrorHeadKey is the git setting that records the commit a mirror last put on branch; git drops it when the branch is deleted.
func mirrorHeadKey(branch string) string { return "branch." + branch + ".kajiMirrorHead" }

// CheckMirrorBranch refuses a mirror branch that moving would take commits from: ones on no other branch, remote or tag, which no mirror put there. known names further commits that came from the source.
func (s *Service) CheckMirrorBranch(ctx context.Context, top, branch string, known ...string) error {
	tip, err := runGit(ctx, top, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil {
		// The branch does not exist yet.
		return nil
	}
	if recorded, err := runGit(ctx, top, "config", "--get", mirrorHeadKey(branch)); err == nil {
		known = append(known, strings.TrimSpace(recorded))
	}
	args := []string{"rev-list", "--max-count=1", strings.TrimSpace(tip), "--not", "--exclude=" + branch, "--branches", "--remotes", "--tags"}
	for _, sha := range known {
		if sha == "" {
			continue
		}
		if _, err := runGit(ctx, top, "cat-file", "-e", sha+"^{commit}"); err == nil {
			args = append(args, sha)
		}
	}
	own, err := runGit(ctx, top, args...)
	if err != nil {
		return err
	}
	if own = strings.TrimSpace(own); own != "" {
		return fmt.Errorf("the branch %s has commits that no other branch has, such as %.9s, and mirroring would drop them; keep them on a branch of your own first: git branch <name> %s", branch, own, branch)
	}
	return nil
}

// ApplyMirror makes the checkout at top equal the mirrored workspace: it brings in the commits (from bundle, or the remote when bundle is ""), discards what the previous apply left in the working tree, points the mirror branch at the source HEAD and checks it out, then applies the tracked changes (patchFile) and untracked files (tarFile), either of which may be "". The caller has checked that the working tree holds nothing but the previous apply, whose commit was applied; ignored files are kept. A mirror branch with commits of the user's own is refused before anything changes. It returns the branch and the untracked entries it left out.
func (s *Service) ApplyMirror(ctx context.Context, top string, g protocol.SessionMoveGit, applied, bundle, patchFile, tarFile string) (string, []protocol.SessionMoveSkipped, error) {
	if _, err := s.fetchMoveCommits(ctx, top, g, bundle); err != nil {
		return "", nil, err
	}
	branch := s.MirrorBranchName(ctx, top, g.Branch)
	if err := s.CheckMirrorBranch(ctx, top, branch, applied, g.HeadSHA); err != nil {
		return "", nil, err
	}
	if err := discardWorkingTree(ctx, top); err != nil {
		return "", nil, err
	}
	if _, err := runGit(ctx, top, "checkout", "--quiet", "--no-track", "-B", branch, g.HeadSHA); err != nil {
		return "", nil, err
	}
	// Without the record the commits of an unpushed source would look like the user's own once the source rewrites them.
	if _, err := runGit(ctx, top, "config", mirrorHeadKey(branch), g.HeadSHA); err != nil {
		return "", nil, err
	}
	skipped, err := s.ApplyMoveChanges(ctx, top, patchFile, tarFile)
	return branch, skipped, err
}

// RestoreMirrorTarget discards a mirror's working tree in top and checks out branch again, or head detached when branch is "".
func (s *Service) RestoreMirrorTarget(ctx context.Context, top, branch, head string) error {
	if err := discardWorkingTree(ctx, top); err != nil {
		return err
	}
	if branch != "" {
		_, err := runGit(ctx, top, "checkout", "--quiet", branch)
		return err
	}
	if head == "" {
		return nil
	}
	_, err := runGit(ctx, top, "checkout", "--quiet", "--detach", head)
	return err
}

// discardWorkingTree resets tracked files to HEAD and removes untracked files that are not ignored.
func discardWorkingTree(ctx context.Context, top string) error {
	if _, err := runGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		if _, err := runGit(ctx, top, "reset", "--hard", "--quiet"); err != nil {
			return err
		}
	}
	_, err := runGit(ctx, top, "clean", "-fd", "--quiet")
	return err
}

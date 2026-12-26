//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// snapshotIdentity signs checkpoint commits, so a snapshot never depends on the user's git identity being configured.
var snapshotIdentity = []string{"GIT_AUTHOR_NAME=Kaji", "GIT_AUTHOR_EMAIL=kaji@localhost", "GIT_COMMITTER_NAME=Kaji", "GIT_COMMITTER_EMAIL=kaji@localhost"}

// runGitEnv is runGit with extra environment variables.
func runGitEnv(ctx context.Context, cwd string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = cwd
	cmd.Env = gitEnv(env...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), &gitCmdError{args: args, stdout: stdout.String(), stderr: stderr.String(), err: err}
	}
	return stdout.String(), nil
}

// SnapshotTree writes the checkout's working tree as a tree object, untracked files that .gitignore does not exclude included, and returns its id. It stages into a private copy of the index (GIT_INDEX_FILE), so the repository's own index and working tree stay untouched; the copy keeps git's stat cache, so unchanged files are not hashed again.
func SnapshotTree(ctx context.Context, cwd string) (string, error) {
	return snapshotTree(ctx, cwd, false)
}

// snapshotTree is SnapshotTree. With partial it leaves out the files git cannot add, such as one that only another user may read or a repository without a commit, instead of failing.
func snapshotTree(ctx context.Context, cwd string, partial bool) (string, error) {
	top, err := runGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	top = strings.TrimSpace(top)
	dir, err := os.MkdirTemp("", "kaji-snapshot-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	index := filepath.Join(dir, "index")
	env := []string{"GIT_INDEX_FILE=" + index}

	seeded := false
	if real, err := runGit(ctx, top, "rev-parse", "--path-format=absolute", "--git-path", "index"); err == nil {
		real = strings.TrimSpace(real)
		// The copy keeps the index's modification time: git trusts a cached stat only for files last modified before the index was written ("racy git"), so a fresh mtime would hide a same-size edit made in the second the index was last written. The time is read first, so an index rewritten meanwhile only makes git rehash more.
		if info, err := os.Stat(real); err == nil {
			if raw, err := os.ReadFile(real); err == nil && os.WriteFile(index, raw, 0o600) == nil {
				seeded = os.Chtimes(index, info.ModTime(), info.ModTime()) == nil
			}
		}
	}
	if !seeded {
		base := "HEAD"
		if _, err := runGit(ctx, top, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
			base = emptyTreeObjectID
		}
		if _, err := runGitEnv(ctx, top, env, "read-tree", base); err != nil {
			return "", err
		}
	}
	add := []string{"add", "-A"}
	if partial {
		add = append(add, "--ignore-errors")
	}
	if _, err := runGitEnv(ctx, top, env, add...); err != nil {
		// With --ignore-errors git adds what it can and exits 1 when that was not everything.
		if !partial || !isExitCode(err, 1) {
			return "", err
		}
		// A tracked file it could not add is still there as it was before the user's changes, which restoring the snapshot would undo.
		stale, err := runGitEnv(ctx, top, env, "diff-files", "--name-only", "--ignore-submodules=dirty", "-z")
		if err != nil {
			return "", err
		}
		if stale = strings.TrimSuffix(stale, "\x00"); stale != "" {
			if _, err := runGitEnv(ctx, top, env, append([]string{"update-index", "--force-remove", "--"}, strings.Split(stale, "\x00")...)...); err != nil {
				return "", err
			}
		}
	}
	tree, err := runGitEnv(ctx, top, env, "write-tree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(tree), nil
}

// PinSnapshot records the working tree (see SnapshotTree) as a commit whose parent is HEAD, pins it under ref so git gc keeps it, and returns the commit id.
func PinSnapshot(ctx context.Context, cwd, ref string) (string, error) {
	return pinSnapshot(ctx, cwd, ref, false)
}

// PinCheckpoint is PinSnapshot for a state to return to: it leaves out files that git cannot add, which restoring it leaves alone, rather than keeping no checkpoint because of them.
func PinCheckpoint(ctx context.Context, cwd, ref string) (string, error) {
	return pinSnapshot(ctx, cwd, ref, true)
}

func pinSnapshot(ctx context.Context, cwd, ref string, partial bool) (string, error) {
	tree, err := snapshotTree(ctx, cwd, partial)
	if err != nil {
		return "", err
	}
	return PinTree(ctx, cwd, ref, tree)
}

// PinTree keeps an already inspected tree reachable without snapshotting a moving working directory twice.
func PinTree(ctx context.Context, cwd, ref, tree string) (string, error) {
	args := []string{"commit-tree", tree, "-m", "kaji checkpoint"}
	if head, err := runGit(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		args = append(args, "-p", strings.TrimSpace(head))
	}
	out, err := runGitEnv(ctx, cwd, snapshotIdentity, args...)
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out)
	if err := PinRef(ctx, cwd, ref, sha); err != nil {
		return "", err
	}
	return sha, nil
}

// RestoreSnapshot writes the files below cwd that the snapshot ref holds, untracked ones included. It leaves the index and files the snapshot lacks alone.
func RestoreSnapshot(ctx context.Context, cwd, ref string) error {
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	// A snapshot of an empty directory, as in a new project, has nothing to restore, and git restore fails on it.
	if out, err := runGit(ctx, cwd, "ls-tree", ref); err == nil && strings.TrimSpace(out) == "" {
		return nil
	}
	// Overlay mode keeps files the snapshot lacks; restoring only the worktree keeps its untracked files untracked instead of staging them.
	_, err := runGit(ctx, cwd, "restore", "--source="+ref, "--worktree", "--overlay", "--", ".")
	return err
}

// RestorePreview says what RestoreSnapshot would write below cwd right now and how many files the snapshot lacks, which it leaves alone. ok is false when the repository no longer holds the snapshot.
func RestorePreview(ctx context.Context, cwd, ref string) (preview protocol.RewindPreview, ok bool, err error) {
	if !objectExists(ctx, cwd, ref) {
		return protocol.RewindPreview{}, false, nil
	}
	tree, err := snapshotTree(ctx, cwd, true)
	if err != nil {
		return protocol.RewindPreview{}, true, err
	}
	diff := func(format string) (string, error) {
		// Submodules are left out, since git restore does not write into them.
		return runGit(ctx, cwd, "--no-optional-locks", "diff", format, "-z", "--no-renames", "--relative", "--ignore-submodules=all", tree, ref, "--", ".")
	}
	status, err := diff("--name-status")
	if err != nil {
		return protocol.RewindPreview{}, true, err
	}
	numstat, err := diff("--numstat")
	if err != nil {
		return protocol.RewindPreview{}, true, err
	}
	lines := parseNumstatZ(numstat)
	fields := strings.Split(status, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i] == "D" {
			preview.Kept++
			continue
		}
		preview.FileCount++
		if len(preview.Files) == protocol.RewindPreviewFiles {
			continue
		}
		st := lines[fields[i+1]]
		preview.Files = append(preview.Files, protocol.RewindFile{Path: fields[i+1], Additions: st.add, Deletions: st.del, Binary: st.binary, Restored: fields[i] == "A"})
	}
	return preview, true, nil
}

// PinRef points ref at an existing commit, such as a forked session's copy of another session's checkpoint, so git gc keeps the commit while ref exists.
func PinRef(ctx context.Context, cwd, ref, sha string) error {
	_, err := runGit(ctx, cwd, "update-ref", ref, sha)
	return err
}

// DeleteRefs removes every ref under prefix, such as a session's pinned checkpoints.
func DeleteRefs(ctx context.Context, cwd, prefix string) error {
	out, err := runGit(ctx, cwd, "for-each-ref", "--format=%(refname)", prefix)
	if err != nil {
		return err
	}
	var refs []string
	for _, ref := range strings.Split(strings.TrimSpace(out), "\n") {
		if ref = strings.TrimSpace(ref); ref != "" {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	if len(refs) == 1 {
		_, err := runGit(ctx, cwd, "update-ref", "-d", refs[0])
		return err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, gitTimeout)
		defer cancel()
	}
	var stdin strings.Builder
	for _, ref := range refs {
		stdin.WriteString("delete ")
		stdin.WriteString(ref)
		stdin.WriteByte('\x00')
		stdin.WriteByte('\x00')
	}
	cmd := exec.CommandContext(ctx, "git", "update-ref", "-z", "--stdin")
	cmd.Dir = cwd
	cmd.Env = gitEnv()
	cmd.Stdin = strings.NewReader(stdin.String())
	cmd.WaitDelay = gitGrace
	stopWithChildren(cmd)
	if out, err := cmd.CombinedOutput(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("git update-ref -z --stdin: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// objectExists reports whether the repository still holds the commit or tree id names.
func objectExists(ctx context.Context, cwd, id string) bool {
	_, err := runGit(ctx, cwd, "cat-file", "-e", id+"^{tree}")
	return err == nil
}

// TurnDiffStat counts the lines and files that changed between two commits or trees.
func TurnDiffStat(ctx context.Context, cwd, from, to string) (protocol.TurnDiffStat, error) {
	out, err := runGit(ctx, cwd, "--no-optional-locks", "diff", "--numstat", "-z", "-M", from, to)
	if err != nil {
		return protocol.TurnDiffStat{}, err
	}
	var st protocol.TurnDiffStat
	for path, e := range parseNumstatZ(out) {
		if path == "" {
			continue
		}
		st.Files++
		st.Additions += e.add
		st.Deletions += e.del
	}
	return st, nil
}

// TurnDiffNames lists the paths that changed between two commits or trees, relative to the repository root; a renamed file is listed under its new path.
func TurnDiffNames(ctx context.Context, cwd, from, to string) ([]string, error) {
	out, err := runGit(ctx, cwd, "--no-optional-locks", "diff", "--name-only", "-z", "-M", from, to)
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range strings.SplitSeq(out, "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// turnDiff compares a turn's start checkpoint with its end checkpoint, or with the working tree right now while the turn runs (toRef empty). A checkpoint git no longer holds fails with CHECKPOINT_MISSING in resp.Error.
func (s *Service) turnDiff(ctx context.Context, cwd string, opts DiffOptions, budget *diffBudget) ([]protocol.CheckoutDiffFile, *protocol.CheckoutError, error) {
	from, to := strings.TrimSpace(opts.FromRef), strings.TrimSpace(opts.ToRef)
	if from == "" {
		return nil, &protocol.CheckoutError{Code: protocol.CheckoutErrCheckpointMissing, Message: "turn has no start checkpoint"}, nil
	}
	// The refs come from the client and end up as git arguments, so one that git would read as an option is rejected.
	if strings.HasPrefix(from, "-") || strings.HasPrefix(to, "-") {
		return nil, nil, errors.New("invalid turn checkpoint")
	}
	for _, id := range []string{from, to} {
		if id != "" && !objectExists(ctx, cwd, id) {
			return nil, &protocol.CheckoutError{Code: protocol.CheckoutErrCheckpointMissing, Message: "checkpoint " + shortID(id) + " is no longer in the repository"}, nil
		}
	}
	if to == "" {
		tree, err := snapshotTree(ctx, cwd, true)
		if err != nil {
			return nil, nil, err
		}
		to = tree
	}
	files, err := s.trackedDiff(ctx, cwd, diffSpec{args: []string{"diff", from, to}, oldRef: from, newRef: to, paths: opts.Paths, loadGenerated: opts.LoadGenerated}, opts.IgnoreWhitespace, budget)
	return files, nil, err
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// ArchiveCheckpoint exports the immutable, reviewed tree even if later work has changed the checkout.
func ArchiveCheckpoint(ctx context.Context, cwd, commit, tree, dest string) error {
	actual, err := runGit(ctx, cwd, "rev-parse", "--verify", "--end-of-options", commit+"^{tree}")
	if err != nil {
		return err
	}
	if tree == "" || strings.TrimSpace(actual) != tree {
		return errors.New("release checkpoint does not match the reviewed tree")
	}
	_, err = runGit(ctx, cwd, "archive", "--format=zip", "--output="+dest, commit)
	return err
}

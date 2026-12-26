//go:build !js

package git

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Session moves carry a checkout's code to another host as three parts, following T3 Code's HandoffGit.ts: a bundle of the commits origin lacks, a binary diff of the tracked changes against HEAD and a tar of the untracked files that are not ignored. Ignored files such as .env stay behind, except the attachments the session was sent, which its conversation refers to.

// lfsPointerPatterns match the lines every Git LFS pointer file has (T3 Code HandoffGit.ts requirePortableTree).
var lfsPointerPatterns = []string{
	"^version https://(git-lfs[.]github[.]com|hawser[.]github[.]com)/spec/v1$",
	"^oid sha256:[0-9a-f]{64}$",
	"^size [0-9]+$",
}

// MoveSnapshot is the code part of a session move: its git state, the parts written to the package directory, and what it carries.
type MoveSnapshot struct {
	Git   protocol.SessionMoveGit
	Parts []protocol.SessionMovePart
	// Commits counts the commits origin lacks; Files counts the changed tracked files and the untracked files; Bytes is the size of the parts.
	Commits  int
	Files    int
	Bytes    int64
	Skipped  []protocol.SessionMoveSkipped
	Blockers []protocol.SessionMoveBlocker
}

// MoveSnapshotOptions bounds a move snapshot. Dir receives the parts and must exist. Have lists commits the receiver already has, which the bundle leaves out with their history; commits unknown here are ignored.
type MoveSnapshotOptions struct {
	Dir      string
	MaxBytes int64
	MaxFiles int
	Have     []string
}

// BuildMoveSnapshot packs the checkout containing cwd for a session move. A checkout that cannot move (no repository, no origin, LFS files, submodules, unresolved conflicts, over the size or file caps) is reported through Blockers with no parts written; errors are failures to read the checkout.
func (s *Service) BuildMoveSnapshot(ctx context.Context, cwd string, opts MoveSnapshotOptions) (MoveSnapshot, error) {
	var snap MoveSnapshot
	block := func(code, detail string) (MoveSnapshot, error) {
		snap.Blockers = append(snap.Blockers, protocol.SessionMoveBlocker{Code: code, Detail: detail})
		return snap, nil
	}
	topOut, err := runGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return block(protocol.SessionMoveBlockNotRepo, cwd)
	}
	top := strings.TrimSpace(topOut)
	head, err := runGit(ctx, top, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return block(protocol.SessionMoveBlockNotRepo, "the repository has no commits")
	}
	snap.Git.HeadSHA = strings.TrimSpace(head)
	snap.Git.RemoteURL = s.RemoteURL(ctx, top)
	if snap.Git.RemoteURL == "" {
		return block(protocol.SessionMoveBlockNoRemote, "the repository has no origin remote")
	}
	snap.Git.Branch = currentBranch(ctx, top)
	if prefix, err := runGit(ctx, cwd, "rev-parse", "--show-prefix"); err == nil {
		snap.Git.Subdir = strings.TrimSuffix(strings.TrimSpace(prefix), "/")
	}
	snap.Git.RepoPath = filepath.Base(top)
	if home, err := os.UserHomeDir(); err == nil {
		// The toplevel git reports has its symlinks resolved (/private/var on macOS), so the home must be too.
		if real, err := filepath.EvalSymlinks(home); err == nil {
			home = real
		}
		if rel, err := filepath.Rel(home, top); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			snap.Git.RepoPath = filepath.ToSlash(rel)
		}
	}

	if stage, err := runGit(ctx, top, "ls-files", "--stage"); err != nil {
		return snap, err
	} else if hasGitlink(stage) {
		return block(protocol.SessionMoveBlockSubmodules, "")
	}
	lfsArgs := []string{"grep", "--quiet", "--all-match", "--extended-regexp"}
	for _, p := range lfsPointerPatterns {
		lfsArgs = append(lfsArgs, "-e", p)
	}
	if _, err := runGit(ctx, top, append(lfsArgs, "HEAD", "--")...); err == nil {
		return block(protocol.SessionMoveBlockLFS, "")
	} else if !isExitCode(err, 1) {
		return snap, err
	}
	if out, err := runGit(ctx, top, "ls-files", "--unmerged"); err != nil {
		return snap, err
	} else if strings.TrimSpace(out) != "" {
		return block(protocol.SessionMoveBlockConflicts, "")
	}

	untracked, err := runGit(ctx, top, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return snap, err
	}
	untrackedPaths := nulPaths(untracked)
	uploads, err := runGit(ctx, cwd, "ls-files", "--others", "--full-name", "-z", "--", protocol.AttachmentUploadDir)
	if err != nil {
		return snap, err
	}
	for _, p := range nulPaths(uploads) {
		if !slices.Contains(untrackedPaths, p) {
			untrackedPaths = append(untrackedPaths, p)
		}
	}
	changed, err := runGit(ctx, top, "diff", "--name-only", "-z", "HEAD")
	if err != nil {
		return snap, err
	}
	snap.Files = len(nulPaths(changed)) + len(untrackedPaths)
	if snap.Files > opts.MaxFiles {
		return block(protocol.SessionMoveBlockTooManyFiles, fmt.Sprintf("%d files, limit %d", snap.Files, opts.MaxFiles))
	}
	exclude := []string{"--not", "--remotes=origin"}
	for _, h := range opts.Have {
		if h != "" && s.hasCommit(ctx, top, h) {
			exclude = append(exclude, h)
		}
	}
	count, err := runGit(ctx, top, append([]string{"rev-list", "--count", "HEAD"}, exclude...)...)
	if err != nil {
		return snap, err
	}
	snap.Commits, _ = strconv.Atoi(strings.TrimSpace(count))

	patch, err := runGit(ctx, top, "diff", "--binary", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", "HEAD")
	if err != nil {
		return snap, err
	}
	var entries []untrackedEntry
	var untrackedBytes int64
	for _, p := range untrackedPaths {
		full := filepath.Join(top, filepath.FromSlash(p))
		info, err := os.Lstat(full)
		if err != nil {
			return snap, err
		}
		switch {
		case s.ownFile(top, full):
			snap.Skipped = appendSkipped(snap.Skipped, p, errOwnFile.Error())
			continue
		case info.Mode().IsRegular():
			untrackedBytes += info.Size()
		case info.Mode()&fs.ModeSymlink != 0:
		default:
			snap.Skipped = appendSkipped(snap.Skipped, p, "not a regular file")
			continue
		}
		entries = append(entries, untrackedEntry{path: p, info: info})
	}

	if snap.Commits > 0 {
		bundle := filepath.Join(opts.Dir, protocol.SessionMovePartBundle)
		if _, err := runGit(ctx, top, append([]string{"bundle", "create", bundle, "HEAD"}, exclude...)...); err != nil {
			return snap, err
		}
		part, err := filePart(bundle)
		if err != nil {
			return snap, err
		}
		snap.Parts = append(snap.Parts, part)
	}
	// Tar headers add about a block per entry on top of the file sizes.
	snap.Bytes = partsBytes(snap.Parts) + int64(len(patch)) + untrackedBytes + int64(len(entries))*1024
	if snap.Bytes > opts.MaxBytes {
		removeParts(opts.Dir, snap.Parts)
		snap.Parts = nil
		return block(protocol.SessionMoveBlockTooLarge, fmt.Sprintf("%d bytes, limit %d", snap.Bytes, opts.MaxBytes))
	}
	if patch != "" {
		part, err := writePart(filepath.Join(opts.Dir, protocol.SessionMovePartPatch), []byte(patch))
		if err != nil {
			return snap, err
		}
		snap.Parts = append(snap.Parts, part)
	}
	if len(entries) > 0 {
		part, err := writeUntrackedTar(filepath.Join(opts.Dir, protocol.SessionMovePartUntracked), top, entries)
		if err != nil {
			return snap, err
		}
		snap.Parts = append(snap.Parts, part)
	}
	snap.Bytes = partsBytes(snap.Parts)
	return snap, nil
}

type untrackedEntry struct {
	path string
	info fs.FileInfo
}

func hasGitlink(stage string) bool {
	for _, line := range strings.Split(stage, "\n") {
		if strings.HasPrefix(line, "160000 ") {
			return true
		}
	}
	return false
}

func isExitCode(err error, code int) bool {
	var exitErr interface{ ExitCode() int }
	return errors.As(err, &exitErr) && exitErr.ExitCode() == code
}

func nulPaths(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func appendSkipped(list []protocol.SessionMoveSkipped, p, reason string) []protocol.SessionMoveSkipped {
	if len(list) >= protocol.MaxSessionMoveSkipped {
		return list
	}
	return append(list, protocol.SessionMoveSkipped{Path: p, Reason: reason})
}

func partsBytes(parts []protocol.SessionMovePart) int64 {
	var n int64
	for _, p := range parts {
		n += p.Size
	}
	return n
}

func removeParts(dir string, parts []protocol.SessionMovePart) {
	for _, p := range parts {
		_ = os.Remove(filepath.Join(dir, p.Name))
	}
}

func writePart(file string, data []byte) (protocol.SessionMovePart, error) {
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return protocol.SessionMovePart{}, err
	}
	sum := sha256.Sum256(data)
	return protocol.SessionMovePart{Name: filepath.Base(file), Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}, nil
}

func filePart(file string) (protocol.SessionMovePart, error) {
	f, err := os.Open(file)
	if err != nil {
		return protocol.SessionMovePart{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return protocol.SessionMovePart{}, err
	}
	return protocol.SessionMovePart{Name: filepath.Base(file), Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// writeUntrackedTar writes the untracked entries of top to file: regular files with their mode, and symlinks with their target.
func writeUntrackedTar(file, top string, entries []untrackedEntry) (protocol.SessionMovePart, error) {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return protocol.SessionMovePart{}, err
	}
	defer f.Close()
	tw := tar.NewWriter(f)
	for _, e := range entries {
		full := filepath.Join(top, filepath.FromSlash(e.path))
		hdr := &tar.Header{Name: e.path, Mode: int64(e.info.Mode().Perm()), ModTime: e.info.ModTime()}
		if e.info.Mode()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(full)
			if err != nil {
				return protocol.SessionMovePart{}, err
			}
			hdr.Typeflag, hdr.Linkname = tar.TypeSymlink, filepath.ToSlash(target)
			if err := tw.WriteHeader(hdr); err != nil {
				return protocol.SessionMovePart{}, err
			}
			continue
		}
		hdr.Typeflag, hdr.Size = tar.TypeReg, e.info.Size()
		if err := tw.WriteHeader(hdr); err != nil {
			return protocol.SessionMovePart{}, err
		}
		src, err := os.Open(full)
		if err != nil {
			return protocol.SessionMovePart{}, err
		}
		_, err = io.CopyN(tw, src, e.info.Size())
		src.Close()
		if err != nil {
			return protocol.SessionMovePart{}, fmt.Errorf("%s changed while it was packed: %w", e.path, err)
		}
	}
	if err := tw.Close(); err != nil {
		return protocol.SessionMovePart{}, err
	}
	if err := f.Close(); err != nil {
		return protocol.SessionMovePart{}, err
	}
	return filePart(file)
}

// MoveRemoteName returns the name of repoRoot's remote whose URL is the same repository as remoteURL, or "" when none is.
func (s *Service) MoveRemoteName(ctx context.Context, repoRoot, remoteURL string) string {
	out, err := runGit(ctx, repoRoot, "remote")
	if err != nil {
		return ""
	}
	for _, name := range strings.Fields(out) {
		u, err := runGit(ctx, repoRoot, "remote", "get-url", name)
		if err == nil && gitremote.Same(u, remoteURL) {
			return name
		}
	}
	return ""
}

// MoveBranchState reports the tip of branch in repoRoot ("" when it does not exist) and whether a checkout has it.
func (s *Service) MoveBranchState(ctx context.Context, repoRoot, branch string) (tip string, checkedOut bool, err error) {
	if branch == "" {
		return "", false, nil
	}
	ref := "refs/heads/" + branch
	out, err := runGit(ctx, repoRoot, "rev-parse", "--verify", "--quiet", ref)
	if err != nil {
		if isExitCode(err, 1) {
			return "", false, nil
		}
		return "", false, err
	}
	list, err := runGit(ctx, repoRoot, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(list, "\n") {
		if strings.TrimSpace(line) == "branch "+ref {
			checkedOut = true
		}
	}
	return strings.TrimSpace(out), checkedOut, nil
}

// IsAncestor reports whether commit a is an ancestor of (or equal to) commit b in repo; an unknown commit is not an ancestor.
func (s *Service) IsAncestor(ctx context.Context, repo, a, b string) bool {
	if isHexOID(a) && isHexOID(b) {
		la, lb := strings.ToLower(a), strings.ToLower(b)
		if layout, ok := s.repoLayout(ctx, repo); ok {
			if val, hit := s.ancestors.get(layout.commonDir, la, lb); hit {
				return val
			}
			_, err := runGit(ctx, repo, "merge-base", "--is-ancestor", la, lb)
			val := err == nil
			if val || finalNo(layout, err) {
				s.ancestors.set(layout.commonDir, la, lb, val)
			}
			return val
		}
	}
	_, err := runGit(ctx, repo, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// ErrMoveBranchDiverged means the destination's branch has commits the moved session's HEAD lacks.
var ErrMoveBranchDiverged = errors.New("the destination branch has commits the source lacks")

// ErrMoveMissingBase means the destination lacks commits the move builds on, even after fetching origin.
var ErrMoveMissingBase = errors.New("the destination lacks commits the moved work builds on; push the branch and try again")

// PrepareMoveBranch brings the moved commits into repoRoot and points a branch at the source HEAD, returning the branch a new worktree checks out. The source branch is created, or moved forward when it is an ancestor of the source HEAD; a branch some checkout has, or a detached source, continues on fallback instead. bundle is "" when every commit is on origin.
func (s *Service) PrepareMoveBranch(ctx context.Context, repoRoot string, g protocol.SessionMoveGit, bundle, fallback string) (string, error) {
	remote, err := s.fetchMoveCommits(ctx, repoRoot, g, bundle)
	if err != nil {
		return "", err
	}

	branch := g.Branch
	if branch != "" {
		tip, checkedOut, err := s.MoveBranchState(ctx, repoRoot, branch)
		if err != nil {
			return "", err
		}
		switch {
		case checkedOut:
			branch = ""
		case tip == "":
			if _, err := runGit(ctx, repoRoot, "update-ref", "refs/heads/"+branch, g.HeadSHA, ""); err != nil {
				return "", err
			}
		case tip == g.HeadSHA:
		case !s.IsAncestor(ctx, repoRoot, tip, g.HeadSHA):
			return "", fmt.Errorf("%w: %s", ErrMoveBranchDiverged, branch)
		default:
			// Compare-and-swap: fails if the branch moved since it was read.
			if _, err := runGit(ctx, repoRoot, "update-ref", "refs/heads/"+branch, g.HeadSHA, tip); err != nil {
				return "", err
			}
		}
	}
	if branch == "" {
		unique, err := resolveUniqueLocalBranchName(ctx, repoRoot, fallback)
		if err != nil {
			return "", err
		}
		if _, err := runGit(ctx, repoRoot, "update-ref", "refs/heads/"+unique, g.HeadSHA, ""); err != nil {
			return "", err
		}
		branch = unique
	}
	if remote != "" {
		if _, err := runGit(ctx, repoRoot, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+branch); err == nil {
			if _, err := runGit(ctx, repoRoot, "branch", "--set-upstream-to="+remote+"/"+branch, branch); err != nil {
				return "", err
			}
		}
	}
	return branch, nil
}

// fetchMoveCommits brings the commits up to g.HeadSHA into repoRoot from bundle ("" when every commit is on the remote), fetching the remote with the same repository when the bundle's base or the HEAD is missing. It returns that remote's name, "" when repoRoot has none.
func (s *Service) fetchMoveCommits(ctx context.Context, repoRoot string, g protocol.SessionMoveGit, bundle string) (string, error) {
	remote := s.MoveRemoteName(ctx, repoRoot, g.RemoteURL)
	fetchRemote := func() {
		if remote != "" {
			// A failed fetch (offline) is fine while the commits are already here; the checks below report what is missing.
			_ = s.runFetch(ctx, repoRoot, remote)
		}
	}
	if bundle != "" {
		if _, err := runGit(ctx, repoRoot, "bundle", "verify", bundle); err != nil {
			fetchRemote()
			if _, err := runGit(ctx, repoRoot, "bundle", "verify", bundle); err != nil {
				return remote, ErrMoveMissingBase
			}
		}
		if _, err := runGit(ctx, repoRoot, "fetch", "--quiet", "--no-tags", bundle, "HEAD"); err != nil {
			return remote, err
		}
	} else if !s.hasCommit(ctx, repoRoot, g.HeadSHA) {
		fetchRemote()
	}
	if !s.hasCommit(ctx, repoRoot, g.HeadSHA) {
		return remote, ErrMoveMissingBase
	}
	return remote, nil
}

func (s *Service) hasCommit(ctx context.Context, repo, sha string) bool {
	_, err := runGit(ctx, repo, "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// CloneMoveRemote clones remoteURL exactly as the source's origin names it into targetDir; unlike CloneRepo it never reads the URL as a GitHub owner/name shorthand.
func (s *Service) CloneMoveRemote(ctx context.Context, remoteURL, targetDir string) error {
	if err := os.MkdirAll(filepath.Dir(targetDir), 0o755); err != nil {
		return err
	}
	parent := filepath.Dir(targetDir)
	return s.withGitHubToken(ctx, parent, func() string { return resolvedRemote(ctx, parent, remoteURL) }, func(tokenEnv []string) error {
		return errOf(runGitWith(ctx, parent, tokenEnv, "clone", "--quiet", "--", remoteURL, targetDir))
	})
}

// RefExists reports whether ref resolves in repo.
func (s *Service) RefExists(ctx context.Context, repo, ref string) bool {
	_, err := runGit(ctx, repo, "rev-parse", "--verify", "--quiet", ref)
	return err == nil
}

// ApplyMoveChanges recreates the moved working tree in worktreeDir, which is checked out at the source HEAD: the tracked changes from patchFile and the untracked files from tarFile (either may be ""). It returns the untracked entries it left out.
func (s *Service) ApplyMoveChanges(ctx context.Context, worktreeDir, patchFile, tarFile string) ([]protocol.SessionMoveSkipped, error) {
	if patchFile != "" {
		if _, err := runGit(ctx, worktreeDir, "apply", "--binary", "--whitespace=nowarn", patchFile); err != nil {
			return nil, err
		}
	}
	if tarFile == "" {
		return nil, nil
	}
	return extractUntrackedTar(worktreeDir, tarFile)
}

// extractUntrackedTar writes the entries of tarFile under root. Paths must stay inside root and never pass through a symlink; symlinks are created last, and only when their target stays inside root.
func extractUntrackedTar(root, tarFile string) ([]protocol.SessionMoveSkipped, error) {
	f, err := os.Open(tarFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	var skipped []protocol.SessionMoveSkipped
	type link struct{ path, target string }
	var links []link
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return skipped, err
		}
		name := path.Clean(hdr.Name)
		if name == "." || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, ".git/") || name == ".git" {
			skipped = appendSkipped(skipped, hdr.Name, "path outside the checkout")
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			links = append(links, link{path: name, target: hdr.Linkname})
			continue
		case tar.TypeReg:
		default:
			skipped = appendSkipped(skipped, name, "not a regular file")
			continue
		}
		dest := filepath.Join(root, filepath.FromSlash(name))
		if !insideRoot(rootReal, filepath.Dir(dest)) {
			skipped = appendSkipped(skipped, name, "path outside the checkout")
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return skipped, err
		}
		if info, err := os.Lstat(dest); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			if err := os.Remove(dest); err != nil {
				return skipped, err
			}
		}
		mode := os.FileMode(hdr.Mode).Perm() | 0o600
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			return skipped, err
		}
		_, err = io.Copy(out, tr)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return skipped, err
		}
	}
	for _, l := range links {
		dest := filepath.Join(root, filepath.FromSlash(l.path))
		target := filepath.FromSlash(l.target)
		resolved := target
		if !filepath.IsAbs(target) {
			resolved = filepath.Join(filepath.Dir(dest), target)
		}
		if filepath.IsAbs(target) || !strings.HasPrefix(filepath.Clean(resolved)+string(filepath.Separator), filepath.Clean(root)+string(filepath.Separator)) {
			skipped = appendSkipped(skipped, l.path, "symlink pointing outside the checkout")
			continue
		}
		if !insideRoot(rootReal, filepath.Dir(dest)) {
			skipped = appendSkipped(skipped, l.path, "path outside the checkout")
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return skipped, err
		}
		if err := os.Symlink(target, dest); err != nil {
			return skipped, err
		}
	}
	return skipped, nil
}

// insideRoot reports whether dir resolves to rootReal or below it, judged by its deepest existing ancestor with symlinks resolved, so creating the rest of dir cannot leave the root.
func insideRoot(rootReal, dir string) bool {
	for {
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			return real == rootReal || strings.HasPrefix(real, rootReal+string(filepath.Separator))
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

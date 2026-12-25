//go:build !js

package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// sharedLink is a worktree entry that links to the same path in the main checkout.
type sharedLink struct {
	Rel    string
	Link   string
	Target string
}

// safeRelativePath normalizes a configured shared path to a slash-separated path inside the checkout, rejecting absolute paths, drive prefixes and ".." segments (Orca getSafeRelativePath).
func safeRelativePath(raw string) (string, bool) {
	rel := strings.TrimLeft(strings.TrimSpace(raw), `/\`)
	var segments []string
	for _, seg := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == "." {
			continue
		}
		if seg == ".." {
			return "", false
		}
		segments = append(segments, seg)
	}
	if len(segments) == 0 || filepath.VolumeName(segments[0]) != "" || strings.Contains(segments[0], ":") {
		return "", false
	}
	return strings.Join(segments, "/"), true
}

// ValidSharedPath reports whether raw can name a shared directory at all; whether one is there is only known when a worktree is made.
func ValidSharedPath(raw string) bool {
	_, ok := safeRelativePath(raw)
	return ok
}

// within reports whether path is root or inside it; both must be cleaned, symlink-free paths.
func within(root, path string) bool {
	if path == root {
		return true
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// realPath resolves symlinks, falling back to the cleaned path when it cannot be resolved.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// LinkSharedDirectories links each gitignored directory of mainCheckout named in entries into worktreeDir, so a new worktree gets node_modules, .venv and caches without reinstalling (Orca worktree.sharedDirectories). An entry is linked only when it is a safe relative path, exists in the main checkout as a directory that resolves inside it, is ignored by git there, and is absent from the worktree. Failures only skip the entry, so sharing never blocks worktree creation.
func (s *Service) LinkSharedDirectories(ctx context.Context, mainCheckout, worktreeDir string, entries []string) []protocol.WorktreeSharedDirectory {
	var out []protocol.WorktreeSharedDirectory
	if len(entries) == 0 || mainCheckout == "" || worktreeDir == "" {
		return out
	}
	realMain, realWT := realPath(mainCheckout), realPath(worktreeDir)
	if realMain == realWT {
		return out
	}
	seen := map[string]bool{}
	for _, raw := range entries {
		rel, ok := safeRelativePath(raw)
		if !ok {
			if strings.TrimSpace(raw) != "" {
				out = append(out, protocol.WorktreeSharedDirectory{Path: strings.TrimSpace(raw), Reason: protocol.SharedDirSkipUnsafe})
			}
			continue
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, s.linkSharedDirectory(ctx, mainCheckout, worktreeDir, realMain, realWT, rel))
	}
	return out
}

// SharedDirectorySkipReason says why a new worktree of mainCheckout would get no link to the shared path raw, or "" when it would.
func (s *Service) SharedDirectorySkipReason(ctx context.Context, mainCheckout, raw string) string {
	rel, ok := safeRelativePath(raw)
	if !ok {
		return protocol.SharedDirSkipUnsafe
	}
	if reason := sharedSourceSkipReason(realPath(mainCheckout), filepath.Join(mainCheckout, filepath.FromSlash(rel))); reason != "" {
		return reason
	}
	ignored, err := checkIgnored(ctx, mainCheckout, rel)
	switch {
	case err != nil:
		return protocol.SharedDirSkipFailed
	case !ignored:
		return protocol.SharedDirSkipNotIgnored
	}
	return ""
}

func sharedSourceSkipReason(realMain, src string) string {
	info, err := os.Stat(src)
	if err != nil {
		return protocol.SharedDirSkipMissing
	}
	if !info.IsDir() {
		return protocol.SharedDirSkipNotDirectory
	}
	// Never link to anything a symlink in the main checkout points at outside the repository.
	if !within(realMain, realPath(src)) {
		return protocol.SharedDirSkipUnsafe
	}
	return ""
}

func (s *Service) linkSharedDirectory(ctx context.Context, mainCheckout, worktreeDir, realMain, realWT, rel string) protocol.WorktreeSharedDirectory {
	res := protocol.WorktreeSharedDirectory{Path: rel}
	src := filepath.Join(mainCheckout, filepath.FromSlash(rel))
	dst := filepath.Join(worktreeDir, filepath.FromSlash(rel))
	if res.Reason = sharedSourceSkipReason(realMain, src); res.Reason != "" {
		return res
	}
	if _, err := os.Lstat(dst); err == nil {
		if isSharedLinkTo(dst, src) {
			res.Linked = true
		} else {
			res.Reason = protocol.SharedDirSkipExists
		}
		return res
	}
	// The link's parent must be a real directory of the worktree, or the link would land wherever a linked ancestor points.
	if !parentInside(realWT, filepath.Dir(dst)) {
		res.Reason = protocol.SharedDirSkipUnsafe
		return res
	}
	ignored, err := checkIgnored(ctx, mainCheckout, rel)
	if err != nil {
		res.Reason = protocol.SharedDirSkipFailed
		return res
	}
	if !ignored {
		res.Reason = protocol.SharedDirSkipNotIgnored
		return res
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		res.Reason = protocol.SharedDirSkipFailed
		return res
	}
	if err := linkDirectory(src, dst); err != nil {
		res.Reason = protocol.SharedDirSkipFailed
		return res
	}
	// A directory-only pattern such as "node_modules/" does not match a link, which git sees as a file: exclude the link itself so it is neither untracked noise nor committed by `git add -A`.
	if ignored, err := checkIgnored(ctx, worktreeDir, rel); err == nil && !ignored {
		_ = excludeSharedLink(ctx, worktreeDir, rel)
	}
	res.Linked = true
	return res
}

// parentInside reports whether the nearest existing ancestor of dir resolves inside realWT.
func parentInside(realWT, dir string) bool {
	for {
		if _, err := os.Lstat(dir); err == nil {
			return within(realWT, realPath(dir))
		}
		next := filepath.Dir(dir)
		if next == dir {
			return false
		}
		dir = next
	}
}

// checkIgnored runs `git check-ignore` for one path: exit 0 means ignored, exit 1 not ignored, anything else is an error.
func checkIgnored(ctx context.Context, cwd, rel string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "check-ignore", "-q", "--", rel)
	cmd.Dir = cwd
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

// IsPrivateFile reports whether rel, relative to the checkout at dir, is git-ignored and tracked by no commit, the condition for honoring a personal override file such as .kaji/issue-prompt. The tracked check matches case-insensitively, because a case-insensitive filesystem checks a committed .KAJI/issue-prompt out as the same file.
func (s *Service) IsPrivateFile(ctx context.Context, dir, rel string) bool {
	if ignored, err := checkIgnored(ctx, dir, rel); err != nil || !ignored {
		return false
	}
	out, err := runGit(ctx, dir, "ls-files", "-z", "--", ":(literal,icase)"+rel)
	return err == nil && strings.Trim(out, "\x00") == ""
}

// excludeSharedLink adds the anchored link path to the repository's info/exclude, which every worktree shares. The main checkout already ignores the directory, so the entry changes nothing there.
func excludeSharedLink(ctx context.Context, worktreeDir, rel string) error {
	out, err := runGit(ctx, worktreeDir, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	path := strings.TrimSpace(out)
	if !filepath.IsAbs(path) {
		path = filepath.Join(worktreeDir, path)
	}
	line := "/" + rel
	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, l := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	var buf bytes.Buffer
	buf.Write(existing)
	if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
		buf.WriteByte('\n')
	}
	buf.WriteString(line + "\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// isSharedLinkTo reports whether link is a symlink (or Windows junction) resolving to the same directory as target.
func isSharedLinkTo(link, target string) bool {
	info, err := os.Lstat(link)
	if err != nil || !isLinkMode(info.Mode()) {
		return false
	}
	if _, err := os.Readlink(link); err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(link)
	if err != nil {
		return false
	}
	return resolved == realPath(target)
}

// sharedLinks finds the entries of worktreeDir that link to the same path in mainCheckout, wherever they are: git reports untracked and ignored entries alike once no exclude rules apply, and never descends into a link.
func (s *Service) sharedLinks(ctx context.Context, worktreeDir, mainCheckout string) ([]sharedLink, error) {
	if mainCheckout == "" || realPath(mainCheckout) == realPath(worktreeDir) {
		return nil, nil
	}
	out, err := runGit(ctx, worktreeDir, "--no-optional-locks", "ls-files", "-z", "--others", "--directory", "--no-empty-directory")
	if err != nil {
		return nil, err
	}
	var links []sharedLink
	for _, rel := range strings.Split(out, "\x00") {
		if rel == "" || strings.HasSuffix(rel, "/") {
			continue
		}
		link := filepath.Join(worktreeDir, filepath.FromSlash(rel))
		target := filepath.Join(mainCheckout, filepath.FromSlash(rel))
		if isSharedLinkTo(link, target) {
			links = append(links, sharedLink{Rel: rel, Link: link, Target: target})
		}
	}
	return links, nil
}

// unlinkSharedDirectories removes the shared directory links of a worktree before it is removed, so `git worktree remove --force` can never reach their targets in the main checkout. It returns the removed links so a failed removal can restore them.
func (s *Service) unlinkSharedDirectories(ctx context.Context, worktreeDir string) ([]sharedLink, error) {
	if _, err := os.Stat(worktreeDir); err != nil {
		return nil, nil
	}
	main, ok := s.MainRepoRoot(ctx, worktreeDir)
	if !ok {
		return nil, nil
	}
	links, err := s.sharedLinks(ctx, worktreeDir, main)
	if err != nil {
		return nil, err
	}
	var removed []sharedLink
	for _, l := range links {
		if err := os.Remove(l.Link); err != nil {
			restoreSharedLinks(removed)
			return nil, err
		}
		removed = append(removed, l)
	}
	return removed, nil
}

func restoreSharedLinks(links []sharedLink) {
	for _, l := range links {
		_ = linkDirectory(l.Target, l.Link)
	}
}

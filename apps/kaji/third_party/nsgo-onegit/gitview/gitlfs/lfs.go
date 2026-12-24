// Package gitlfs wraps Git LFS CLI operations (availability, repository
// detection, tracked patterns, file status, file locking and sync) with a
// clean Git environment, run on an injectable host or command runner.
package gitlfs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
)

// DefaultTimeout bounds Git LFS commands when ctx has no deadline.
const DefaultTimeout = 5 * time.Minute

var (
	// ErrUnavailable is returned when git-lfs is not installed or not on PATH.
	ErrUnavailable = errors.New("git-lfs is not installed")
	// ErrEmptyRepoPath is returned when a repository path argument is empty.
	ErrEmptyRepoPath = errors.New("repository path is required")
	// ErrEmptyPattern is returned when a track/untrack pattern is empty.
	ErrEmptyPattern = errors.New("LFS pattern is required")
	// ErrEmptyFilePath is returned when a file path for lock/unlock is empty.
	ErrEmptyFilePath = errors.New("file path is required")
)

// Runner executes a git CLI invocation in dir and returns stdout, stderr and
// any error. Tests inject a fake Runner so no real git-lfs binary or network
// is needed.
type Runner interface {
	Run(ctx context.Context, dir string, args ...string) (stdout, stderr []byte, err error)
}

// RunnerFunc adapts a function into a Runner.
type RunnerFunc func(ctx context.Context, dir string, args ...string) (stdout, stderr []byte, err error)

// Run invokes f.
func (f RunnerFunc) Run(ctx context.Context, dir string, args ...string) ([]byte, []byte, error) {
	return f(ctx, dir, args...)
}

// HostRunner runs git on Host, or on the local machine when Host is nil,
// without prompting for credentials or taking optional locks.
type HostRunner struct {
	Host host.Host
	// Timeout bounds commands when > 0 and ctx has no deadline.
	Timeout time.Duration
}

// Run executes git with args in dir (passing -C dir when dir is non-empty).
func (r HostRunner) Run(ctx context.Context, dir string, args ...string) ([]byte, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timeout := r.Timeout
		if timeout <= 0 {
			timeout = DefaultTimeout
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	fullArgs := make([]string, 0, len(args)+2)
	if dir != "" {
		fullArgs = append(fullArgs, "-C", dir)
	}
	fullArgs = append(fullArgs, args...)

	var stdout, stderr bytes.Buffer
	err := host.Run(ctx, r.Host, host.Command{Name: "git", Args: fullArgs,
		Env: []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}, Stdout: &stdout, Stderr: &stderr})
	return stdout.Bytes(), stderr.Bytes(), err
}

// FileStatus describes one Git LFS tracked file reported by git lfs ls-files.
type FileStatus struct {
	Path       string `json:"path"`
	OID        string `json:"oid,omitempty"`
	Size       int64  `json:"size,omitempty"`
	Downloaded bool   `json:"downloaded"`
	Status     string `json:"status,omitempty"`
}

// StatusResult lists LFS files in a repository.
type StatusResult struct {
	Files []FileStatus `json:"files"`
}

// Lock describes an active Git LFS file lock.
type Lock struct {
	ID       string    `json:"id"`
	Path     string    `json:"path"`
	Owner    string    `json:"owner"`
	LockedAt time.Time `json:"lockedAt,omitempty"`
}

// Client executes Git LFS operations on Host, or on the local machine when
// Host is nil. Runner, when set, runs its git commands instead.
type Client struct {
	Runner Runner
	Host   host.Host
}

func (c Client) runner() Runner {
	if c.Runner != nil {
		return c.Runner
	}
	return HostRunner{Host: c.Host}
}

// Available reports whether git-lfs is installed and returns its version line.
func Available(ctx context.Context) (string, bool) {
	return (Client{}).Available(ctx)
}

// Available reports whether git-lfs is installed and returns its version line.
func (c Client) Available(ctx context.Context) (string, bool) {
	stdout, _, err := c.runner().Run(ctx, "", "lfs", "version")
	if err != nil {
		return "", false
	}
	line := strings.TrimSpace(firstLine(string(stdout)))
	if line == "" || !strings.Contains(strings.ToLower(line), "git-lfs") {
		return "", false
	}
	return line, true
}

// RepoUsesLFS reports whether repoPath on the local machine appears to use
// Git LFS, as Client.RepoUsesLFS does.
func RepoUsesLFS(repoPath string) bool {
	return (Client{}).RepoUsesLFS(context.Background(), repoPath)
}

// RepoUsesLFS reports whether repoPath appears to use Git LFS by inspecting
// its .gitattributes files and .git/lfs directory on the host (supporting
// both normal checkouts and linked Git worktrees). It runs no commands and
// performs no network I/O.
func (c Client) RepoUsesLFS(ctx context.Context, repoPath string) bool {
	repoPath = strings.TrimSpace(repoPath)
	if repoPath == "" {
		return false
	}
	f := files{ctx: ctx, h: host.Or(c.Host)}
	f.os = f.h.OS()
	if f.hasLFSFilter(f.join(repoPath, ".gitattributes")) {
		return true
	}
	gitDir, commonDir := f.resolveGitDirs(repoPath)
	if gitDir != "" {
		if f.hasLFSFilter(f.join(gitDir, "info", "attributes")) {
			return true
		}
		if f.dirExists(f.join(gitDir, "lfs")) {
			return true
		}
	}
	if commonDir != "" && commonDir != gitDir {
		if f.hasLFSFilter(f.join(commonDir, "info", "attributes")) {
			return true
		}
		if f.dirExists(f.join(commonDir, "lfs")) {
			return true
		}
	}
	return false
}

// TrackedPatterns lists patterns tracked by Git LFS in repoPath.
func TrackedPatterns(ctx context.Context, repoPath string) ([]string, error) {
	return (Client{}).TrackedPatterns(ctx, repoPath)
}

// TrackedPatterns lists patterns tracked by Git LFS in repoPath.
func (c Client) TrackedPatterns(ctx context.Context, repoPath string) ([]string, error) {
	if strings.TrimSpace(repoPath) == "" {
		return nil, ErrEmptyRepoPath
	}
	stdout, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "track")
	if err != nil {
		return nil, formatLFSError("lfs track", stderr, err)
	}
	return ParseTrackedPatterns(stdout), nil
}

// Track configures Git LFS to track pattern in repoPath.
func Track(ctx context.Context, repoPath, pattern string) error {
	return (Client{}).Track(ctx, repoPath, pattern)
}

// Track configures Git LFS to track pattern in repoPath.
func (c Client) Track(ctx context.Context, repoPath, pattern string) error {
	if strings.TrimSpace(repoPath) == "" {
		return ErrEmptyRepoPath
	}
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return ErrEmptyPattern
	}
	_, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "track", "--", pattern)
	if err != nil {
		return formatLFSError("lfs track", stderr, err)
	}
	return nil
}

// Untrack stops Git LFS from tracking pattern in repoPath.
func Untrack(ctx context.Context, repoPath, pattern string) error {
	return (Client{}).Untrack(ctx, repoPath, pattern)
}

// Untrack stops Git LFS from tracking pattern in repoPath.
func (c Client) Untrack(ctx context.Context, repoPath, pattern string) error {
	if strings.TrimSpace(repoPath) == "" {
		return ErrEmptyRepoPath
	}
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return ErrEmptyPattern
	}
	_, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "untrack", "--", pattern)
	if err != nil {
		return formatLFSError("lfs untrack", stderr, err)
	}
	return nil
}

// Status returns the LFS-tracked files in repoPath with their OID, size and
// downloaded/pointer state (from `git lfs ls-files -l -s`).
func Status(ctx context.Context, repoPath string) (StatusResult, error) {
	return (Client{}).Status(ctx, repoPath)
}

// Status returns the LFS-tracked files in repoPath with their OID, size and
// downloaded/pointer state (from `git lfs ls-files -l -s`).
func (c Client) Status(ctx context.Context, repoPath string) (StatusResult, error) {
	if strings.TrimSpace(repoPath) == "" {
		return StatusResult{}, ErrEmptyRepoPath
	}
	stdout, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "ls-files", "-l", "-s")
	if err != nil {
		return StatusResult{}, formatLFSError("lfs ls-files", stderr, err)
	}
	return StatusResult{Files: ParseLSFiles(stdout)}, nil
}

// WorkingStatus runs `git lfs status --json` and returns a map of repository
// paths to their pending LFS working-tree status.
func WorkingStatus(ctx context.Context, repoPath string) (map[string]string, error) {
	return (Client{}).WorkingStatus(ctx, repoPath)
}

// WorkingStatus runs `git lfs status --json` and returns a map of repository
// paths to their pending LFS working-tree status.
func (c Client) WorkingStatus(ctx context.Context, repoPath string) (map[string]string, error) {
	if strings.TrimSpace(repoPath) == "" {
		return nil, ErrEmptyRepoPath
	}
	stdout, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "status", "--json")
	if err != nil {
		return nil, formatLFSError("lfs status", stderr, err)
	}
	return ParseStatusJSON(stdout)
}

// Locks returns active Git LFS locks in repoPath.
func Locks(ctx context.Context, repoPath string) ([]Lock, error) {
	return (Client{}).Locks(ctx, repoPath)
}

// Locks returns active Git LFS locks in repoPath.
func (c Client) Locks(ctx context.Context, repoPath string) ([]Lock, error) {
	if strings.TrimSpace(repoPath) == "" {
		return nil, ErrEmptyRepoPath
	}
	stdout, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "locks", "--json")
	if err != nil {
		return nil, formatLFSError("lfs locks", stderr, err)
	}
	return ParseLocksJSON(stdout)
}

// LockFile locks relPath on the Git LFS server for repoPath.
func LockFile(ctx context.Context, repoPath, relPath string) error {
	return (Client{}).LockFile(ctx, repoPath, relPath)
}

// LockFile locks relPath on the Git LFS server for repoPath.
func (c Client) LockFile(ctx context.Context, repoPath, relPath string) error {
	if strings.TrimSpace(repoPath) == "" {
		return ErrEmptyRepoPath
	}
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return ErrEmptyFilePath
	}
	_, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "lock", "--", relPath)
	if err != nil {
		return formatLFSError("lfs lock", stderr, err)
	}
	return nil
}

// UnlockFile unlocks relPath on the Git LFS server for repoPath. When force is
// true, --force is passed to override another user's lock or local changes.
func UnlockFile(ctx context.Context, repoPath, relPath string, force bool) error {
	return (Client{}).UnlockFile(ctx, repoPath, relPath, force)
}

// UnlockFile unlocks relPath on the Git LFS server for repoPath.
func (c Client) UnlockFile(ctx context.Context, repoPath, relPath string, force bool) error {
	if strings.TrimSpace(repoPath) == "" {
		return ErrEmptyRepoPath
	}
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return ErrEmptyFilePath
	}
	args := []string{"lfs", "unlock"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--", relPath)
	_, stderr, err := c.runner().Run(ctx, repoPath, args...)
	if err != nil {
		return formatLFSError("lfs unlock", stderr, err)
	}
	return nil
}

// Pull downloads LFS objects for the current checkout and updates pointers.
func Pull(ctx context.Context, repoPath string) error {
	return (Client{}).Pull(ctx, repoPath)
}

// Pull downloads LFS objects for the current checkout and updates pointers.
func (c Client) Pull(ctx context.Context, repoPath string) error {
	if strings.TrimSpace(repoPath) == "" {
		return ErrEmptyRepoPath
	}
	_, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "pull")
	if err != nil {
		return formatLFSError("lfs pull", stderr, err)
	}
	return nil
}

// Fetch downloads LFS objects for the current ref without modifying the
// working tree.
func Fetch(ctx context.Context, repoPath string) error {
	return (Client{}).Fetch(ctx, repoPath)
}

// Fetch downloads LFS objects for the current ref without modifying the
// working tree.
func (c Client) Fetch(ctx context.Context, repoPath string) error {
	if strings.TrimSpace(repoPath) == "" {
		return ErrEmptyRepoPath
	}
	_, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "fetch")
	if err != nil {
		return formatLFSError("lfs fetch", stderr, err)
	}
	return nil
}

// Prune deletes old and unreferenced local LFS objects.
func Prune(ctx context.Context, repoPath string) error {
	return (Client{}).Prune(ctx, repoPath)
}

// Prune deletes old and unreferenced local LFS objects.
func (c Client) Prune(ctx context.Context, repoPath string) error {
	if strings.TrimSpace(repoPath) == "" {
		return ErrEmptyRepoPath
	}
	_, stderr, err := c.runner().Run(ctx, repoPath, "lfs", "prune")
	if err != nil {
		return formatLFSError("lfs prune", stderr, err)
	}
	return nil
}

// ParseTrackedPatterns extracts tracked patterns from `git lfs track` output.
func ParseTrackedPatterns(data []byte) []string {
	var patterns []string
	inExcluded := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "listing tracked patterns") {
			inExcluded = false
			continue
		}
		if strings.HasPrefix(lower, "listing excluded patterns") {
			inExcluded = true
			continue
		}
		if inExcluded {
			continue
		}
		// Pattern lines are formatted as: "    *.psd (.gitattributes)"
		if idx := strings.LastIndex(trimmed, " ("); idx > 0 && strings.HasSuffix(trimmed, ")") {
			pat := strings.TrimSpace(trimmed[:idx])
			if pat != "" {
				patterns = append(patterns, pat)
			}
		}
	}
	return patterns
}

// ParseLSFiles parses output from `git lfs ls-files -l` or `git lfs ls-files -l -s`.
func ParseLSFiles(data []byte) []FileStatus {
	var files []FileStatus
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		// Format: "<oid> <*|-> <path> [(<size>)]"
		oidEnd := strings.IndexByte(line, ' ')
		if oidEnd <= 0 || oidEnd+3 > len(line) {
			continue
		}
		oid := line[:oidEnd]
		rest := strings.TrimLeft(line[oidEnd+1:], " ")
		if len(rest) < 3 {
			continue
		}
		marker := rest[0]
		if (marker != '*' && marker != '-') || rest[1] != ' ' {
			continue
		}
		pathAndSize := strings.TrimSpace(rest[2:])
		var size int64
		if idx := strings.LastIndex(pathAndSize, " ("); idx > 0 && strings.HasSuffix(pathAndSize, ")") {
			sizeText := pathAndSize[idx+2 : len(pathAndSize)-1]
			if parsed, ok := parseHumanSize(sizeText); ok {
				size = parsed
				pathAndSize = strings.TrimSpace(pathAndSize[:idx])
			}
		}
		if pathAndSize == "" {
			continue
		}
		files = append(files, FileStatus{
			Path:       pathAndSize,
			OID:        oid,
			Size:       size,
			Downloaded: marker == '*',
		})
	}
	return files
}

// ParseStatusJSON parses the JSON output of `git lfs status --json`.
func ParseStatusJSON(data []byte) (map[string]string, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var payload struct {
		Files map[string]struct {
			Status string `json:"status"`
		} `json:"files"`
	}
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return nil, fmt.Errorf("parse git lfs status json: %w", err)
	}
	if len(payload.Files) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(payload.Files))
	for path, info := range payload.Files {
		out[path] = info.Status
	}
	return out, nil
}

// ParseLocksJSON parses the JSON output of `git lfs locks --json` (both flat
// arrays and verify-style {ours, theirs} objects).
func ParseLocksJSON(data []byte) ([]Lock, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}

	type rawLock struct {
		ID    string `json:"id"`
		Path  string `json:"path"`
		Owner *struct {
			Name string `json:"name"`
		} `json:"owner"`
		LockedAt string `json:"locked_at"`
	}
	convert := func(items []rawLock) []Lock {
		if len(items) == 0 {
			return nil
		}
		out := make([]Lock, 0, len(items))
		for _, item := range items {
			var owner string
			if item.Owner != nil {
				owner = item.Owner.Name
			}
			var lockedAt time.Time
			if item.LockedAt != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, item.LockedAt); err == nil {
					lockedAt = parsed
				}
			}
			out = append(out, Lock{
				ID:       item.ID,
				Path:     item.Path,
				Owner:    owner,
				LockedAt: lockedAt,
			})
		}
		return out
	}

	if trimmed[0] == '[' {
		var items []rawLock
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("parse git lfs locks json: %w", err)
		}
		return convert(items), nil
	}

	var verified struct {
		Ours   []rawLock `json:"ours"`
		Theirs []rawLock `json:"theirs"`
	}
	if err := json.Unmarshal(trimmed, &verified); err != nil {
		return nil, fmt.Errorf("parse git lfs locks json: %w", err)
	}
	all := make([]rawLock, 0, len(verified.Ours)+len(verified.Theirs))
	all = append(all, verified.Ours...)
	all = append(all, verified.Theirs...)
	return convert(all), nil
}

func parseHumanSize(s string) (int64, bool) {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) != 2 {
		return 0, false
	}
	val, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || val < 0 || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, false
	}
	var mult float64
	switch strings.ToUpper(fields[1]) {
	case "B":
		mult = 1
	case "KB":
		mult = 1000
	case "KIB":
		mult = 1024
	case "MB":
		mult = 1000 * 1000
	case "MIB":
		mult = 1024 * 1024
	case "GB":
		mult = 1000 * 1000 * 1000
	case "GIB":
		mult = 1024 * 1024 * 1024
	case "TB":
		mult = 1000 * 1000 * 1000 * 1000
	case "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0, false
	}
	return int64(math.Round(val * mult)), true
}

func formatLFSError(op string, stderr []byte, err error) error {
	msg := strings.TrimSpace(string(stderr))
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "is not a git command") || strings.Contains(lower, "cannot run git-lfs") {
		return fmt.Errorf("%w: %s", ErrUnavailable, msg)
	}
	if msg != "" {
		return fmt.Errorf("%s: %s", op, msg)
	}
	return fmt.Errorf("%s: %w", op, err)
}

func firstLine(s string) string {
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		return s[:idx]
	}
	return s
}

// files reads a host's files.
type files struct {
	ctx context.Context
	h   host.Host
	os  string
}

func (f files) join(elem ...string) string { return host.Join(f.os, elem...) }

func (f files) hasLFSFilter(path string) bool {
	data, err := f.h.ReadFile(f.ctx, path)
	if err != nil {
		return false
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		// First field is the file pattern; remaining fields are attributes.
		for _, attr := range fields[1:] {
			if attr == "filter=lfs" {
				return true
			}
		}
	}
	return false
}

func (f files) resolveGitDirs(repoPath string) (gitDir, commonDir string) {
	dotGit := f.join(repoPath, ".git")
	info, err := f.h.Stat(f.ctx, dotGit)
	if err != nil {
		return "", ""
	}
	if info.IsDir() {
		return dotGit, dotGit
	}
	// Linked worktrees store a "gitdir: <path>" file at .git.
	data, err := f.h.ReadFile(f.ctx, dotGit)
	if err != nil {
		return "", ""
	}
	line := strings.TrimSpace(firstLine(string(data)))
	rawDir, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return "", ""
	}
	gitDir = strings.TrimSpace(rawDir)
	if !host.IsAbs(f.os, gitDir) {
		gitDir = f.join(repoPath, gitDir)
	}
	gitDir = host.Clean(f.os, gitDir)
	commonDir = gitDir
	if rawCommon, err := f.h.ReadFile(f.ctx, f.join(gitDir, "commondir")); err == nil {
		cd := strings.TrimSpace(firstLine(string(rawCommon)))
		if cd != "" {
			if !host.IsAbs(f.os, cd) {
				cd = f.join(gitDir, cd)
			}
			commonDir = host.Clean(f.os, cd)
		}
	}
	return gitDir, commonDir
}

func (f files) dirExists(path string) bool {
	info, err := f.h.Stat(f.ctx, path)
	return err == nil && info.IsDir()
}

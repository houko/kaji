//go:build !js

package git

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RegenerableDirNames are dependency, build and cache directories a fresh checkout regenerates, so losing them with a worktree loses no work (Orca REGENERABLE_DIRECTORY_NAMES). Workspace cleanup reuses the list.
var RegenerableDirNames = []string{
	"node_modules", "bower_components", ".pnpm-store", ".yarn",
	"dist", "build", "out", ".next", ".nuxt", ".svelte-kit", ".angular", ".expo", ".output", ".vite", ".turbo", ".parcel-cache", ".cache",
	"target", ".gradle", ".dart_tool", "Pods", "vendor", "_build", ".terraform", "DerivedData", ".build",
	".venv", "venv", "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".tox", "coverage", ".nyc_output",
}

var regenerableDirSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(RegenerableDirNames))
	for _, n := range RegenerableDirNames {
		m[n] = struct{}{}
	}
	return m
}()

// IsRegenerableDirName reports whether a directory name is in RegenerableDirNames.
func IsRegenerableDirName(name string) bool {
	_, ok := regenerableDirSet[name]
	return ok
}

var (
	disposableFileNameSet  = map[string]struct{}{".DS_Store": {}, "Thumbs.db": {}, "desktop.ini": {}, ".eslintcache": {}}
	disposableFileSuffixes = []string{".pyc", ".pyo", ".tsbuildinfo", ".log"}
	envFileRe              = regexp.MustCompile(`(^|/)\.env[^/]*/?$`)
)

// atRiskBudget bounds one at-risk scan: the deadline covers the git listing and the comparisons, the rest cap listed paths, visited entries and compared bytes (Orca's 8 s, 5,000 paths, 1,000 entries, 32 MB).
type atRiskBudget struct {
	Deadline     time.Duration
	MaxPaths     int
	MaxEntries   int
	MaxBytes     int64
	MaxFileBytes int64
}

var defaultAtRiskBudget = atRiskBudget{
	Deadline:     8 * time.Second,
	MaxPaths:     5000,
	MaxEntries:   1000,
	MaxBytes:     32 << 20,
	MaxFileBytes: 4 << 20,
}

// maxReturnedAtRiskPaths caps AtRiskLocalFiles.Unsaved; Total keeps the full count.
const maxReturnedAtRiskPaths = 200

type verdict int

const (
	verdictSaved verdict = iota
	verdictUnsaved
	verdictUnknown
)

type atRiskScan struct {
	ctx        context.Context
	budget     atRiskBudget
	entries    int
	bytes      int64
	realWT     string
	mainExists bool
	// own reports a file of the daemon's own home, which must not be opened.
	own func(path string) bool
}

// AtRiskLocalFiles lists the gitignored files of worktreeDir that `git worktree remove` would delete and that mainCheckout has no identical copy of (Orca readWorktreeAtRiskLocalFiles). Regenerable output, disposable files, attachments and links (shared directories included) never count, but a repository with work of its own does wherever it is; the rest is compared by size, then by content hash. A deadline or budget that cuts the scan short sets Unknown rather than calling the rest safe.
func (s *Service) AtRiskLocalFiles(ctx context.Context, worktreeDir, mainCheckout string) protocol.AtRiskLocalFiles {
	return s.atRiskLocalFiles(ctx, worktreeDir, mainCheckout, defaultAtRiskBudget)
}

func (s *Service) atRiskLocalFiles(ctx context.Context, worktreeDir, mainCheckout string, budget atRiskBudget) protocol.AtRiskLocalFiles {
	ctx, cancel := context.WithTimeout(ctx, budget.Deadline)
	defer cancel()
	paths, complete := listIgnoredPaths(ctx, worktreeDir, budget.MaxPaths)
	scan := &atRiskScan{ctx: ctx, budget: budget, realWT: realPath(worktreeDir)}
	realMain := realPath(mainCheckout)
	scan.own = func(path string) bool {
		return s.ownFile(worktreeDir, path) || (mainCheckout != "" && s.ownFile(realMain, path))
	}
	if mainCheckout != "" {
		_, err := os.Stat(mainCheckout)
		scan.mainExists = err == nil
	}
	var unsaved []string
	for _, rel := range paths {
		if !scan.hasBudget() {
			complete = false
			break
		}
		switch scan.entry(filepath.Join(worktreeDir, filepath.FromSlash(strings.TrimSuffix(rel, "/"))), filepath.Join(mainCheckout, filepath.FromSlash(strings.TrimSuffix(rel, "/")))) {
		case verdictUnsaved:
			unsaved = append(unsaved, rel)
		case verdictUnknown:
			complete = false
		}
	}
	nested := s.NestedRepositories(ctx, worktreeDir)
	for _, rel := range slices.Concat(nested.Unsaved, nested.Unreadable) {
		if !slices.ContainsFunc(unsaved, func(p string) bool { return strings.HasPrefix(rel+"/", p) }) {
			unsaved = append(unsaved, rel+"/")
		}
	}
	return summarizeAtRisk(unsaved, complete && !nested.Unknown)
}

// listIgnoredPaths streams `git ls-files --others --ignored --directory`, which collapses wholly ignored directories into one "dir/" row, dropping regenerable and disposable entries. complete is false when the path cap, the deadline or a git failure cut the listing short.
func listIgnoredPaths(ctx context.Context, worktreeDir string, maxPaths int) ([]string, bool) {
	lctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(lctx, "git", "--no-optional-locks", "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory", "--no-empty-directory")
	cmd.Dir = worktreeDir
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false
	}
	if err := cmd.Start(); err != nil {
		return nil, false
	}
	var paths []string
	capped := false
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	sc.Split(splitNUL)
	for sc.Scan() {
		rel := sc.Text()
		if rel == "" || isRegenerablePath(rel) || inUploads(rel) {
			continue
		}
		paths = append(paths, rel)
		if len(paths) >= maxPaths {
			capped = true
			stop()
			break
		}
	}
	if capped {
		_, _ = io.Copy(io.Discard, stdout)
	}
	waitErr := cmd.Wait()
	return paths, !capped && waitErr == nil && sc.Err() == nil && ctx.Err() == nil
}

func splitNUL(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// inUploads reports whether a path is an attachment directory or inside one. Attachments are copies the user sent to a session, so losing them with a worktree loses no work.
func inUploads(p string) bool {
	return strings.Contains("/"+strings.Trim(filepath.ToSlash(p), "/")+"/", "/"+protocol.AttachmentUploadDir+"/")
}

func isRegenerablePath(rel string) bool {
	isDir := strings.HasSuffix(rel, "/")
	segments := strings.Split(strings.Trim(rel, "/"), "/")
	name := segments[len(segments)-1]
	for _, seg := range segments[:len(segments)-1] {
		if IsRegenerableDirName(seg) {
			return true
		}
	}
	return isRegenerableEntry(name, isDir)
}

func isRegenerableEntry(name string, isDir bool) bool {
	if isDir {
		return IsRegenerableDirName(name)
	}
	if _, ok := disposableFileNameSet[name]; ok {
		return true
	}
	for _, suffix := range disposableFileSuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func (s *atRiskScan) hasBudget() bool {
	return s.entries < s.budget.MaxEntries && s.ctx.Err() == nil
}

func (s *atRiskScan) spendEntry() bool {
	s.entries++
	return s.entries <= s.budget.MaxEntries && s.ctx.Err() == nil
}

func (s *atRiskScan) entry(wtPath, mainPath string) verdict {
	if !s.spendEntry() {
		return verdictUnknown
	}
	info, err := os.Lstat(wtPath)
	if err != nil {
		// Git just listed it: a miss is a race or a path that did not decode, never proof of safety.
		return verdictUnknown
	}
	switch {
	case isLinkMode(info.Mode()):
		// Removal unlinks a link without touching its target, and shared directory links are removed before the worktree is.
		return verdictSaved
	case info.IsDir():
		if inUploads(wtPath) {
			return verdictSaved
		}
		return s.directory(wtPath, mainPath)
	case info.Mode().IsRegular():
		return s.file(wtPath, info.Size(), mainPath)
	}
	return verdictSaved
}

func (s *atRiskScan) directory(wtDir, mainDir string) verdict {
	f, err := os.Open(wtDir)
	if err != nil {
		return verdictUnknown
	}
	defer f.Close()
	for {
		// Read in chunks so a huge directory costs at most the entry budget.
		children, err := f.ReadDir(64)
		for _, child := range children {
			if isRegenerableEntry(child.Name(), child.IsDir()) {
				if !s.spendEntry() {
					return verdictUnknown
				}
				continue
			}
			if v := s.entry(filepath.Join(wtDir, child.Name()), filepath.Join(mainDir, child.Name())); v != verdictSaved {
				return v
			}
		}
		if errors.Is(err, io.EOF) {
			return verdictSaved
		}
		if err != nil {
			return verdictUnknown
		}
	}
}

func (s *atRiskScan) file(wtFile string, size int64, mainFile string) verdict {
	if !s.mainExists {
		return verdictUnsaved
	}
	resolved, err := filepath.EvalSymlinks(mainFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return verdictUnsaved
		}
		return verdictUnknown
	}
	// A main-checkout link into this worktree is no copy: removal deletes what it points at.
	if within(s.realWT, resolved) {
		return verdictUnsaved
	}
	mainInfo, err := os.Stat(resolved)
	if err != nil {
		return verdictUnknown
	}
	if !mainInfo.Mode().IsRegular() || mainInfo.Size() != size {
		return verdictUnsaved
	}
	if s.own(wtFile) || s.own(resolved) {
		return verdictUnknown
	}
	if size > s.budget.MaxFileBytes || s.bytes+2*size > s.budget.MaxBytes {
		return verdictUnknown
	}
	s.bytes += 2 * size
	a, errA := hashFile(wtFile)
	b, errB := hashFile(resolved)
	if errA != nil || errB != nil {
		return verdictUnknown
	}
	if a == b {
		return verdictSaved
	}
	return verdictUnsaved
}

func hashFile(path string) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// summarizeAtRisk orders .env files first, then shallower paths, then by name, so a prompt's few samples name the files people care about.
func summarizeAtRisk(paths []string, complete bool) protocol.AtRiskLocalFiles {
	rank := func(p string) int {
		if envFileRe.MatchString(p) {
			return 0
		}
		return 1
	}
	slices.SortFunc(paths, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		if d := strings.Count(a, "/") - strings.Count(b, "/"); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	out := protocol.AtRiskLocalFiles{Total: len(paths), Unknown: !complete}
	if len(paths) > maxReturnedAtRiskPaths {
		paths = paths[:maxReturnedAtRiskPaths]
	}
	out.Unsaved = paths
	return out
}

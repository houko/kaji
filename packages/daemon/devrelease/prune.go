//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// pruneGrace keeps every version that was just installed, as several can be on their way at once.
	pruneGrace = time.Hour
	// pendingGrace keeps the newest version for longer: a busy daemon may wait to switch to it.
	pendingGrace = 24 * time.Hour
)

// PrunedVersion is an installed or downloaded backend version that went, or would go.
type PrunedVersion struct {
	Dir   string
	Bytes int64
	// Download tells a downloaded version from one that was built or sent here.
	Download bool
}

// RunningIn returns the executables under dir that processes of this user run.
func RunningIn(ctx context.Context, dir string) ([]os.FileInfo, error) {
	return runningExecutables(ctx, dir)
}

// CLILink returns the path of the kaji command that the user's daemon keeps at its own build.
func CLILink() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin", "kaji"), err
}

// PruneVersions removes the installed backend versions of home that nothing needs any more and returns them; with dryRun it only returns them. It keeps the selected version and the one before it, or the newest two when none is selected, the one that the user's kaji command is a link to, version (the running daemon's, whose downloads serve SSH host setup), whatever a process still runs from, such as a worker that finishes a turn or hosts a terminal, the newest version for a day, which may be the next one, and everything installed within the last hour.
func PruneVersions(ctx context.Context, home, version string, dryRun bool) ([]PrunedVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store, err := DaemonStore(home)
	if err != nil {
		return nil, err
	}
	home = filepath.Dir(store.Root)
	now := time.Now()
	tag := "v" + version

	// Pre-scan candidate directories before enumerating all OS processes so the common no-op case avoids a full process table scan.
	candidates, err := collectPruneCandidates(store.Root, home, tag, now)
	if err != nil {
		return nil, err
	}
	candidates = withoutPending(candidates, store.Root, now)
	if len(candidates) == 0 {
		return nil, nil
	}

	running, err := runningExecutables(ctx, home)
	if err != nil {
		return nil, err
	}
	// Installing and selecting a version hold the same lock.
	if _, err := os.Stat(store.Root); err == nil {
		lock, err := store.PublicationLock()
		if err != nil {
			return nil, err
		}
		defer lock.Release()
	}
	sel, err := LoadDaemonSelection(home)
	if err != nil {
		return nil, err
	}
	keep := []string{Binary(filepath.Join(home, "bin"), "kaji")}
	if link, err := CLILink(); err == nil {
		keep = append(keep, link)
	}
	for _, t := range []DaemonTarget{sel.Current, sel.Previous} {
		if t.ID != "" {
			keep = append(keep, Binary(store.Release(t.ID), "kaji-cli"))
		}
		if t.Binary != "" {
			keep = append(keep, t.Binary)
		}
	}
	if sel.Current.ID == "" && sel.Current.Binary == "" {
		keep = append(keep, newestVersions(store.Root, 2)...)
	}
	for _, path := range keep {
		if info, err := os.Stat(path); err == nil {
			running = append(running, info)
		}
	}
	var removed []PrunedVersion
	downloads := filepath.Join(store.Root, "downloads")
	var errs []error
	for _, cand := range candidates {
		gone, err := removeVersionCandidate(cand, running, now, dryRun)
		if err != nil {
			errs = append(errs, err)
		} else if gone {
			removed = append(removed, PrunedVersion{Dir: cand.dir, Bytes: cand.size(), Download: hasPathPrefix(cand.dir, downloads)})
		}
	}
	return removed, errors.Join(errs...)
}

// newestVersions returns the programs of the n versions of the store that were installed last. Without a selection they stand for the current one and the one before it.
func newestVersions(storeRoot string, n int) []string {
	type version struct {
		path string
		at   time.Time
	}
	var versions []version
	dirs, _ := filepath.Glob(filepath.Join(storeRoot, "versions", "*"))
	for _, dir := range dirs {
		// The directory may hold either name.
		for _, name := range []string{"kaji-cli", "kaji"} {
			path := Binary(dir, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				versions = append(versions, version{path, info.ModTime()})
				break
			}
		}
	}
	slices.SortStableFunc(versions, func(a, b version) int { return b.at.Compare(a.at) })
	var out []string
	for _, v := range versions[:min(n, len(versions))] {
		out = append(out, v.path)
	}
	return out
}

type pruneEntry struct {
	name string
	info os.FileInfo
}

type pruneCandidate struct {
	dir     string
	modTime time.Time
	entries []pruneEntry
}

func (c pruneCandidate) size() int64 {
	var n int64
	for _, e := range c.entries {
		n += e.info.Size()
	}
	return n
}

// withoutPending leaves out the newest version of the store while the daemon may still switch to it.
func withoutPending(candidates []pruneCandidate, storeRoot string, now time.Time) []pruneCandidate {
	since := now.Add(-pendingGrace)
	var newest time.Time
	for _, pattern := range []string{"versions/*", "downloads/*"} {
		dirs, _ := filepath.Glob(filepath.Join(storeRoot, filepath.FromSlash(pattern)))
		for _, dir := range dirs {
			if info, err := os.Stat(filepath.Join(dir, Binary("", "kaji-cli"))); err == nil && info.ModTime().After(since) && info.ModTime().After(newest) {
				newest = info.ModTime()
			}
		}
	}
	if newest.IsZero() {
		return candidates
	}
	return slices.DeleteFunc(candidates, func(c pruneCandidate) bool {
		return slices.ContainsFunc(c.entries, func(e pruneEntry) bool { return !e.info.ModTime().Before(newest) })
	})
}

func collectPruneCandidates(storeRoot, home, tag string, now time.Time) ([]pruneCandidate, error) {
	var candidates []pruneCandidate
	scanDir := func(parent string, checkPlatformSubdirs bool) {
		entries, err := os.ReadDir(parent)
		if err != nil {
			return
		}
		var selfCandidates []string
		for _, e := range entries {
			name := e.Name()
			if name == "" || name[0] == '.' || name == tag {
				continue
			}
			if !e.IsDir() {
				continue
			}
			dir := filepath.Join(parent, name)
			if checkPlatformSubdirs {
				subEntries, err := os.ReadDir(dir)
				if err == nil {
					for _, sub := range subEntries {
						subName := sub.Name()
						if subName == "" || subName[0] == '.' || subName == tag || strings.IndexByte(subName, '-') < 0 {
							continue
						}
						if !sub.IsDir() {
							continue
						}
						subDir := filepath.Join(dir, subName)
						if cand, ok := inspectPruneCandidate(subDir, now); ok {
							candidates = append(candidates, cand)
						}
					}
				}
				selfCandidates = append(selfCandidates, dir)
				continue
			}
			if cand, ok := inspectPruneCandidate(dir, now); ok {
				candidates = append(candidates, cand)
			}
		}
		for _, dir := range selfCandidates {
			if cand, ok := inspectPruneCandidate(dir, now); ok {
				candidates = append(candidates, cand)
			}
		}
	}

	scanDir(filepath.Join(storeRoot, "versions"), false)
	// The CLIs downloaded for SSH hosts of another platform, before the directory they are in.
	scanDir(filepath.Join(storeRoot, "downloads"), true)
	scanDir(filepath.Join(home, "server"), false)
	return candidates, nil
}

func isAllowedVersionFile(name string) bool {
	switch strings.TrimSuffix(name, ".exe") {
	case "kaji", "kaji-cli", "release.json":
		return true
	default:
		return false
	}
}

func inspectPruneCandidate(dir string, now time.Time) (pruneCandidate, bool) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || now.Sub(info.ModTime()) < pruneGrace {
		return pruneCandidate{}, false
	}
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return pruneCandidate{}, false
	}
	entries := make([]pruneEntry, 0, len(dirEntries))
	for _, e := range dirEntries {
		name := e.Name()
		if !isAllowedVersionFile(name) {
			return pruneCandidate{}, false
		}
		file, err := e.Info()
		if err != nil || !file.Mode().IsRegular() || now.Sub(file.ModTime()) < pruneGrace {
			return pruneCandidate{}, false
		}
		entries = append(entries, pruneEntry{name: name, info: file})
	}
	return pruneCandidate{dir: dir, modTime: info.ModTime(), entries: entries}, true
}

func removeVersionCandidate(cand pruneCandidate, inUse []os.FileInfo, now time.Time, dryRun bool) (bool, error) {
	info, err := os.Lstat(cand.dir)
	if err != nil || !info.IsDir() || now.Sub(info.ModTime()) < pruneGrace {
		return false, err
	}
	// If the directory changed after pre-scan (before PublicationLock was acquired), fall back to full re-read.
	if !info.ModTime().Equal(cand.modTime) {
		return removeVersion(cand.dir, inUse, now, dryRun)
	}
	for _, e := range cand.entries {
		for _, used := range inUse {
			if os.SameFile(e.info, used) {
				return false, nil
			}
		}
	}
	if dryRun {
		return true, nil
	}
	for _, e := range cand.entries {
		if err := os.Remove(filepath.Join(cand.dir, e.name)); err != nil {
			return false, err
		}
	}
	return true, os.Remove(cand.dir)
}

// removeVersion removes the version in dir unless it is recent or one of inUse. It only removes the files an installation consists of, so a directory with anything else in it stays.
func removeVersion(dir string, inUse []os.FileInfo, now time.Time, dryRun bool) (bool, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || now.Sub(info.ModTime()) < pruneGrace {
		return false, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if !isAllowedVersionFile(e.Name()) {
			return false, nil
		}
		file, err := e.Info()
		if err != nil {
			return false, err
		}
		if !file.Mode().IsRegular() || now.Sub(file.ModTime()) < pruneGrace {
			return false, nil
		}
		for _, used := range inUse {
			if os.SameFile(file, used) {
				return false, nil
			}
		}
	}
	if dryRun {
		return true, nil
	}
	for _, e := range entries {
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return false, err
		}
	}
	return true, os.Remove(dir)
}

func hasPathPrefix(path, dir string) bool {
	if dir == "" || len(path) < len(dir) || !strings.HasPrefix(path, dir) {
		return false
	}
	return len(path) == len(dir) || path[len(dir)] == filepath.Separator
}

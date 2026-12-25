//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

// pruneGrace keeps a version that was just installed: it may be waiting for the daemon to switch to it.
const pruneGrace = 24 * time.Hour

// PruneVersions removes the installed backend versions of home that nothing needs any more and returns their directories. It keeps the selected version and the one before it, version (the running daemon's, whose downloads serve SSH host setup), whatever a process still runs from, such as a worker that finishes a turn or hosts a terminal, and everything installed within the last day.
func PruneVersions(ctx context.Context, home, version string) ([]string, error) {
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
	for _, t := range []DaemonTarget{sel.Current, sel.Previous} {
		if t.ID != "" {
			keep = append(keep, Binary(store.Release(t.ID), "kaji-cli"))
		}
		if t.Binary != "" {
			keep = append(keep, t.Binary)
		}
	}
	for _, path := range keep {
		if info, err := os.Stat(path); err == nil {
			running = append(running, info)
		}
	}
	var removed []string
	var errs []error
	for _, dir := range candidates {
		gone, err := removeVersion(dir, running, now)
		if err != nil {
			errs = append(errs, err)
		} else if gone {
			removed = append(removed, dir)
		}
	}
	return removed, errors.Join(errs...)
}

func collectPruneCandidates(storeRoot, home, tag string, now time.Time) ([]string, error) {
	var candidates []string
	for _, pattern := range []string{
		filepath.Join(storeRoot, "versions", "*"),
		// The CLIs downloaded for SSH hosts of another platform, before the directory they are in.
		filepath.Join(storeRoot, "downloads", "*", "*-*"),
		filepath.Join(storeRoot, "downloads", "*"),
		filepath.Join(home, "server", "*"),
	} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}
		for _, dir := range found {
			if filepath.Base(dir) == tag || filepath.Base(filepath.Dir(dir)) == tag {
				continue
			}
			if isPruneCandidate(dir, now) {
				candidates = append(candidates, dir)
			}
		}
	}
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

func isPruneCandidate(dir string, now time.Time) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || now.Sub(info.ModTime()) < pruneGrace {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !isAllowedVersionFile(e.Name()) {
			return false
		}
		file, err := e.Info()
		if err != nil || !file.Mode().IsRegular() || now.Sub(file.ModTime()) < pruneGrace {
			return false
		}
	}
	return true
}

// removeVersion removes the version in dir unless it is recent or one of inUse. It only removes the files an installation consists of, so a directory with anything else in it stays.
func removeVersion(dir string, inUse []os.FileInfo, now time.Time) (bool, error) {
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

// runningExecutables lists the executables under home of the processes this user may inspect.
func runningExecutables(ctx context.Context, home string) ([]os.FileInfo, error) {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	realHome, _ := filepath.EvalSymlinks(home)
	var files []os.FileInfo
	seen := make(map[string]struct{}, 16)
	for _, p := range procs {
		exe, err := p.ExeWithContext(ctx)
		if err != nil || exe == "" {
			continue
		}
		if filepath.IsAbs(exe) && !hasPathPrefix(exe, home) && !hasPathPrefix(exe, realHome) {
			continue
		}
		if _, ok := seen[exe]; ok {
			continue
		}
		seen[exe] = struct{}{}
		if info, err := os.Stat(exe); err == nil {
			files = append(files, info)
		}
	}
	return files, ctx.Err()
}

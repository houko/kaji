//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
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
						if isPruneCandidate(subDir, now) {
							candidates = append(candidates, subDir)
						}
					}
				}
				selfCandidates = append(selfCandidates, dir)
				continue
			}
			if isPruneCandidate(dir, now) {
				candidates = append(candidates, dir)
			}
		}
		for _, dir := range selfCandidates {
			if isPruneCandidate(dir, now) {
				candidates = append(candidates, dir)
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

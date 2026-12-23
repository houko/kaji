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
	store, err := DaemonStore(home)
	if err != nil {
		return nil, err
	}
	home = filepath.Dir(store.Root)
	running, err := runningExecutables(ctx)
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
	var dirs []string
	for _, pattern := range []string{
		filepath.Join(store.Root, "versions", "*"),
		// The CLIs downloaded for SSH hosts of another platform, before the directory they are in.
		filepath.Join(store.Root, "downloads", "*", "*-*"),
		filepath.Join(store.Root, "downloads", "*"),
		filepath.Join(home, "server", "*"),
	} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, found...)
	}
	var removed []string
	var errs []error
	for _, dir := range dirs {
		if tag := "v" + version; filepath.Base(dir) == tag || filepath.Base(filepath.Dir(dir)) == tag {
			continue
		}
		gone, err := removeVersion(dir, running)
		if err != nil {
			errs = append(errs, err)
		} else if gone {
			removed = append(removed, dir)
		}
	}
	return removed, errors.Join(errs...)
}

// removeVersion removes the version in dir unless it is recent or one of inUse. It only removes the files an installation consists of, so a directory with anything else in it stays.
func removeVersion(dir string, inUse []os.FileInfo) (bool, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || time.Since(info.ModTime()) < pruneGrace {
		return false, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		switch strings.TrimSuffix(e.Name(), ".exe") {
		case "kaji", "kaji-cli", "release.json":
		default:
			return false, nil
		}
		file, err := e.Info()
		if err != nil {
			return false, err
		}
		if !file.Mode().IsRegular() || time.Since(file.ModTime()) < pruneGrace {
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

// runningExecutables lists the executables of the processes this user may inspect.
func runningExecutables(ctx context.Context) ([]os.FileInfo, error) {
	procs, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, err
	}
	var files []os.FileInfo
	seen := map[string]bool{}
	for _, p := range procs {
		exe, err := p.ExeWithContext(ctx)
		if err != nil || seen[exe] {
			continue
		}
		seen[exe] = true
		if info, err := os.Stat(exe); err == nil {
			files = append(files, info)
		}
	}
	return files, ctx.Err()
}

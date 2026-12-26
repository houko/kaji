//go:build !js && !ios && !android

// Package gc finds and removes files on this computer that can be made again: entries of build caches and temporary files that nothing uses any more. What belongs to a workspace is not its business; package server decides about worktrees.
package gc

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// CacheGrace keeps the cache entries that a build may be using. Go marks an entry as used at most once an hour, so one in use can look an hour old when a build begins with it, which leaves that build another hour. A longer grace does not hold a limit on a busy computer: one had used 47 GB within four hours.
const CacheGrace = 2 * time.Hour

// BuildCaches returns the build and test caches of this user that exist: that of Go, and that of golangci-lint, which has the same layout.
func BuildCaches(ctx context.Context) []string {
	var dirs []string
	add := func(dir string) {
		// Go calls a cache that is switched off "off".
		if !filepath.IsAbs(dir) {
			return
		}
		if real, err := filepath.EvalSymlinks(dir); err == nil && !slices.Contains(dirs, real) {
			dirs = append(dirs, real)
		}
	}
	user, _ := os.UserCacheDir()
	add(goCache(ctx, user))
	if dir := os.Getenv("GOLANGCI_LINT_CACHE"); dir != "" {
		add(dir)
	} else if user != "" {
		add(filepath.Join(user, "golangci-lint"))
	}
	return dirs
}

func goCache(ctx context.Context, user string) string {
	if dir := os.Getenv("GOCACHE"); dir != "" {
		return dir
	}
	// It also knows what `go env -w` set.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "go", "env", "GOCACHE").Output(); err == nil {
		return strings.TrimSpace(string(out))
	}
	if user == "" {
		return ""
	}
	return filepath.Join(user, "go-build")
}

// CacheResult is what PruneCache removed, or would remove.
type CacheResult struct {
	Files int
	Bytes int64
	// Total is the size of the cache before.
	Total int64
	// Short is how much more was to go, but was used within CacheGrace.
	Short int64
}

// PruneCache removes the entries of the Go build cache in dir that were not used for the longest time, until it holds at most limit bytes and at least free bytes went. Entries used within CacheGrace stay, even if the cache then remains larger. It only touches files that are named like cache entries, so a directory that is no cache loses nothing. An entry that is missing is built again.
func PruneCache(ctx context.Context, dir string, limit, free int64, now time.Time, dryRun bool) (CacheResult, error) {
	var res CacheResult
	// Bytes by age in hours. A cache can have millions of entries, so they are not kept.
	ages := map[int]int64{}
	err := walkCache(ctx, dir, func(_ string, info fs.FileInfo, size int64) error {
		res.Total += size
		ages[ageHours(info, now)] += size
		return nil
	})
	if err != nil {
		return res, err
	}
	goal := max(res.Total-limit, free)
	if goal <= 0 {
		return res, nil
	}
	oldest := int(CacheGrace / time.Hour)
	cutoff, found := -1, int64(0)
	for _, age := range slices.Backward(slices.Sorted(maps.Keys(ages))) {
		if age < oldest || found >= goal {
			break
		}
		cutoff, found = age, found+ages[age]
	}
	res.Short = max(0, goal-found)
	if cutoff < 0 {
		return res, nil
	}
	var errs []error
	err = walkCache(ctx, dir, func(path string, info fs.FileInfo, size int64) error {
		if ageHours(info, now) < cutoff {
			return nil
		}
		if !dryRun {
			// An executable is a directory.
			if err := os.RemoveAll(path); err != nil {
				if len(errs) < 3 {
					errs = append(errs, err)
				}
				return nil
			}
		}
		res.Files++
		res.Bytes += size
		return nil
	})
	return res, errors.Join(append(errs, err)...)
}

func ageHours(info fs.FileInfo, now time.Time) int {
	return max(0, int(now.Sub(info.ModTime())/time.Hour))
}

// walkCache calls fn for every entry: <dir>/<first byte of the hash>/<hash>-a or -d.
func walkCache(ctx context.Context, dir string, fn func(path string, info fs.FileInfo, size int64) error) error {
	for i := range 256 {
		if err := ctx.Err(); err != nil {
			return err
		}
		prefix := fmt.Sprintf("%02x", i)
		sub := filepath.Join(dir, prefix)
		// Not through a link, which could lead out of the cache.
		if info, err := os.Lstat(sub); err != nil || !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(sub)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, prefix) || !isCacheEntry(name) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				// Another process removed it.
				continue
			}
			path := filepath.Join(sub, name)
			size := onDisk(info.Size())
			switch {
			case info.IsDir():
				if size, _, err = usage(ctx, path, nil); err != nil {
					continue
				}
			case !info.Mode().IsRegular():
				continue
			}
			if err := fn(path, info, size); err != nil {
				return err
			}
		}
	}
	return nil
}

func isCacheEntry(name string) bool {
	hash, isAction := strings.CutSuffix(name, "-a")
	if !isAction {
		var isData bool
		if hash, isData = strings.CutSuffix(name, "-d"); !isData {
			return false
		}
	}
	if len(hash) != 64 {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}

// onDisk rounds a file size up to the blocks it takes. Most cache entries are far smaller than a block.
func onDisk(size int64) int64 {
	const block = 4096
	return (size + block - 1) / block * block
}

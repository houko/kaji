//go:build !js

package worktree

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SpaceBudget bounds one worktree walk: a slow disk or a huge dependency tree yields partial sizes instead of an endless scan (Orca's du runs under a 120 s timeout).
type SpaceBudget struct {
	Deadline   time.Duration
	MaxEntries int
}

// DefaultSpaceBudget is the budget of one worktree in a disk usage scan.
var DefaultSpaceBudget = SpaceBudget{Deadline: 20 * time.Second, MaxEntries: 1_000_000}

// maxSpaceEntries caps the top-level entries a measurement returns.
const maxSpaceEntries = 12

var errSpaceBudget = errors.New("space budget exhausted")

// MeasureSpace walks dir with filepath.WalkDir and sums file sizes per top-level entry. Links are counted as links and never followed, so shared directories linked from the main checkout cost nothing. Directories named in git.RegenerableDirNames, at any depth, count as reclaimable. The walk stops at the budget or when ctx ends and then reports Partial.
func MeasureSpace(ctx context.Context, dir string, budget SpaceBudget) protocol.WorkspaceSpaceUsage {
	usage := protocol.WorkspaceSpaceUsage{Path: dir, ScannedAt: time.Now().UTC()}
	if budget.Deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget.Deadline)
		defer cancel()
	}
	top := map[string]*protocol.WorkspaceSpaceEntry{}
	entries := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if path == dir {
			return err
		}
		entries++
		if budget.MaxEntries > 0 && entries > budget.MaxEntries {
			return errSpaceBudget
		}
		if entries%256 == 0 && ctx.Err() != nil {
			return errSpaceBudget
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return nil
		}
		segments := strings.Split(filepath.ToSlash(rel), "/")
		name := segments[0]
		entry := top[name]
		if entry == nil {
			entry = &protocol.WorkspaceSpaceEntry{Name: name}
			top[name] = entry
		}
		if len(segments) == 1 && d != nil && d.IsDir() {
			entry.Dir = true
			entry.Reclaimable = git.IsRegenerableDirName(name)
		}
		if err != nil {
			// An unreadable directory is skipped rather than failing the whole measurement.
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		size := info.Size()
		entry.Bytes += size
		usage.TotalBytes += size
		if entry.Reclaimable || underRegenerableDir(segments) {
			usage.ReclaimableBytes += size
		}
		return nil
	})
	if errors.Is(err, errSpaceBudget) {
		usage.Partial = true
	} else if err != nil {
		usage.Error = err.Error()
	}
	list := make([]protocol.WorkspaceSpaceEntry, 0, len(top))
	for _, e := range top {
		list = append(list, *e)
	}
	slices.SortFunc(list, func(a, b protocol.WorkspaceSpaceEntry) int {
		if a.Bytes != b.Bytes {
			if a.Bytes > b.Bytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	if len(list) > maxSpaceEntries {
		list = list[:maxSpaceEntries]
	}
	usage.Entries = list
	return usage
}

// underRegenerableDir reports whether a worktree-relative path lies inside a regenerable directory below the top level (packages/web/node_modules/...).
func underRegenerableDir(segments []string) bool {
	if len(segments) < 3 {
		return false
	}
	for _, seg := range segments[1 : len(segments)-1] {
		if git.IsRegenerableDirName(seg) {
			return true
		}
	}
	return false
}

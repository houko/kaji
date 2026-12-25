//go:build !js

package worktree

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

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

type spaceTopCounter struct {
	name        string
	isDir       bool
	reclaimable bool
	bytes       atomic.Int64
	reclaim     atomic.Int64
}

// MeasureSpace walks dir and sums file sizes per top-level entry. Links are counted as links and never followed, so shared directories linked from the main checkout cost nothing. Directories named in git.RegenerableDirNames, at any depth, count as reclaimable. The walk stops at the budget or when ctx ends and then reports Partial.
func MeasureSpace(ctx context.Context, dir string, budget SpaceBudget) protocol.WorkspaceSpaceUsage {
	usage := protocol.WorkspaceSpaceUsage{Path: dir, ScannedAt: time.Now().UTC()}
	var cancel context.CancelFunc
	if budget.Deadline > 0 {
		ctx, cancel = context.WithTimeout(ctx, budget.Deadline)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	defer cancel()

	counters, partial, err := measureSpaceWalk(ctx, cancel, dir, int64(budget.MaxEntries))
	if err != nil {
		usage.Error = err.Error()
		return usage
	}
	usage.Partial = partial

	list := make([]protocol.WorkspaceSpaceEntry, 0, len(counters))
	for _, tc := range counters {
		b := tc.bytes.Load()
		usage.TotalBytes += b
		usage.ReclaimableBytes += tc.reclaim.Load()
		list = append(list, protocol.WorkspaceSpaceEntry{
			Name:        tc.name,
			Bytes:       b,
			Dir:         tc.isDir,
			Reclaimable: tc.reclaimable,
		})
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

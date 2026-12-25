//go:build !js

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

	topDirEntries, err := os.ReadDir(dir)
	if err != nil {
		usage.Error = err.Error()
		return usage
	}

	type topCounter struct {
		name        string
		isDir       bool
		reclaimable bool
		bytes       atomic.Int64
		reclaim     atomic.Int64
	}

	var (
		entriesCount atomic.Int64
		budgetHit    atomic.Bool
		maxEntries   = int64(budget.MaxEntries)
	)
	claimEntry := func() bool {
		if budgetHit.Load() || ctx.Err() != nil {
			budgetHit.Store(true)
			return false
		}
		if maxEntries > 0 && entriesCount.Add(1) > maxEntries {
			budgetHit.Store(true)
			cancel()
			return false
		}
		return true
	}

	workers := min(max(runtime.GOMAXPROCS(0), 2), 8)
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup

	var walkDir func(path string, tc *topCounter, underReclaimable bool, depth int)
	walkDir = func(path string, tc *topCounter, underReclaimable bool, depth int) {
		if budgetHit.Load() || ctx.Err() != nil {
			budgetHit.Store(true)
			return
		}
		list, rerr := os.ReadDir(path)
		if rerr != nil {
			// An unreadable directory is skipped rather than failing the whole measurement.
			return
		}
		var localBytes, localReclaim int64
		for i, d := range list {
			if i&63 == 0 && (budgetHit.Load() || ctx.Err() != nil) {
				budgetHit.Store(true)
				break
			}
			if !claimEntry() {
				break
			}
			typ := d.Type()
			if typ&os.ModeSymlink != 0 {
				continue
			}
			if d.IsDir() {
				childPath := filepath.Join(path, d.Name())
				childReclaim := underReclaimable || git.IsRegenerableDirName(d.Name())
				if depth <= 2 {
					select {
					case sem <- struct{}{}:
						wg.Add(1)
						go func(p string, c *topCounter, rec bool, dep int) {
							defer func() {
								<-sem
								wg.Done()
							}()
							walkDir(p, c, rec, dep)
						}(childPath, tc, childReclaim, depth+1)
						continue
					default:
					}
				}
				walkDir(childPath, tc, childReclaim, depth+1)
				continue
			}
			info, ierr := d.Info()
			if ierr != nil {
				continue
			}
			sz := info.Size()
			localBytes += sz
			if underReclaimable {
				localReclaim += sz
			}
		}
		if localBytes > 0 {
			tc.bytes.Add(localBytes)
		}
		if localReclaim > 0 {
			tc.reclaim.Add(localReclaim)
		}
	}

	counters := make([]*topCounter, 0, len(topDirEntries))
	for _, d := range topDirEntries {
		if !claimEntry() {
			break
		}
		name := d.Name()
		typ := d.Type()
		tc := &topCounter{name: name}
		if d.IsDir() {
			tc.isDir = true
			tc.reclaimable = git.IsRegenerableDirName(name)
		}
		counters = append(counters, tc)

		if typ&os.ModeSymlink != 0 {
			continue
		}
		if d.IsDir() {
			childPath := filepath.Join(dir, name)
			select {
			case sem <- struct{}{}:
				wg.Add(1)
				go func(p string, c *topCounter, rec bool) {
					defer func() {
						<-sem
						wg.Done()
					}()
					walkDir(p, c, rec, 1)
				}(childPath, tc, tc.reclaimable)
			default:
				walkDir(childPath, tc, tc.reclaimable, 1)
			}
			continue
		}
		if info, ierr := d.Info(); ierr == nil {
			tc.bytes.Add(info.Size())
		}
	}
	wg.Wait()

	if budgetHit.Load() {
		usage.Partial = true
	}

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

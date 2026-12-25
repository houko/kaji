//go:build !js && !darwin && !linux

package worktree

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/daemon/git"
)

func measureSpaceWalk(ctx context.Context, cancel context.CancelFunc, dir string, maxEntries int64) ([]*spaceTopCounter, bool, error) {
	topDirEntries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, err
	}

	var (
		entriesCount atomic.Int64
		budgetHit    atomic.Bool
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

	var walkDir func(path string, tc *spaceTopCounter, underReclaimable bool, depth int)
	walkDir = func(path string, tc *spaceTopCounter, underReclaimable bool, depth int) {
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
						go func(p string, c *spaceTopCounter, rec bool, dep int) {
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

	counters := make([]*spaceTopCounter, 0, len(topDirEntries))
	for _, d := range topDirEntries {
		if !claimEntry() {
			break
		}
		name := d.Name()
		typ := d.Type()
		tc := &spaceTopCounter{name: name}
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
				go func(p string, c *spaceTopCounter, rec bool) {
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
	return counters, budgetHit.Load(), nil
}

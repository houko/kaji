//go:build !js

package server

import (
	"strconv"
	"sync"
	"testing"
)

// The lanes of an arena are created at the same time. A plugin whose record is lost is not asked to remove its worktree later.
func TestWorktreeOwnersOfParallelCreationsAreKept(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	dir := func(i int) string { return "/worktrees/lane-" + strconv.Itoa(i) }
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() { d.recordWorktreeOwner(dir(i), "jj") })
	}
	wg.Wait()
	for i := range 32 {
		if owner := d.worktreeOwner(dir(i)); owner != "jj" {
			t.Errorf("owner of %s is %q, want jj", dir(i), owner)
		}
	}
}

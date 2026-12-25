//go:build !js && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package server

import "math"

// inotify and ReadDirectoryChangesW watch a directory with one handle, so only directories count toward the recursive watch budget.
const (
	watchCountsFiles       = false
	watchMaxEntriesPerRoot = 4000
)

// watchBudget sets no limit for all roots together: these watches use no file descriptors.
func watchBudget() int { return math.MaxInt }

func watchCost(string) int { return 1 }

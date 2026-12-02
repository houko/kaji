//go:build !js && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package server

// inotify and ReadDirectoryChangesW watch a directory with one handle, so only directories count toward the recursive watch budget.
const (
	watchCountsFiles       = false
	watchMaxEntriesPerRoot = 4000
)

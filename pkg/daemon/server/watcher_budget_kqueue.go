//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package server

// fsnotify's kqueue backend opens a descriptor for every file inside a watched directory, so the recursive watch budget counts files as well as directories.
const (
	watchCountsFiles       = true
	watchMaxEntriesPerRoot = 6000
)

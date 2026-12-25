//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package server

import (
	"os"
	"syscall"
)

// fsnotify's kqueue backend opens a descriptor for every file inside a watched directory, so the recursive watch budget counts files as well as directories.
const (
	watchCountsFiles       = true
	watchMaxEntriesPerRoot = 6000
	watchMaxEntries        = 60000
)

// watchBudget is how many entries all roots may use together: at most half of the files this process may open. The other half is for connections, databases and pipes; without any left the daemon takes no connection at all.
func watchBudget() int {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit); err != nil {
		return watchMaxEntriesPerRoot
	}
	return int(min(uint64(limit.Cur)/2, watchMaxEntries))
}

// watchCost is how many entries a watch on dir uses. Its directories are counted when they are watched themselves.
func watchCost(dir string) int {
	list, _ := os.ReadDir(dir)
	n := 1
	for _, e := range list {
		if !e.IsDir() {
			n++
		}
	}
	return n
}

//go:build !js && !windows

package hub

import (
	"os"
	"syscall"
)

// sameDisk reports whether two paths are on one file system. What does not exist would be on its parent's.
func sameDisk(a, b string) bool {
	one, err := os.Stat(a)
	if err != nil {
		return true
	}
	two, err := os.Stat(b)
	if err != nil {
		return true
	}
	x, ok := one.Sys().(*syscall.Stat_t)
	y, ok2 := two.Sys().(*syscall.Stat_t)
	return !ok || !ok2 || x.Dev == y.Dev
}

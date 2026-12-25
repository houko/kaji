//go:build !darwin && !linux && !js

package plugins

import "os"

func statDirModTime(path string) (modNano int64, isDir bool) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return 0, false
	}
	return info.ModTime().UnixNano(), true
}

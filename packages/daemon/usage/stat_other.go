//go:build !darwin && !linux && !js

package usage

import "os"

func statFileMeta(path string) (size, modNano int64, isDir, ok bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, false, false
	}
	return info.Size(), info.ModTime().UnixNano(), info.IsDir(), true
}

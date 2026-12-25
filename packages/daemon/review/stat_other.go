//go:build !darwin && !linux && !js

package review

import "os"

type fastFileMeta struct {
	exists    bool
	isDir     bool
	isRegular bool
	dev       uint64
	ino       uint64
	size      int64
	modNano   int64
}

func fastStat(path string) fastFileMeta {
	info, err := os.Stat(path)
	if err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:    true,
		isDir:     info.IsDir(),
		isRegular: info.Mode().IsRegular(),
		size:      info.Size(),
		modNano:   info.ModTime().UnixNano(),
	}
}

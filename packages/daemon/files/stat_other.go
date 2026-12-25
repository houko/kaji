//go:build !darwin && !linux

package files

import "os"

type fastFileMeta struct {
	exists  bool
	isDir   bool
	size    int64
	modNano int64
}

func fastStat(path string) fastFileMeta {
	info, err := os.Stat(path)
	if err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		isDir:   info.IsDir(),
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}

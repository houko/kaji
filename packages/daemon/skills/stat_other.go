//go:build !darwin && !linux && !js

package skills

import "os"

type fastStatMeta struct {
	exists  bool
	isDir   bool
	isReg   bool
	size    int64
	modNano int64
}

func statFast(path string) fastStatMeta {
	info, err := os.Stat(path)
	if err != nil {
		return fastStatMeta{}
	}
	return fastStatMeta{
		exists:  true,
		isDir:   info.IsDir(),
		isReg:   info.Mode().IsRegular(),
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}

func lstatFast(path string) fastStatMeta {
	info, err := os.Lstat(path)
	if err != nil {
		return fastStatMeta{}
	}
	return fastStatMeta{
		exists:  true,
		isDir:   info.IsDir(),
		isReg:   info.Mode().IsRegular(),
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}

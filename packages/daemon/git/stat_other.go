//go:build !darwin && !linux

package git

import (
	"errors"
	"io"
	"io/fs"
	"os"
)

type fastFileMeta struct {
	exists  bool
	size    int64
	modNano int64
}

type fastFileIdentity struct {
	exists  bool
	isDir   bool
	info    os.FileInfo
	size    int64
	modNano int64
}

func (a fastFileIdentity) sameFile(b fastFileIdentity) bool {
	return a.exists && b.exists && os.SameFile(a.info, b.info)
}

func (a fastFileIdentity) sameVersion(b fastFileIdentity) bool {
	return false
}

func (a fastFileIdentity) sameDirVersion(b fastFileIdentity) bool {
	return false
}

func fastStat(path string) fastFileMeta {
	info, err := os.Stat(path)
	if err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}

func fastStatIdentity(path string) fastFileIdentity {
	info, err := os.Stat(path)
	if err != nil {
		return fastFileIdentity{}
	}
	return fastFileIdentity{
		exists:  true,
		isDir:   info.IsDir(),
		info:    info,
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}
}

func fastLstatIdentity(path string) (fastFileIdentity, bool) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fastFileIdentity{}, true
		}
		return fastFileIdentity{}, false
	}
	return fastFileIdentity{
		exists:  true,
		isDir:   info.IsDir(),
		info:    info,
		size:    info.Size(),
		modNano: info.ModTime().UnixNano(),
	}, false
}

func readSmallFile(path string, buf []byte) (n int, ok bool, notExist bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false, errors.Is(err, fs.ErrNotExist)
	}
	defer f.Close()
	total := 0
	for total < len(buf) {
		k, rerr := f.Read(buf[total:])
		total += k
		if rerr == io.EOF {
			return total, true, false
		}
		if rerr != nil {
			return 0, false, false
		}
	}
	var extra [1]byte
	k, rerr := f.Read(extra[:])
	if k == 0 && rerr == io.EOF {
		return total, true, false
	}
	return 0, false, false
}

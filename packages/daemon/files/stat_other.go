//go:build !darwin && !linux

package files

import (
	"io"
	"os"
)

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

func fastLstat(path string) fastFileMeta {
	info, err := os.Lstat(path)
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

func readRegularFileForSearch(path string, buf []byte, maxSize int) (data []byte, outBuf []byte, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, buf, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > int64(maxSize) {
		return nil, buf, false
	}
	need := int(info.Size()) + 1
	if cap(buf) < need {
		buf = make([]byte, min(need, maxSize+1))
	} else {
		buf = buf[:cap(buf)]
	}
	n := 0
	for {
		if n == len(buf) {
			if n > maxSize {
				return nil, buf, false
			}
			nextCap := min(max(len(buf)*2, contentReadBufDefaultCap), maxSize+1)
			nb := make([]byte, nextCap)
			copy(nb, buf[:n])
			buf = nb
		}
		nr, rerr := f.Read(buf[n:])
		n += nr
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, buf, false
		}
	}
	if n == 0 || n > maxSize {
		return nil, buf, false
	}
	return buf[:n], buf, true
}

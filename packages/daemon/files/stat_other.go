//go:build !darwin && !linux

package files

import (
	"io"
	"os"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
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

func listDirEntries(dir, dirRel string, states gitStates) ([]protocol.FileEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.FileEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if hiddenEntries[name] {
			continue
		}
		full := joinChildPath(dir, name)
		childRel := name
		if dirRel != "" {
			childRel = dirRel + "/" + name
		}
		isDir := e.IsDir()
		state := states.of(childRel, isDir)
		if isDir {
			for {
				innerName, hasOnly := onlyFolderDir(full)
				if !hasOnly {
					break
				}
				name += "/" + innerName
				if childRel == "" {
					childRel = innerName
				} else {
					childRel += "/" + innerName
				}
				full = joinChildPath(full, innerName)
			}
		}
		fe := protocol.FileEntry{
			Name:     name,
			Path:     childRel,
			IsDir:    isDir,
			GitState: state,
		}
		if meta := fastLstat(full); meta.exists {
			fe.Size = meta.size
			fe.ModTime = time.Unix(0, meta.modNano).UTC()
		}
		out = append(out, fe)
	}
	return out, nil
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

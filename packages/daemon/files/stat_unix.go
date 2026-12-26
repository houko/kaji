//go:build darwin || linux

package files

import (
	"os"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sys/unix"
)

type fastFileMeta struct {
	exists  bool
	isDir   bool
	size    int64
	modNano int64
}

var listDirentBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 32*1024)
		return &b
	},
}

func isDotOrDotDot(name []byte) bool {
	if len(name) == 1 && name[0] == '.' {
		return true
	}
	return len(name) == 2 && name[0] == '.' && name[1] == '.'
}

func openDirReadOnly(path string) (int, error) {
	for {
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

func readDirentUnix(fd int, buf []byte) (int, error) {
	for {
		n, err := unix.ReadDirent(fd, buf)
		if err != unix.EINTR {
			return n, err
		}
	}
}

type nameArena struct {
	slab []byte
}

func (a *nameArena) allocBytes(b []byte) string {
	n := len(b)
	if n == 0 {
		return ""
	}
	if cap(a.slab)-len(a.slab) < n {
		a.slab = make([]byte, 0, max(4096, n))
	}
	start := len(a.slab)
	a.slab = append(a.slab, b...)
	return unsafe.String(unsafe.SliceData(a.slab[start:]), n)
}

func (a *nameArena) allocJoinSlash(prefix string, name []byte) string {
	n := len(prefix) + 1 + len(name)
	if cap(a.slab)-len(a.slab) < n {
		a.slab = make([]byte, 0, max(4096, n))
	}
	start := len(a.slab)
	a.slab = append(a.slab, prefix...)
	a.slab = append(a.slab, '/')
	a.slab = append(a.slab, name...)
	return unsafe.String(unsafe.SliceData(a.slab[start:]), n)
}

func openAtDirReadOnly(dirFD int, name string) (int, error) {
	for {
		fd, err := unix.Openat(dirFD, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

// onlyFolderDirFD returns the name of the single visible subdirectory inside open directory fd, or ("", false),
// using a stack candidate buffer so non-collapsible directories perform zero heap allocations.
func onlyFolderDirFD(fd int) (string, bool) {
	var buf [4096]byte
	var onlyBuf [256]byte
	var onlyLen int
	var onlyOverflow string
	hasOnly := false
	var st unix.Stat_t
	for {
		n, rerr := readDirentUnix(fd, buf[:])
		if rerr != nil || n <= 0 {
			break
		}
		for off := 0; off < n; {
			ino, nameBytes, dType, reclen, ok := parseNextDirent(buf[off:n])
			if !ok {
				break
			}
			off += reclen
			if ino == 0 || len(nameBytes) == 0 || isDotOrDotDot(nameBytes) {
				continue
			}
			tmpName := unsafe.String(unsafe.SliceData(nameBytes), len(nameBytes))
			if hiddenEntries[tmpName] {
				continue
			}
			if hasOnly {
				return "", false
			}
			isDir := dType == unix.DT_DIR
			if dType == unix.DT_UNKNOWN {
				if fstatatNoFollow(fd, tmpName, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR {
					isDir = true
				}
			}
			if !isDir {
				return "", false
			}
			hasOnly = true
			if len(nameBytes) <= len(onlyBuf) {
				onlyLen = copy(onlyBuf[:], nameBytes)
			} else {
				onlyOverflow = string(nameBytes)
			}
		}
	}
	if !hasOnly {
		return "", false
	}
	if onlyOverflow != "" {
		return onlyOverflow, true
	}
	return string(onlyBuf[:onlyLen]), true
}

// collapseAndStatDir opens dirName relative to dirFD, collapses single-child directory chains using
// chained openat FDs (zero full-path joins), and stats the final directory via fstat on the open FD.
func collapseAndStatDir(dirFD int, name, childRel string) (outName, outRel string, size, modNano int64, hasStat bool) {
	outName, outRel = name, childRel
	curFD, err := openAtDirReadOnly(dirFD, name)
	if err != nil {
		var st unix.Stat_t
		if fstatatNoFollow(dirFD, name, &st) == nil {
			return outName, outRel, st.Size, st.Mtim.Nano(), true
		}
		return outName, outRel, 0, 0, false
	}
	for {
		innerName, hasOnly := onlyFolderDirFD(curFD)
		if !hasOnly {
			break
		}
		nextFD, nerr := openAtDirReadOnly(curFD, innerName)
		outName += "/" + innerName
		if outRel == "" {
			outRel = innerName
		} else {
			outRel += "/" + innerName
		}
		if nerr != nil {
			_ = unix.Close(curFD)
			return outName, outRel, 0, 0, false
		}
		_ = unix.Close(curFD)
		curFD = nextFD
	}
	var st unix.Stat_t
	ok := unix.Fstat(curFD, &st) == nil
	_ = unix.Close(curFD)
	if ok {
		return outName, outRel, st.Size, st.Mtim.Nano(), true
	}
	return outName, outRel, 0, 0, false
}

type rawDirItem struct {
	name     string
	childRel string
	dType    uint8
}

func fillDirEntriesRange(dirFD int, states gitStates, items []rawDirItem, out []protocol.FileEntry) {
	var st unix.Stat_t
	for i := range items {
		it := items[i]
		switch it.dType {
		case unix.DT_DIR:
			// The outermost folder's mark covers the whole row: only it counts a file deleted beside a folder below.
			state := states.of(it.childRel, true)
			name, childRel, sz, modNano, hasStat := collapseAndStatDir(dirFD, it.name, it.childRel)
			fe := protocol.FileEntry{
				Name:     name,
				Path:     childRel,
				IsDir:    true,
				GitState: state,
			}
			if hasStat {
				fe.Size = sz
				fe.ModTime = time.Unix(0, modNano).UTC()
			}
			out[i] = fe

		case unix.DT_REG:
			fe := protocol.FileEntry{
				Name:     it.name,
				Path:     it.childRel,
				IsDir:    false,
				GitState: states.of(it.childRel, false),
			}
			if fstatatNoFollow(dirFD, it.name, &st) == nil {
				fe.Size = st.Size
				fe.ModTime = time.Unix(0, st.Mtim.Nano()).UTC()
			}
			out[i] = fe

		default:
			hasStat := fstatatNoFollow(dirFD, it.name, &st) == nil
			isDir := hasStat && st.Mode&unix.S_IFMT == unix.S_IFDIR
			state := states.of(it.childRel, isDir)
			if isDir {
				name, childRel, sz, modNano, ok := collapseAndStatDir(dirFD, it.name, it.childRel)
				fe := protocol.FileEntry{
					Name:     name,
					Path:     childRel,
					IsDir:    true,
					GitState: state,
				}
				if ok {
					fe.Size = sz
					fe.ModTime = time.Unix(0, modNano).UTC()
				}
				out[i] = fe
			} else {
				fe := protocol.FileEntry{
					Name:     it.name,
					Path:     it.childRel,
					IsDir:    false,
					GitState: state,
				}
				if hasStat {
					fe.Size = st.Size
					fe.ModTime = time.Unix(0, st.Mtim.Nano()).UTC()
				}
				out[i] = fe
			}
		}
	}
}

func fillDirEntriesWorker(wg *sync.WaitGroup, dirFD int, states gitStates, items []rawDirItem, out []protocol.FileEntry) {
	defer wg.Done()
	fillDirEntriesRange(dirFD, states, items, out)
}

// listDirEntries reads dir via unix.ReadDirent and stats entries relative to dirFD via fstatat/openat,
// fanning out independent fstatat calls across workers on larger directories while avoiding os.ReadDir's
// allocations and redundant sort.
func listDirEntries(dir, dirRel string, states gitStates) ([]protocol.FileEntry, error) {
	dirFD, err := openDirReadOnly(dir)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: dir, Err: err}
	}
	defer unix.Close(dirFD)

	bp := listDirentBufPool.Get().(*[]byte)
	buf := *bp
	defer listDirentBufPool.Put(bp)

	var rawStack [128]rawDirItem
	items := rawStack[:0]
	var arena nameArena
	for {
		n, rerr := readDirentUnix(dirFD, buf)
		if rerr != nil {
			return nil, &os.PathError{Op: "readdirent", Path: dir, Err: rerr}
		}
		if n <= 0 {
			break
		}
		for off := 0; off < n; {
			ino, nameBytes, dType, reclen, ok := parseNextDirent(buf[off:n])
			if !ok {
				break
			}
			off += reclen
			if ino == 0 || len(nameBytes) == 0 || isDotOrDotDot(nameBytes) {
				continue
			}
			tmpName := unsafe.String(unsafe.SliceData(nameBytes), len(nameBytes))
			if hiddenEntries[tmpName] {
				continue
			}
			name := arena.allocBytes(nameBytes)
			childRel := name
			if dirRel != "" {
				childRel = arena.allocJoinSlash(dirRel, nameBytes)
			}
			items = append(items, rawDirItem{name: name, childRel: childRel, dType: dType})
		}
	}

	out := make([]protocol.FileEntry, len(items))
	if len(items) >= 16 && runtime.GOMAXPROCS(0) > 1 {
		workers := min(8, runtime.GOMAXPROCS(0))
		if workers > len(items)/4 {
			workers = max(1, len(items)/4)
		}
		chunk := (len(items) + workers - 1) / workers
		var wg sync.WaitGroup
		for w := 1; w < workers; w++ {
			start := w * chunk
			if start >= len(items) {
				break
			}
			end := min(start+chunk, len(items))
			wg.Add(1)
			go fillDirEntriesWorker(&wg, dirFD, states, items[start:end], out[start:end])
		}
		firstEnd := min(chunk, len(items))
		fillDirEntriesRange(dirFD, states, items[:firstEnd], out[:firstEnd])
		wg.Wait()
	} else {
		fillDirEntriesRange(dirFD, states, items, out)
	}
	return out, nil
}

// readRegularFileForSearch opens, fstats, and reads a regular file <= maxSize bytes
// directly via unix syscalls, avoiding os.File / poll.FD / finalizer / os.fileStat allocations.
func readRegularFileForSearch(path string, buf []byte, maxSize int) (data []byte, outBuf []byte, ok bool) {
	fd, err := openAtReadOnly(unix.AT_FDCWD, path)
	if err != nil {
		return nil, buf, false
	}
	defer unix.Close(fd)

	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size <= 0 || st.Size > int64(maxSize) {
		return nil, buf, false
	}

	targetSize := int(st.Size)
	need := targetSize + 1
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
		nr, rerr := unix.Read(fd, buf[n:])
		if rerr == unix.EINTR {
			continue
		}
		if rerr != nil {
			return nil, buf, false
		}
		if nr == 0 {
			break
		}
		n += nr
		// When we asked for more than st.Size bytes and received exactly st.Size on a regular file,
		// the kernel already read to EOF in one syscall, avoiding a redundant second read() returning 0.
		if n == targetSize && len(buf) > targetSize {
			break
		}
	}
	if n == 0 || n > maxSize {
		return nil, buf, false
	}
	return buf[:n], buf, true
}

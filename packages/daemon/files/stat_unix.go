//go:build darwin || linux

package files

import (
	"os"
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

// onlyFolderDirUnix returns the name of the single visible subdirectory inside full, or ("", false),
// using unix.Open + ReadDirent with a stack buffer to avoid *os.File/finalizer/[]os.DirEntry allocations.
func onlyFolderDirUnix(full string) (string, bool) {
	fd, err := openDirReadOnly(full)
	if err != nil {
		return "", false
	}
	defer unix.Close(fd)

	var buf [4096]byte
	var onlyName string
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
			if onlyName != "" {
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
			onlyName = string(nameBytes)
		}
	}
	if onlyName == "" {
		return "", false
	}
	return onlyName, true
}

// listDirEntries reads dir via unix.ReadDirent and stats entries relative to dirFD via fstatat,
// avoiding os.unixDirent allocations, os.ReadDir's redundant sort, and per-file full-path joins.
func listDirEntries(dir, dirRel string, states gitStates) ([]protocol.FileEntry, error) {
	dirFD, err := openDirReadOnly(dir)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: dir, Err: err}
	}
	defer unix.Close(dirFD)

	bp := listDirentBufPool.Get().(*[]byte)
	buf := *bp
	defer listDirentBufPool.Put(bp)

	out := make([]protocol.FileEntry, 0, 64)
	var arena nameArena
	var st unix.Stat_t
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

			switch dType {
			case unix.DT_DIR:
				// The outermost folder's mark covers the whole row: only it counts a file deleted beside a folder below.
				state := states.of(childRel, true)
				full := joinChildPath(dir, name)
				collapsed := false
				for {
					innerName, hasOnly := onlyFolderDirUnix(full)
					if !hasOnly {
						break
					}
					collapsed = true
					name += "/" + innerName
					if childRel == "" {
						childRel = innerName
					} else {
						childRel += "/" + innerName
					}
					full = joinChildPath(full, innerName)
				}
				fe := protocol.FileEntry{
					Name:     name,
					Path:     childRel,
					IsDir:    true,
					GitState: state,
				}
				if !collapsed {
					if fstatatNoFollow(dirFD, name, &st) == nil {
						fe.Size = st.Size
						fe.ModTime = time.Unix(0, st.Mtim.Nano()).UTC()
					}
				} else if meta := fastLstat(full); meta.exists {
					fe.Size = meta.size
					fe.ModTime = time.Unix(0, meta.modNano).UTC()
				}
				out = append(out, fe)

			case unix.DT_REG:
				fe := protocol.FileEntry{
					Name:     name,
					Path:     childRel,
					IsDir:    false,
					GitState: states.of(childRel, false),
				}
				if fstatatNoFollow(dirFD, name, &st) == nil {
					fe.Size = st.Size
					fe.ModTime = time.Unix(0, st.Mtim.Nano()).UTC()
				}
				out = append(out, fe)

			default:
				hasStat := fstatatNoFollow(dirFD, name, &st) == nil
				isDir := hasStat && st.Mode&unix.S_IFMT == unix.S_IFDIR
				state := states.of(childRel, isDir)
				collapsed := false
				var full string
				if isDir {
					full = joinChildPath(dir, name)
					for {
						innerName, hasOnly := onlyFolderDirUnix(full)
						if !hasOnly {
							break
						}
						collapsed = true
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
				if collapsed {
					if meta := fastLstat(full); meta.exists {
						fe.Size = meta.size
						fe.ModTime = time.Unix(0, meta.modNano).UTC()
					}
				} else if hasStat {
					fe.Size = st.Size
					fe.ModTime = time.Unix(0, st.Mtim.Nano()).UTC()
				}
				out = append(out, fe)
			}
		}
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

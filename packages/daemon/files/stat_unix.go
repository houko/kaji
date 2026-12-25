//go:build darwin || linux

package files

import "golang.org/x/sys/unix"

type fastFileMeta struct {
	exists  bool
	isDir   bool
	size    int64
	modNano int64
}

func fastStat(path string) fastFileMeta {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		isDir:   st.Mode&unix.S_IFMT == unix.S_IFDIR,
		size:    st.Size,
		modNano: st.Mtim.Nano(),
	}
}

func fastLstat(path string) fastFileMeta {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		isDir:   st.Mode&unix.S_IFMT == unix.S_IFDIR,
		size:    st.Size,
		modNano: st.Mtim.Nano(),
	}
}

// readRegularFileForSearch opens, fstats, and reads a regular file <= maxSize bytes
// directly via unix syscalls, avoiding os.File / poll.FD / finalizer / os.fileStat allocations.
func readRegularFileForSearch(path string, buf []byte, maxSize int) (data []byte, outBuf []byte, ok bool) {
	var fd int
	var err error
	for {
		fd, err = unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != unix.EINTR {
			break
		}
	}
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

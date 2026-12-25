//go:build !js && !windows

package hub

import (
	"encoding/hex"
	"os"
	"syscall"
)

// sameDisk reports whether two paths are on one file system. What does not exist would be on its parent's.
func sameDisk(a, b string) bool {
	var one, two syscall.Stat_t
	if err := syscall.Stat(a, &one); err != nil {
		return true
	}
	if err := syscall.Stat(b, &two); err != nil {
		return true
	}
	return one.Dev == two.Dev
}

func diskDeviceID(path string) (uint64, bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return 0, false
	}
	return uint64(st.Dev), true
}

// hashRegularFileFast opens path via raw syscall.Open, stats via syscall.Fstat, and hashes using w to avoid *os.File / finalizer / poll.FD and digest heap allocations per file.
func hashRegularFileFast(path string, w *hashWorker, arena *stringArena) (size int64, mode uint32, modTime int64, sum string, isReg bool, usedFast bool, err error) {
	var fd int
	for {
		fd, err = syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return 0, 0, 0, "", false, true, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer syscall.Close(fd)

	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return 0, 0, 0, "", false, true, &os.PathError{Op: "fstat", Path: path, Err: err}
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return 0, 0, 0, "", false, true, nil
	}
	w.h.Reset()
	for {
		n, rerr := syscall.Read(fd, w.buf)
		if n > 0 {
			_, _ = w.h.Write(w.buf[:n])
			continue
		}
		if rerr == syscall.EINTR {
			continue
		}
		if rerr != nil {
			return 0, 0, 0, "", true, true, &os.PathError{Op: "read", Path: path, Err: rerr}
		}
		break
	}
	w.h.Sum(w.digest[:0])
	hex.Encode(w.hexBuf[:], w.digest[:])
	return st.Size, uint32(st.Mode) & 0o777, statMtimeSec(&st), arena.intern(w.hexBuf[:]), true, true, nil
}

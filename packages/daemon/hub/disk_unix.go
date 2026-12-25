//go:build !js && !windows

package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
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

// hashRegularFileFast opens path via raw syscall.Open, stats via syscall.Fstat, and hashes using buf to avoid *os.File / finalizer / poll.FD allocations per file.
func hashRegularFileFast(path string, h hash.Hash, buf []byte, arena *stringArena) (size int64, mode uint32, modTime int64, sum string, isReg bool, usedFast bool, err error) {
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
	h.Reset()
	for {
		n, rerr := syscall.Read(fd, buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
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
	var digest [sha256.Size]byte
	h.Sum(digest[:0])
	var hexBuf [sha256.Size * 2]byte
	hex.Encode(hexBuf[:], digest[:])
	return st.Size, uint32(st.Mode) & 0o777, statMtimeSec(&st), arena.intern(hexBuf[:]), true, true, nil
}

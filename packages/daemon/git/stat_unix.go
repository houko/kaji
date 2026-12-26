//go:build darwin || linux

package git

import "golang.org/x/sys/unix"

type fastFileMeta struct {
	exists  bool
	size    int64
	modNano int64
}

type fastFileIdentity struct {
	exists   bool
	isDir    bool
	dev      uint64
	ino      uint64
	size     int64
	modNano  int64
	ctimNano int64
}

func (a fastFileIdentity) sameFile(b fastFileIdentity) bool {
	return a.exists && b.exists && a.dev == b.dev && a.ino == b.ino
}

func (a fastFileIdentity) sameVersion(b fastFileIdentity) bool {
	return a.exists && b.exists && !a.isDir && !b.isDir &&
		a.dev == b.dev && a.ino == b.ino && a.size == b.size &&
		a.modNano == b.modNano && a.ctimNano == b.ctimNano
}

func (a fastFileIdentity) sameDirVersion(b fastFileIdentity) bool {
	return a.exists && b.exists && a.isDir && b.isDir &&
		a.dev == b.dev && a.ino == b.ino && a.size == b.size &&
		a.modNano == b.modNano && a.ctimNano == b.ctimNano
}

func fastStat(path string) fastFileMeta {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return fastFileMeta{}
	}
	return fastFileMeta{
		exists:  true,
		size:    st.Size,
		modNano: st.Mtim.Nano(),
	}
}

func fastStatIdentity(path string) fastFileIdentity {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return fastFileIdentity{}
	}
	return fastFileIdentity{
		exists:   true,
		isDir:    (st.Mode & unix.S_IFMT) == unix.S_IFDIR,
		dev:      uint64(st.Dev),
		ino:      uint64(st.Ino),
		size:     st.Size,
		modNano:  st.Mtim.Nano(),
		ctimNano: st.Ctim.Nano(),
	}
}

func fastLstatIdentity(path string) (fastFileIdentity, bool) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		if err == unix.ENOENT || err == unix.ENOTDIR {
			return fastFileIdentity{}, true
		}
		return fastFileIdentity{}, false
	}
	return fastFileIdentity{
		exists:   true,
		isDir:    (st.Mode & unix.S_IFMT) == unix.S_IFDIR,
		dev:      uint64(st.Dev),
		ino:      uint64(st.Ino),
		size:     st.Size,
		modNano:  st.Mtim.Nano(),
		ctimNano: st.Ctim.Nano(),
	}, false
}

// readSmallFile reads a small file (such as .git/HEAD or a loose ref) directly into buf
// without allocating an os.File or calling fstat. Returns (n, true, false) on success,
// (0, false, true) when the file does not exist, or (0, false, false) on other errors or overflow.
func readSmallFile(path string, buf []byte) (n int, ok bool, notExist bool) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, false, err == unix.ENOENT || err == unix.ENOTDIR
	}
	total := 0
	for total < len(buf) {
		k, rerr := unix.Read(fd, buf[total:])
		if k > 0 {
			total += k
		}
		if k == 0 {
			_ = unix.Close(fd)
			return total, true, false
		}
		if rerr != nil {
			if rerr == unix.EINTR {
				continue
			}
			_ = unix.Close(fd)
			return 0, false, false
		}
	}
	// Check whether more bytes remain beyond buf.
	var extra [1]byte
	for {
		k, rerr := unix.Read(fd, extra[:])
		if rerr == unix.EINTR {
			continue
		}
		_ = unix.Close(fd)
		if k == 0 && rerr == nil {
			return total, true, false
		}
		return 0, false, false
	}
}

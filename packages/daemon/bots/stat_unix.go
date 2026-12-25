//go:build unix

package bots

import (
	"time"

	"golang.org/x/sys/unix"
)

type fileFingerprint struct {
	path    string
	exists  bool
	isDir   bool
	dev     uint64
	ino     uint64
	size    int64
	modSec  int64
	modNsec int64
}

func statFingerprint(path string) fileFingerprint {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return fileFingerprint{path: path}
	}
	return fileFingerprint{
		path:    path,
		exists:  true,
		isDir:   (st.Mode & unix.S_IFMT) == unix.S_IFDIR,
		dev:     uint64(st.Dev),
		ino:     uint64(st.Ino),
		size:    st.Size,
		modSec:  int64(st.Mtim.Sec),
		modNsec: int64(st.Mtim.Nsec),
	}
}

func (fp fileFingerprint) valid() bool {
	var st unix.Stat_t
	if err := unix.Stat(fp.path, &st); err != nil {
		return !fp.exists
	}
	if !fp.exists {
		return false
	}
	return fp.dev == uint64(st.Dev) &&
		fp.ino == uint64(st.Ino) &&
		fp.size == st.Size &&
		fp.modSec == int64(st.Mtim.Sec) &&
		fp.modNsec == int64(st.Mtim.Nsec) &&
		fp.isDir == ((st.Mode&unix.S_IFMT) == unix.S_IFDIR)
}

func (fp fileFingerprint) isDirectory() bool     { return fp.isDir }
func (fp fileFingerprint) fileSize() int64       { return fp.size }
func (fp fileFingerprint) modTimeUTC() time.Time { return time.Unix(fp.modSec, fp.modNsec).UTC() }

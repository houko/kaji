//go:build linux

package worktree

import (
	"bytes"
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	direntInoOff    = int(unsafe.Offsetof(unix.Dirent{}.Ino))
	direntReclenOff = int(unsafe.Offsetof(unix.Dirent{}.Reclen))
	direntTypeOff   = int(unsafe.Offsetof(unix.Dirent{}.Type))
	direntNameOff   = int(unsafe.Offsetof(unix.Dirent{}.Name))
)

func parseNextDirent(buf []byte) (ino uint64, name []byte, dType uint8, reclen int, ok bool) {
	if len(buf) < direntNameOff {
		return 0, nil, 0, 0, false
	}
	reclen = int(binary.NativeEndian.Uint16(buf[direntReclenOff:]))
	if reclen <= 0 || reclen > len(buf) || direntNameOff >= reclen {
		return 0, nil, 0, 0, false
	}
	ino = binary.NativeEndian.Uint64(buf[direntInoOff:])
	dType = buf[direntTypeOff]
	raw := buf[direntNameOff:reclen]
	if z := bytes.IndexByte(raw, 0); z >= 0 {
		raw = raw[:z]
	}
	return ino, raw, dType, reclen, true
}

//go:build darwin

package worktree

import (
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	direntInoOff    = int(unsafe.Offsetof(unix.Dirent{}.Ino))
	direntReclenOff = int(unsafe.Offsetof(unix.Dirent{}.Reclen))
	direntNamlenOff = int(unsafe.Offsetof(unix.Dirent{}.Namlen))
	direntTypeOff   = int(unsafe.Offsetof(unix.Dirent{}.Type))
	direntNameOff   = int(unsafe.Offsetof(unix.Dirent{}.Name))
)

func parseNextDirent(buf []byte) (ino uint64, name []byte, dType uint8, reclen int, ok bool) {
	if len(buf) < direntNameOff {
		return 0, nil, 0, 0, false
	}
	reclen = int(binary.NativeEndian.Uint16(buf[direntReclenOff:]))
	if reclen <= 0 || reclen > len(buf) {
		return 0, nil, 0, 0, false
	}
	ino = binary.NativeEndian.Uint64(buf[direntInoOff:])
	namlen := int(binary.NativeEndian.Uint16(buf[direntNamlenOff:]))
	if direntNameOff+namlen > reclen {
		return 0, nil, 0, 0, false
	}
	dType = buf[direntTypeOff]
	name = buf[direntNameOff : direntNameOff+namlen]
	return ino, name, dType, reclen, true
}

//go:build unix && !js

package resources

import (
	"strconv"

	"github.com/shirou/gopsutil/v4/disk"
	"golang.org/x/sys/unix"
)

// DiskUsage reports the free (available to this user) and total bytes of the filesystem holding path.
func DiskUsage(path string) (free, total uint64, err error) {
	u, err := disk.Usage(path)
	if err != nil {
		return 0, 0, err
	}
	return u.Free, u.Total, nil
}

// volumeID identifies the filesystem holding path, so paths on one volume are reported once.
func volumeID(path string) (string, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return "", err
	}
	return strconv.FormatUint(uint64(st.Dev), 10), nil
}

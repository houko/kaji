//go:build windows

package resources

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// DiskUsage reports the free (available to this user, so disk quotas count) and total bytes of the volume holding path. gopsutil's disk.Usage reports the volume's total free bytes on Windows, which ignores quotas.
func DiskUsage(path string) (free, total uint64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var avail, tot, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &tot, &totalFree); err != nil {
		return 0, 0, err
	}
	return avail, tot, nil
}

// volumeID identifies the volume holding path, so paths on one volume are reported once.
func volumeID(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return strings.ToLower(filepath.VolumeName(abs)), nil
}

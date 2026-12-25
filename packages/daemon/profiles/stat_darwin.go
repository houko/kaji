//go:build darwin && !js

package profiles

import "syscall"

func statPath(path string) statFingerprint {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return statFingerprint{path: path}
	}
	return statFingerprint{
		path:    path,
		exists:  true,
		isDir:   st.Mode&syscall.S_IFMT == syscall.S_IFDIR,
		size:    st.Size,
		modTime: st.Mtimespec.Nano(),
	}
}

func checksMatch(checks []statFingerprint) bool {
	var st syscall.Stat_t
	for i := range checks {
		want := &checks[i]
		if err := syscall.Stat(want.path, &st); err != nil {
			if want.exists {
				return false
			}
			continue
		}
		isDir := st.Mode&syscall.S_IFMT == syscall.S_IFDIR
		if !want.exists || isDir != want.isDir || st.Mtimespec.Nano() != want.modTime {
			return false
		}
		if !want.isDir && st.Size != want.size {
			return false
		}
	}
	return true
}

//go:build !darwin && !linux && !js

package profiles

import "os"

func statPath(path string) statFingerprint {
	info, err := os.Stat(path)
	if err != nil {
		return statFingerprint{path: path}
	}
	return statFingerprint{
		path:    path,
		exists:  true,
		isDir:   info.IsDir(),
		size:    info.Size(),
		modTime: info.ModTime().UnixNano(),
	}
}

func checksMatch(checks []statFingerprint) bool {
	for i := range checks {
		want := &checks[i]
		info, err := os.Stat(want.path)
		if err != nil {
			if want.exists {
				return false
			}
			continue
		}
		if !want.exists || info.IsDir() != want.isDir || info.ModTime().UnixNano() != want.modTime {
			return false
		}
		if !want.isDir && info.Size() != want.size {
			return false
		}
	}
	return true
}

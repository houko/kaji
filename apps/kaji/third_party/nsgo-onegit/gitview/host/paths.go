package host

import (
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// The functions below work like their path/filepath namesakes for a host
// whose OS is goos, which may differ from the local one: a Windows host's
// paths use backslashes and volume names, any other host's slashes. On
// Windows they cover drive and UNC paths, not device paths such as \\?\C:\.

// localOS picks path/filepath itself for the local OS; tests clear it to
// check the portable versions against path/filepath.
var localOS = runtime.GOOS

// Join joins path elements as filepath.Join does on goos.
func Join(goos string, elem ...string) string {
	switch {
	case goos == localOS:
		return filepath.Join(elem...)
	case goos == "windows":
		var b strings.Builder
		var last byte
		for _, e := range elem {
			switch {
			case b.Len() == 0:
			case isWinSep(last):
				e = strings.TrimLeft(e, `/\`)
			case last == ':':
				// C: and f join as C:f, relative to the drive's directory.
			default:
				b.WriteByte('\\')
				last = '\\'
			}
			if e != "" {
				b.WriteString(e)
				last = e[len(e)-1]
			}
		}
		if b.Len() == 0 {
			return ""
		}
		return winClean(b.String())
	default:
		return path.Join(elem...)
	}
}

// Clean returns the shortest equivalent path as filepath.Clean does on goos.
func Clean(goos, p string) string {
	switch {
	case goos == localOS:
		return filepath.Clean(p)
	case goos == "windows":
		return winClean(p)
	default:
		return path.Clean(p)
	}
}

// Dir returns all but the last element of p as filepath.Dir does on goos.
func Dir(goos, p string) string {
	switch {
	case goos == localOS:
		return filepath.Dir(p)
	case goos == "windows":
		vol := p[:winVolumeLen(p)]
		i := len(p) - 1
		for i >= len(vol) && !isWinSep(p[i]) {
			i--
		}
		dir := winCleanRest(p[len(vol) : i+1])
		if dir == "." && len(vol) > 2 {
			return winFromSlash(vol)
		}
		return winFromSlash(vol) + dir
	default:
		return path.Dir(p)
	}
}

// Base returns the last element of p as filepath.Base does on goos.
func Base(goos, p string) string {
	switch {
	case goos == localOS:
		return filepath.Base(p)
	case goos == "windows":
		if p == "" {
			return "."
		}
		for len(p) > 0 && isWinSep(p[len(p)-1]) {
			p = p[:len(p)-1]
		}
		p = p[winVolumeLen(p):]
		i := len(p) - 1
		for i >= 0 && !isWinSep(p[i]) {
			i--
		}
		if i >= 0 {
			p = p[i+1:]
		}
		if p == "" {
			return `\`
		}
		return p
	default:
		return path.Base(p)
	}
}

// IsAbs reports whether p is absolute as filepath.IsAbs does on goos.
func IsAbs(goos, p string) bool {
	switch {
	case goos == localOS:
		return filepath.IsAbs(p)
	case goos == "windows":
		n := winVolumeLen(p)
		if n == 0 {
			return false
		}
		if n > 2 {
			return true
		}
		return len(p) > n && isWinSep(p[n])
	default:
		return path.IsAbs(p)
	}
}

// FromSlash replaces each slash in p with goos's separator.
func FromSlash(goos, p string) string {
	if goos == "windows" {
		return winFromSlash(p)
	}
	return p
}

// ToSlash replaces each of goos's separators in p with a slash.
func ToSlash(goos, p string) string {
	if goos == "windows" {
		return strings.ReplaceAll(p, `\`, "/")
	}
	return p
}

func isWinSep(c byte) bool { return c == '/' || c == '\\' }

func winFromSlash(p string) string { return strings.ReplaceAll(p, "/", `\`) }

// winVolumeLen returns the length of p's drive letter, "C:", or UNC share,
// `\\host\share`.
func winVolumeLen(p string) int {
	if len(p) >= 2 && p[1] == ':' && ('a' <= p[0]|0x20 && p[0]|0x20 <= 'z') {
		return 2
	}
	if len(p) < 5 || !isWinSep(p[0]) || !isWinSep(p[1]) || isWinSep(p[2]) {
		return 0
	}
	i := 3
	for i < len(p) && !isWinSep(p[i]) {
		i++
	}
	if i+1 >= len(p) || isWinSep(p[i+1]) {
		return 0
	}
	i++
	for i < len(p) && !isWinSep(p[i]) {
		i++
	}
	return i
}

func winClean(p string) string {
	n := winVolumeLen(p)
	vol, rest := winFromSlash(p[:n]), p[n:]
	if rest == "" && n > 2 {
		return vol
	}
	return vol + winCleanRest(rest)
}

// winCleanRest cleans a path without a volume name.
func winCleanRest(p string) string {
	if p == "" {
		return "."
	}
	return winFromSlash(path.Clean(strings.ReplaceAll(p, `\`, "/")))
}

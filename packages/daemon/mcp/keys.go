//go:build !js

package mcp

import (
	"strconv"
	"strings"
)

// xterm sequences for named keys (normal cursor-key mode). CSI keys carry a final byte; tilde keys a number.
var (
	csiKeys = map[string]byte{
		"Up": 'A', "Down": 'B', "Right": 'C', "Left": 'D', "Home": 'H', "End": 'F',
	}
	tildeKeys = map[string]int{
		"Insert": 2, "Delete": 3, "PageUp": 5, "PageDown": 6,
		"F5": 15, "F6": 17, "F7": 18, "F8": 19, "F9": 20, "F10": 21, "F11": 23, "F12": 24,
	}
	ss3Keys = map[string]byte{"F1": 'P', "F2": 'Q', "F3": 'R', "F4": 'S'}
)

// encodeKeyToken turns a tmux-style key token (Enter, C-c, S-Tab, C-M-Left ...) into terminal input. Text that is not a token is sent unchanged.
func encodeKeyToken(key string) string {
	var ctrl, alt, shift bool
	rest := key
	for len(rest) > 2 && rest[1] == '-' && strings.ContainsRune("CMS", rune(rest[0])) {
		switch rest[0] {
		case 'C':
			ctrl = true
		case 'M':
			alt = true
		case 'S':
			shift = true
		}
		rest = rest[2:]
	}
	if rest == "" {
		return key
	}
	mod := 1
	if shift {
		mod++
	}
	if alt {
		mod += 2
	}
	if ctrl {
		mod += 4
	}
	prefix := ""
	if alt {
		prefix = "\x1b"
	}

	if b, ok := csiKeys[rest]; ok {
		if mod == 1 {
			return "\x1b[" + string(b)
		}
		return "\x1b[1;" + strconv.Itoa(mod) + string(b)
	}
	if n, ok := tildeKeys[rest]; ok {
		if mod == 1 {
			return "\x1b[" + strconv.Itoa(n) + "~"
		}
		return "\x1b[" + strconv.Itoa(n) + ";" + strconv.Itoa(mod) + "~"
	}
	if b, ok := ss3Keys[rest]; ok {
		if mod == 1 {
			return "\x1bO" + string(b)
		}
		return "\x1b[1;" + strconv.Itoa(mod) + string(b)
	}

	var base string
	switch rest {
	case "Enter":
		base = "\r"
	case "Tab":
		if shift {
			return prefix + "\x1b[Z"
		}
		base = "\t"
	case "Escape":
		base = "\x1b"
	case "Space":
		base = " "
		if ctrl {
			return prefix + "\x00"
		}
	case "BSpace":
		base = "\x7f"
		if ctrl {
			return prefix + "\x08"
		}
	default:
		r := []rune(rest)
		if len(r) != 1 {
			if ctrl || alt || shift {
				return key
			}
			return rest
		}
		ch := r[0]
		if shift {
			ch = []rune(strings.ToUpper(string(ch)))[0]
		}
		if ctrl {
			if c, ok := controlChar(ch); ok {
				return prefix + string(c)
			}
		}
		return prefix + string(ch)
	}
	return prefix + base
}

// controlChar maps a character to its Ctrl- control code (C-a = 0x01 ... C-z = 0x1a, C-[ = ESC ...).
func controlChar(ch rune) (byte, bool) {
	switch {
	case ch >= 'a' && ch <= 'z':
		return byte(ch-'a') + 1, true
	case ch >= 'A' && ch <= 'Z':
		return byte(ch-'A') + 1, true
	case ch >= '@' && ch <= '_':
		return byte(ch - '@'), true
	case ch == '?':
		return 0x7f, true
	}
	return 0, false
}

//go:build !js

package cmdutil

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

func ShortRev(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

func Confirm(prompt string) bool {
	fmt.Fprintf(os.Stderr, "%s [y/N] ", prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func OneLine(s string, max int) string {
	if s == "" {
		return ""
	}
	// Fast path: already normalized ASCII string within max runes.
	if len(s) <= max && s[0] != ' ' && s[len(s)-1] != ' ' {
		clean := true
		prevSpace := false
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c >= utf8.RuneSelf || c < ' ' {
				clean = false
				break
			}
			if c == ' ' {
				if prevSpace {
					clean = false
					break
				}
				prevSpace = true
			} else {
				prevSpace = false
			}
		}
		if clean {
			return s
		}
	}
	var b strings.Builder
	if max > 0 {
		b.Grow(min(len(s), max+3))
	}
	runes := 0
	pendingSpace := false
	started := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if started {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			if runes >= max {
				b.WriteString("…")
				return b.String()
			}
			b.WriteByte(' ')
			runes++
			pendingSpace = false
		}
		if runes >= max {
			b.WriteString("…")
			return b.String()
		}
		b.WriteRune(r)
		runes++
		started = true
	}
	return b.String()
}

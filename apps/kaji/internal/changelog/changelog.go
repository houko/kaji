// Package changelog carries the app's release notes, embedded at build time, and parses them into releases for the what's-new sheet (Paseo changelog/internal/parse-changelog.ts).
package changelog

import (
	_ "embed"
	"regexp"
	"strings"
)

//go:embed CHANGELOG.md
var source string

// Section is a "###" heading and the markdown under it.
type Section struct {
	Title string
	Body  string
}

// Release is a "##" heading: its version, the date after it, the markdown before its first section and its sections.
type Release struct {
	Version    string
	Date       string
	Highlights string
	Sections   []Section
}

var (
	releaseHeading = regexp.MustCompile(`^ {0,3}##(?:[ \t]+(.*?))?[ \t]*$`)
	sectionHeading = regexp.MustCompile(`^ {0,3}###(?:[ \t]+(.*?))?[ \t]*$`)
	fenceOpen      = regexp.MustCompile("^\\s*(`{3,}|~{3,})")
	markdownLink   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	dashedDate     = regexp.MustCompile(`^(.*?)\s+[-–—]\s+(.+)$`)
	parenDate      = regexp.MustCompile(`^(.*?)\s*\((.+)\)$`)
)

// Releases returns the embedded changelog's releases, newest first as the document lists them.
func Releases() []Release { return Parse(source) }

// Latest returns the newest release's version, or "" when there is none.
func Latest() string {
	if r := Releases(); len(r) > 0 {
		return r[0].Version
	}
	return ""
}

// Parse reads a CHANGELOG.md: a "##" heading starts a release and a "###" heading a section in it; everything else is carried through verbatim. Fenced code is tracked so a heading-like line inside it stays text.
func Parse(doc string) []Release {
	var out []Release
	var cur *Release
	var sec *Section
	var lines []string
	fence := ""
	flush := func() {
		if cur == nil {
			lines = nil
			return
		}
		body := strings.Trim(strings.Join(lines, "\n"), "\n")
		if sec != nil {
			sec.Body = body
			cur.Sections = append(cur.Sections, *sec)
			sec = nil
		} else {
			cur.Highlights = body
		}
		lines = nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(doc, "\r\n", "\n"), "\n") {
		if fence != "" {
			if strings.HasPrefix(strings.TrimSpace(line), fence) {
				fence = ""
			}
			lines = append(lines, line)
			continue
		}
		if m := fenceOpen.FindStringSubmatch(line); m != nil {
			fence = m[1]
			lines = append(lines, line)
			continue
		}
		if m := sectionHeading.FindStringSubmatch(line); m != nil && cur != nil {
			flush()
			sec = &Section{Title: strings.TrimSpace(m[1])}
			continue
		}
		if m := releaseHeading.FindStringSubmatch(line); m != nil {
			flush()
			if cur != nil {
				out = append(out, *cur)
			}
			version, date := splitHeading(m[1])
			cur = &Release{Version: version, Date: date}
			continue
		}
		lines = append(lines, line)
	}
	flush()
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}

func splitHeading(h string) (version, date string) {
	h = strings.TrimSpace(markdownLink.ReplaceAllString(strings.TrimSpace(h), "$1"))
	if m := dashedDate.FindStringSubmatch(h); m != nil {
		h, date = m[1], strings.TrimSpace(m[2])
	} else if m := parenDate.FindStringSubmatch(h); m != nil {
		h, date = m[1], strings.TrimSpace(m[2])
	}
	h = strings.TrimSpace(h)
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if len(h) > 1 && (h[0] == 'v' || h[0] == 'V') && h[1] >= '0' && h[1] <= '9' {
		h = h[1:]
	}
	return h, date
}

// NewerThan reports whether version a is newer than b, comparing dotted numeric parts; an empty b is older than anything.
func NewerThan(a, b string) bool {
	if b == "" {
		return a != ""
	}
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = leadingInt(pa[i])
		}
		if i < len(pb) {
			y = leadingInt(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func leadingInt(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

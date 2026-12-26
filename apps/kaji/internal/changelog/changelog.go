// Package changelog carries the app's release notes, embedded at build time, and parses them into releases for the what's-new sheet (Paseo changelog/internal/parse-changelog.ts).
package changelog

import (
	_ "embed"
	"slices"
	"strings"
	"sync"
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
	embeddedOnce     sync.Once
	embeddedReleases []Release
	embeddedLatest   string
)

func loadEmbedded() {
	embeddedOnce.Do(func() {
		embeddedReleases = Parse(source)
		if len(embeddedReleases) > 0 {
			embeddedLatest = embeddedReleases[0].Version
		}
	})
}

// Releases returns the embedded changelog's releases, newest first as the document lists them.
func Releases() []Release {
	loadEmbedded()
	return slices.Clone(embeddedReleases)
}

// Latest returns the newest release's version, or "" when there is none.
func Latest() string {
	loadEmbedded()
	return embeddedLatest
}

func trimNewlines(s string) string {
	start := 0
	for start < len(s) && s[start] == '\n' {
		start++
	}
	end := len(s)
	for end > start && s[end-1] == '\n' {
		end--
	}
	return s[start:end]
}

func flushBody(doc string, cur *Release, hasSec *bool, sec *Section, bodyStart, bodyEnd *int, bodyHasCR *bool) {
	var body string
	if *bodyStart >= 0 && *bodyEnd >= *bodyStart {
		raw := doc[*bodyStart:*bodyEnd]
		if *bodyHasCR {
			raw = strings.ReplaceAll(raw, "\r\n", "\n")
		}
		body = trimNewlines(raw)
	}
	if *hasSec {
		sec.Body = body
		if cur.Sections == nil {
			cur.Sections = make([]Section, 0, 4)
		}
		cur.Sections = append(cur.Sections, *sec)
		*hasSec = false
		*sec = Section{}
	} else {
		cur.Highlights = body
	}
	*bodyStart, *bodyEnd, *bodyHasCR = -1, -1, false
}

// Parse reads a CHANGELOG.md: a "##" heading starts a release and a "###" heading a section in it; everything else is carried through verbatim. Fenced code is tracked so a heading-like line inside it stays text.
func Parse(doc string) []Release {
	out := make([]Release, 0, 4)
	hasCur := false
	var cur Release
	hasSec := false
	var sec Section
	fence := ""
	bodyStart := -1
	bodyEnd := -1
	bodyHasCR := false

	pos := 0
	for {
		nl := strings.IndexByte(doc[pos:], '\n')
		var lineStart, lineEnd, nextPos int
		hasCR := false
		if nl < 0 {
			lineStart = pos
			lineEnd = len(doc)
			nextPos = len(doc) + 1
		} else {
			lineStart = pos
			lineEnd = pos + nl
			if lineEnd > lineStart && doc[lineEnd-1] == '\r' {
				lineEnd--
				hasCR = true
			}
			nextPos = pos + nl + 1
		}
		line := doc[lineStart:lineEnd]

		if fence != "" {
			if strings.HasPrefix(strings.TrimSpace(line), fence) {
				fence = ""
			}
			if bodyStart < 0 {
				bodyStart = lineStart
			}
			bodyEnd = lineEnd
			if hasCR {
				bodyHasCR = true
			}
		} else {
			// Fast path: body lines that cannot start a fence or heading skip all 3 matchers in one byte check.
			handled := false
			if len(line) > 0 {
				c0 := line[0]
				if c0 == '#' || c0 == ' ' || c0 == '`' || c0 == '~' || c0 == '\t' || c0 == '\f' || c0 == '\r' {
					if f, ok := matchFenceOpen(line); ok {
						fence = f
						if bodyStart < 0 {
							bodyStart = lineStart
						}
						bodyEnd = lineEnd
						if hasCR {
							bodyHasCR = true
						}
						handled = true
					} else if title, ok := matchHeading(line, 3); ok && hasCur {
						flushBody(doc, &cur, &hasSec, &sec, &bodyStart, &bodyEnd, &bodyHasCR)
						sec = Section{Title: strings.TrimSpace(title)}
						hasSec = true
						handled = true
					} else if heading, ok := matchHeading(line, 2); ok {
						if hasCur {
							flushBody(doc, &cur, &hasSec, &sec, &bodyStart, &bodyEnd, &bodyHasCR)
							out = append(out, cur)
						} else {
							bodyStart, bodyEnd, bodyHasCR = -1, -1, false
						}
						version, date := splitHeading(heading)
						cur = Release{Version: version, Date: date}
						hasCur = true
						handled = true
					}
				}
			}
			if !handled {
				if bodyStart < 0 {
					bodyStart = lineStart
				}
				bodyEnd = lineEnd
				if hasCR {
					bodyHasCR = true
				}
			}
		}

		if nl < 0 {
			break
		}
		pos = nextPos
	}
	if hasCur {
		flushBody(doc, &cur, &hasSec, &sec, &bodyStart, &bodyEnd, &bodyHasCR)
		out = append(out, cur)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isRegexSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

// matchFenceOpen matches `^\s*(`{3,}|~{3,})`.
func matchFenceOpen(line string) (string, bool) {
	i := 0
	for i < len(line) && isRegexSpace(line[i]) {
		i++
	}
	if i >= len(line) {
		return "", false
	}
	ch := line[i]
	if ch != '`' && ch != '~' {
		return "", false
	}
	j := i + 1
	for j < len(line) && line[j] == ch {
		j++
	}
	if j-i >= 3 {
		return line[i:j], true
	}
	return "", false
}

// matchHeading matches `^ {0,3}#{level}(?:[ \t]+(.*?))?[ \t]*$`.
func matchHeading(line string, level int) (string, bool) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if len(line)-i < level {
		return "", false
	}
	for k := 0; k < level; k++ {
		if line[i+k] != '#' {
			return "", false
		}
	}
	rest := line[i+level:]
	if len(rest) == 0 {
		return "", true
	}
	if rest[0] != ' ' && rest[0] != '\t' {
		return "", false
	}
	j := 1
	for j < len(rest) && (rest[j] == ' ' || rest[j] == '\t') {
		j++
	}
	end := len(rest)
	for end > j && (rest[end-1] == ' ' || rest[end-1] == '\t') {
		end--
	}
	return rest[j:end], true
}

// stripMarkdownLinks replaces `[label](url)` with `label` (matching `\[([^\]]*)\]\([^)]*\)`).
func stripMarkdownLinks(s string) string {
	if strings.IndexByte(s, '[') < 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		open := strings.IndexByte(s[i:], '[')
		if open < 0 {
			break
		}
		open += i
		closeBracket := strings.IndexByte(s[open+1:], ']')
		if closeBracket < 0 {
			break
		}
		closeBracket += open + 1
		if closeBracket+1 < len(s) && s[closeBracket+1] == '(' {
			closeParen := strings.IndexByte(s[closeBracket+2:], ')')
			if closeParen >= 0 {
				closeParen += closeBracket + 2
				if b.Cap() == 0 {
					b.Grow(len(s))
				}
				b.WriteString(s[last:open])
				b.WriteString(s[open+1 : closeBracket])
				last = closeParen + 1
				i = last
				continue
			}
		}
		i = open + 1
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// matchDashedDate matches `^(.*?)\s+[-–—]\s+(.+)$` with non-greedy prefix.
func matchDashedDate(h string) (left, right string, ok bool) {
	for i := 0; i < len(h); i++ {
		if !isRegexSpace(h[i]) {
			continue
		}
		j := i + 1
		for j < len(h) && isRegexSpace(h[j]) {
			j++
		}
		if j >= len(h) {
			break
		}
		dashLen := 0
		if h[j] == '-' {
			dashLen = 1
		} else if j+2 < len(h) && h[j] == 0xe2 && h[j+1] == 0x80 && (h[j+2] == 0x93 || h[j+2] == 0x94) {
			// U+2013 (–) or U+2014 (—)
			dashLen = 3
		}
		if dashLen == 0 {
			i = j - 1
			continue
		}
		k := j + dashLen
		if k < len(h) && isRegexSpace(h[k]) {
			for k < len(h) && isRegexSpace(h[k]) {
				k++
			}
			if k < len(h) {
				return h[:i], h[k:], true
			}
		}
		i = j + dashLen - 1
	}
	return "", "", false
}

// matchParenDate matches `^(.*?)\s*\((.+)\)$` with non-greedy prefix.
func matchParenDate(h string) (left, right string, ok bool) {
	if len(h) < 3 || h[len(h)-1] != ')' {
		return "", "", false
	}
	open := strings.IndexByte(h, '(')
	if open < 0 || open+1 >= len(h)-1 {
		return "", "", false
	}
	end := open
	for end > 0 && isRegexSpace(h[end-1]) {
		end--
	}
	return h[:end], h[open+1 : len(h)-1], true
}

func splitHeading(h string) (version, date string) {
	h = strings.TrimSpace(stripMarkdownLinks(strings.TrimSpace(h)))
	if l, r, ok := matchDashedDate(h); ok {
		h, date = l, strings.TrimSpace(r)
	} else if l, r, ok := matchParenDate(h); ok {
		h, date = l, strings.TrimSpace(r)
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
	for a != "" || b != "" {
		var pa, pb string
		if i := strings.IndexByte(a, '.'); i >= 0 {
			pa, a = a[:i], a[i+1:]
		} else {
			pa, a = a, ""
		}
		if i := strings.IndexByte(b, '.'); i >= 0 {
			pb, b = b[:i], b[i+1:]
		} else {
			pb, b = b, ""
		}
		x, y := leadingInt(pa), leadingInt(pb)
		if x != y {
			return x > y
		}
	}
	return false
}

func leadingInt(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

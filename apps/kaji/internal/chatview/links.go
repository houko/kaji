package chatview

import (
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// LinkKind is what a link in an assistant reply points at.
type LinkKind uint8

const (
	// LinkNone is nothing the chat opens: empty, or an anchor inside the reply.
	LinkNone LinkKind = iota
	// LinkExternal is a URL with a scheme (https:, mailto:) another app opens.
	LinkExternal
	// LinkFile is a file in or under the workspace.
	LinkFile
)

// Link is a classified link of an assistant reply (Paseo assistant-file-links/parse.ts).
type Link struct {
	Kind LinkKind
	// URL is an external link's URL.
	URL string
	// Path is a file link's path: relative to the workspace root when it is inside it, else as written.
	Path string
	// Place is where in the file a file link points.
	Place
}

// Place is a place in a file: a line, a column in it, or a range of them. Lines and columns count from 1 and are 0 when not named. A range ends with EndLine, and with EndColumn on it when EndColumn is named.
type Place struct {
	Line, Column, EndLine, EndColumn int
}

// String is p as it follows a path: ":12", ":12:4", ":12-20" or ":12:4-14:2", nothing without a line.
func (p Place) String() string {
	if p.Line == 0 {
		return ""
	}
	var buf [64]byte
	b := buf[:0]
	b = append(b, ':')
	b = strconv.AppendInt(b, int64(p.Line), 10)
	if p.Column != 0 {
		b = append(b, ':')
		b = strconv.AppendInt(b, int64(p.Column), 10)
	}
	if p.EndLine != 0 {
		b = append(b, '-')
		b = strconv.AppendInt(b, int64(p.EndLine), 10)
		if p.EndColumn != 0 {
			b = append(b, ':')
			b = strconv.AppendInt(b, int64(p.EndColumn), 10)
		}
	}
	return string(b)
}

func normalizePlace(line, column, endLine, endColumn int) Place {
	if line == 0 {
		return Place{}
	}
	if endLine < line || endLine == line && (endColumn == 0 || endColumn < column) {
		endLine, endColumn = 0, 0
	}
	return Place{Line: line, Column: column, EndLine: endLine, EndColumn: endColumn}
}

// parseDigitsAt parses ASCII digits from s[i:], returning (value, end, hasDigits, overflow).
func parseDigitsAt(s string, i int) (val, end int, hasDigits, overflow bool) {
	const (
		maxDiv10 = math.MaxInt / 10
		maxMod10 = math.MaxInt % 10
	)
	end = i
	for end < len(s) {
		b := s[end]
		if b < '0' || b > '9' {
			break
		}
		d := int(b - '0')
		if !overflow {
			if val > maxDiv10 || (val == maxDiv10 && d > maxMod10) {
				overflow = true
			} else {
				val = val*10 + d
			}
		}
		end++
	}
	return val, end, end > i, overflow
}

func trimSpaceFast(s string) string {
	if len(s) == 0 {
		return s
	}
	if s[0] > ' ' && s[len(s)-1] > ' ' && s[0] < 0x80 && s[len(s)-1] < 0x80 {
		return s
	}
	return strings.TrimSpace(s)
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func hasWindowsDrive(s string) bool {
	return len(s) >= 3 && isASCIIAlpha(s[0]) && s[1] == ':' && (s[2] == '/' || s[2] == '\\')
}

func hasScheme(s string) bool {
	if len(s) < 2 || !isASCIIAlpha(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		b := s[i]
		if b == ':' {
			return i+1 == len(s) || !isASCIIDigit(s[i+1])
		}
		if !(isASCIIAlpha(b) || isASCIIDigit(b) || b == '+' || b == '.' || b == '-') {
			return false
		}
	}
	return false
}

func hasFileScheme(s string) bool {
	return len(s) >= 7 && strings.EqualFold(s[:7], "file://")
}

// parseLineFragment parses `^L([0-9]+)(?:C([0-9]+))?(?:-L?([0-9]+)(?:C([0-9]+))?)?$`.
func parseLineFragment(frag string) (Place, bool) {
	if len(frag) < 2 || frag[0] != 'L' {
		return Place{}, false
	}
	var column, endLine, endColumn int
	var has, ov bool
	line, i, has, ov := parseDigitsAt(frag, 1)
	if !has {
		return Place{}, false
	}
	if i < len(frag) && frag[i] == 'C' {
		var cOv bool
		column, i, has, cOv = parseDigitsAt(frag, i+1)
		if !has {
			return Place{}, false
		}
		ov = ov || cOv
	}
	if i < len(frag) && frag[i] == '-' {
		i++
		if i < len(frag) && frag[i] == 'L' {
			i++
		}
		var eOv bool
		endLine, i, has, eOv = parseDigitsAt(frag, i)
		if !has {
			return Place{}, false
		}
		ov = ov || eOv
		if i < len(frag) && frag[i] == 'C' {
			var ecOv bool
			endColumn, i, has, ecOv = parseDigitsAt(frag, i+1)
			if !has {
				return Place{}, false
			}
			ov = ov || ecOv
		}
	}
	if i != len(frag) || ov {
		return Place{}, false
	}
	return normalizePlace(line, column, endLine, endColumn), true
}

// parseColonLine parses `^(.+?):([0-9]+)(?::([0-9]+))?(?:-([0-9]+)(?::([0-9]+))?)?$`.
func parseColonLine(p string) (string, Place, bool) {
	// Jump directly between ':' characters via SIMD IndexByte (matching lazy `.+?`).
	if len(p) < 3 {
		return "", Place{}, false
	}
	off := 1
	for off < len(p)-1 {
		rel := strings.IndexByte(p[off:len(p)-1], ':')
		if rel < 0 {
			return "", Place{}, false
		}
		i := off + rel
		off = i + 1
		var column, endLine, endColumn int
		line, j, has, ov := parseDigitsAt(p, i+1)
		if !has {
			continue
		}
		if j < len(p) && p[j] == ':' {
			var cOv bool
			column, j, has, cOv = parseDigitsAt(p, j+1)
			if !has {
				continue
			}
			ov = ov || cOv
		}
		if j < len(p) && p[j] == '-' {
			var eOv bool
			endLine, j, has, eOv = parseDigitsAt(p, j+1)
			if !has {
				continue
			}
			ov = ov || eOv
			if j < len(p) && p[j] == ':' {
				var ecOv bool
				endColumn, j, has, ecOv = parseDigitsAt(p, j+1)
				if !has {
					continue
				}
				ov = ov || ecOv
			}
		}
		if j == len(p) {
			if ov {
				return "", Place{}, false
			}
			return p[:i], normalizePlace(line, column, endLine, endColumn), true
		}
	}
	return "", Place{}, false
}

// SplitPlace splits the place off a path as text writes it: "a.go:12", "a.go:12:4-14:2" or "a.go#L12-L20". A "#" that starts no line stays in the path.
func SplitPlace(p string) (string, Place) {
	if i := strings.LastIndexByte(p, '#'); i > 0 {
		if at, ok := parseLineFragment(p[i+1:]); ok {
			return p[:i], at
		}
	}
	if base, at, ok := parseColonLine(p); ok {
		return base, at
	}
	return p, Place{}
}

// FileReference reads a path as text writes it, which unlike a link's is not percent-encoded. root is the workspace root that absolute paths inside it are made relative to.
func FileReference(p, root string) Link {
	p = trimSpaceFast(p)
	if hasFileScheme(p) {
		return ClassifyLink(p, root)
	}
	p, at := SplitPlace(p)
	if p == "" {
		return Link{}
	}
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	return Link{Kind: LinkFile, Path: relativeTo(p, root), Place: at}
}

// fileURLPath is the path of a file that p, the path of a file URL, names: "/C:/a.go" is C:/a.go.
func fileURLPath(p string) string {
	if strings.HasPrefix(p, "/") && hasWindowsDrive(p[1:]) {
		return p[1:]
	}
	return p
}

// ClassifyLink says what href, a link pressed in a reply, opens. root is the workspace root that absolute paths inside it are made relative to.
func ClassifyLink(href, root string) Link {
	href = trimSpaceFast(href)
	if href == "" || href[0] == '#' {
		return Link{}
	}
	if hasFileScheme(href) {
		rest := href[7:]
		if len(rest) > 0 && rest[0] == '/' && strings.IndexByte(rest, '%') < 0 && strings.IndexByte(rest, '?') < 0 {
			p, frag, _ := strings.Cut(rest, "#")
			at, _ := parseLineFragment(frag)
			return Link{Kind: LinkFile, Path: relativeTo(fileURLPath(p), root), Place: at}
		}
		u, err := url.Parse(href)
		if err != nil {
			return Link{}
		}
		at, _ := parseLineFragment(u.Fragment)
		return Link{Kind: LinkFile, Path: relativeTo(fileURLPath(u.Path), root), Place: at}
	}
	if hasScheme(href) && !hasWindowsDrive(href) {
		return Link{Kind: LinkExternal, URL: href}
	}
	p, frag, _ := strings.Cut(href, "#")
	at, _ := parseLineFragment(frag)
	// Markdown hrefs arrive percent-encoded.
	if strings.IndexByte(p, '%') >= 0 {
		if d, err := url.PathUnescape(p); err == nil {
			p = d
		}
	}
	if base, l, ok := parseColonLine(p); ok {
		p = base
		at = l
	}
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	if p == "" {
		return Link{}
	}
	return Link{Kind: LinkFile, Path: relativeTo(p, root), Place: at}
}

// ClassifyDocumentLink says what href, a link or image in the workspace file doc, opens. A path counts from doc's folder, or from the workspace root when it starts with a slash, as on code hosts. One that leaves the workspace opens nothing.
func ClassifyDocumentLink(href, doc, root string) Link {
	l := ClassifyLink(href, root)
	href = strings.TrimSpace(href)
	if l.Kind != LinkFile || hasWindowsDrive(href) || hasFileScheme(href) {
		return l
	}
	if strings.HasPrefix(href, "/") {
		// One inside root is relative already.
		l.Path = strings.TrimPrefix(l.Path, "/")
	} else {
		l.Path = path.Join(path.Dir(doc), l.Path)
	}
	if l.Path == ".." || strings.HasPrefix(l.Path, "../") {
		return Link{}
	}
	return l
}

func isAlreadyCleanPath(p string) bool {
	n := len(p)
	if n == 0 {
		return false
	}
	if n > 1 && p[n-1] == '/' {
		return false
	}
	if p == "." || p == ".." {
		return false
	}
	for i := 0; i < n; i++ {
		c := p[i]
		if c == '/' {
			if i+1 < n && p[i+1] == '/' {
				return false
			}
		} else if c == '.' {
			if i == 0 || p[i-1] == '/' {
				if i+1 == n || p[i+1] == '/' {
					return false
				}
				if p[i+1] == '.' && (i+2 == n || p[i+2] == '/') {
					return false
				}
			}
		}
	}
	return true
}

// relativeTo makes p relative to root when it is inside it, and cleans a relative path.
func relativeTo(p, root string) string {
	if strings.IndexByte(root, '\\') >= 0 {
		root = strings.ReplaceAll(root, "\\", "/")
	}
	root = strings.TrimRight(root, "/")
	if !isAlreadyCleanPath(p) {
		p = path.Clean(p)
	}
	windows := hasWindowsDrive(p)
	if root == "" || !windows && p[0] != '/' || len(p) < len(root) {
		return p
	}
	if head := p[:len(root)]; head != root && !(windows && strings.EqualFold(head, root)) {
		return p
	}
	if len(p) == len(root) {
		return ""
	}
	if p[len(root)] != '/' {
		return p
	}
	return p[len(root)+1:]
}

// ImageSource says where an image a reply refers to comes from: a URL the platform loads itself (remote), or a file in the workspace the daemon reads (Paseo assistant-image/file-acquisition.ts).
func ImageSource(src, root string) (remoteURL, workspacePath string) {
	src = strings.TrimSpace(src)
	switch {
	case src == "":
		return "", ""
	case len(src) >= 7 && strings.EqualFold(src[:7], "http://"),
		len(src) >= 8 && strings.EqualFold(src[:8], "https://"),
		len(src) >= 5 && strings.EqualFold(src[:5], "data:"):
		return src, ""
	}
	l := ClassifyLink(src, root)
	if l.Kind != LinkFile {
		return "", ""
	}
	return "", l.Path
}

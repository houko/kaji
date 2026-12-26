package chatview

import (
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
	at := func(line, column int) string {
		if column == 0 {
			return strconv.Itoa(line)
		}
		return strconv.Itoa(line) + ":" + strconv.Itoa(column)
	}
	out := ":" + at(p.Line, p.Column)
	if p.EndLine != 0 {
		out += "-" + at(p.EndLine, p.EndColumn)
	}
	return out
}

// newPlace is the place the digits name, empty for a part that is not there. A range that ends before it starts is the place it starts at. ok is false for a number too large to be one.
func newPlace(line, column, endLine, endColumn string) (Place, bool) {
	var p Place
	for _, part := range []struct {
		digits string
		to     *int
	}{{line, &p.Line}, {column, &p.Column}, {endLine, &p.EndLine}, {endColumn, &p.EndColumn}} {
		if part.digits == "" {
			continue
		}
		n, err := strconv.Atoi(part.digits)
		if err != nil {
			return Place{}, false
		}
		*part.to = n
	}
	if p.Line == 0 {
		return Place{}, true
	}
	if p.EndLine < p.Line || p.EndLine == p.Line && (p.EndColumn == 0 || p.EndColumn < p.Column) {
		p.EndLine, p.EndColumn = 0, 0
	}
	return p, true
}

// digitsAt returns the digits of s from i on, and where they end.
func digitsAt(s string, i int) (digits string, end int) {
	end = i
	for end < len(s) && isASCIIDigit(s[end]) {
		end++
	}
	return s[i:end], end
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
	var column, endLine, endColumn string
	line, i := digitsAt(frag, 1)
	if line == "" {
		return Place{}, false
	}
	if i < len(frag) && frag[i] == 'C' {
		if column, i = digitsAt(frag, i+1); column == "" {
			return Place{}, false
		}
	}
	if i < len(frag) && frag[i] == '-' {
		i++
		if i < len(frag) && frag[i] == 'L' {
			i++
		}
		if endLine, i = digitsAt(frag, i); endLine == "" {
			return Place{}, false
		}
		if i < len(frag) && frag[i] == 'C' {
			if endColumn, i = digitsAt(frag, i+1); endColumn == "" {
				return Place{}, false
			}
		}
	}
	if i != len(frag) {
		return Place{}, false
	}
	return newPlace(line, column, endLine, endColumn)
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
		var column, endLine, endColumn string
		line, j := digitsAt(p, i+1)
		if line == "" {
			continue
		}
		if j < len(p) && p[j] == ':' {
			if column, j = digitsAt(p, j+1); column == "" {
				continue
			}
		}
		if j < len(p) && p[j] == '-' {
			if endLine, j = digitsAt(p, j+1); endLine == "" {
				continue
			}
			if j < len(p) && p[j] == ':' {
				if endColumn, j = digitsAt(p, j+1); endColumn == "" {
					continue
				}
			}
		}
		if j == len(p) {
			at, ok := newPlace(line, column, endLine, endColumn)
			if !ok {
				return "", Place{}, false
			}
			return p[:i], at, true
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
	p = strings.TrimSpace(p)
	if hasFileScheme(p) {
		return ClassifyLink(p, root)
	}
	p, at := SplitPlace(p)
	if p == "" {
		return Link{}
	}
	return Link{Kind: LinkFile, Path: relativeTo(strings.ReplaceAll(p, "\\", "/"), root), Place: at}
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
	href = strings.TrimSpace(href)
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

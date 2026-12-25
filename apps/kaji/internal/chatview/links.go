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
	// Line is a file link's first line, 0 when it names none.
	Line int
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

// parseLineFragment parses `^L([0-9]+)(?:C[0-9]+)?(?:-L?([0-9]+)(?:C[0-9]+)?)?$`.
func parseLineFragment(frag string) (int, bool) {
	if len(frag) < 2 || frag[0] != 'L' || !isASCIIDigit(frag[1]) {
		return 0, false
	}
	i := 1
	for i < len(frag) && isASCIIDigit(frag[i]) {
		i++
	}
	firstEnd := i
	if i < len(frag) && frag[i] == 'C' {
		i++
		cStart := i
		for i < len(frag) && isASCIIDigit(frag[i]) {
			i++
		}
		if i == cStart {
			return 0, false
		}
	}
	if i < len(frag) {
		if frag[i] != '-' {
			return 0, false
		}
		i++
		if i < len(frag) && frag[i] == 'L' {
			i++
		}
		nStart := i
		for i < len(frag) && isASCIIDigit(frag[i]) {
			i++
		}
		if i == nStart {
			return 0, false
		}
		if i < len(frag) && frag[i] == 'C' {
			i++
			cStart := i
			for i < len(frag) && isASCIIDigit(frag[i]) {
				i++
			}
			if i == cStart {
				return 0, false
			}
		}
	}
	if i != len(frag) {
		return 0, false
	}
	line, err := strconv.Atoi(frag[1:firstEnd])
	return line, err == nil
}

// parseColonLine parses `^(.+?):([0-9]+)(?::[0-9]+)?(?:-([0-9]+)(?::[0-9]+)?)?$`.
func parseColonLine(p string) (string, int, bool) {
	// Jump directly between ':' characters via SIMD IndexByte (matching lazy `.+?`).
	if len(p) < 3 {
		return "", 0, false
	}
	off := 1
	for off < len(p)-1 {
		rel := strings.IndexByte(p[off:len(p)-1], ':')
		if rel < 0 {
			return "", 0, false
		}
		i := off + rel
		off = i + 1
		if !isASCIIDigit(p[i+1]) {
			continue
		}
		j := i + 1
		for j < len(p) && isASCIIDigit(p[j]) {
			j++
		}
		lineEnd := j
		if j < len(p) && p[j] == ':' {
			j++
			cStart := j
			for j < len(p) && isASCIIDigit(p[j]) {
				j++
			}
			if j == cStart {
				continue
			}
		}
		if j < len(p) && p[j] == '-' {
			j++
			rStart := j
			for j < len(p) && isASCIIDigit(p[j]) {
				j++
			}
			if j == rStart {
				continue
			}
			if j < len(p) && p[j] == ':' {
				j++
				cStart := j
				for j < len(p) && isASCIIDigit(p[j]) {
					j++
				}
				if j == cStart {
					continue
				}
			}
		}
		if j == len(p) {
			line, err := strconv.Atoi(p[i+1 : lineEnd])
			if err != nil {
				return "", 0, false
			}
			return p[:i], line, true
		}
	}
	return "", 0, false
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
			line, _ := parseLineFragment(frag)
			return Link{Kind: LinkFile, Path: relativeTo(p, root), Line: line}
		}
		u, err := url.Parse(href)
		if err != nil {
			return Link{}
		}
		p := u.Path
		line, _ := parseLineFragment(u.Fragment)
		return Link{Kind: LinkFile, Path: relativeTo(p, root), Line: line}
	}
	if hasScheme(href) && !hasWindowsDrive(href) {
		return Link{Kind: LinkExternal, URL: href}
	}
	p, frag, _ := strings.Cut(href, "#")
	line, _ := parseLineFragment(frag)
	// Markdown hrefs arrive percent-encoded.
	if strings.IndexByte(p, '%') >= 0 {
		if d, err := url.PathUnescape(p); err == nil {
			p = d
		}
	}
	if base, l, ok := parseColonLine(p); ok {
		p = base
		line = l
	}
	if strings.IndexByte(p, '\\') >= 0 {
		p = strings.ReplaceAll(p, "\\", "/")
	}
	if p == "" {
		return Link{}
	}
	return Link{Kind: LinkFile, Path: relativeTo(p, root), Line: line}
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
	if strings.HasPrefix(p, "/") {
		if root != "" && (p == root || (len(p) > len(root) && p[len(root)] == '/' && strings.HasPrefix(p, root))) {
			return strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
		}
		if isAlreadyCleanPath(p) {
			return p
		}
		return path.Clean(p)
	}
	if isAlreadyCleanPath(p) {
		return p
	}
	return strings.TrimPrefix(path.Clean(p), "./")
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

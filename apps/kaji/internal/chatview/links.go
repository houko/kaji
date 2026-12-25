package chatview

import (
	"net/url"
	"path"
	"regexp"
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

var (
	schemeRe       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:(?:[^0-9]|$)`)
	windowsDriveRe = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
	lineFragmentRe = regexp.MustCompile(`^L([0-9]+)(?:C[0-9]+)?(?:-L?([0-9]+)(?:C[0-9]+)?)?$`)
	colonLineRe    = regexp.MustCompile(`^(.+?):([0-9]+)(?::[0-9]+)?(?:-([0-9]+)(?::[0-9]+)?)?$`)
)

// ClassifyLink says what href, a link pressed in a reply, opens. root is the workspace root that absolute paths inside it are made relative to.
func ClassifyLink(href, root string) Link {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") {
		return Link{}
	}
	if strings.HasPrefix(strings.ToLower(href), "file://") {
		u, err := url.Parse(href)
		if err != nil {
			return Link{}
		}
		p := u.Path
		line := 0
		if m := lineFragmentRe.FindStringSubmatch(u.Fragment); m != nil {
			line, _ = strconv.Atoi(m[1])
		}
		return Link{Kind: LinkFile, Path: relativeTo(p, root), Line: line}
	}
	if schemeRe.MatchString(href) && !windowsDriveRe.MatchString(href) {
		return Link{Kind: LinkExternal, URL: href}
	}
	p, frag, _ := strings.Cut(href, "#")
	line := 0
	if m := lineFragmentRe.FindStringSubmatch(frag); m != nil {
		line, _ = strconv.Atoi(m[1])
	}
	// Markdown hrefs arrive percent-encoded.
	if d, err := url.PathUnescape(p); err == nil {
		p = d
	}
	if m := colonLineRe.FindStringSubmatch(p); m != nil {
		p = m[1]
		line, _ = strconv.Atoi(m[2])
	}
	p = strings.ReplaceAll(p, "\\", "/")
	if p == "" {
		return Link{}
	}
	return Link{Kind: LinkFile, Path: relativeTo(p, root), Line: line}
}

// ClassifyDocumentLink says what href, a link or image in the workspace file doc, opens. A path counts from doc's folder, or from the workspace root when it starts with a slash, as on code hosts. One that leaves the workspace opens nothing.
func ClassifyDocumentLink(href, doc, root string) Link {
	l := ClassifyLink(href, root)
	href = strings.TrimSpace(href)
	if l.Kind != LinkFile || windowsDriveRe.MatchString(href) || strings.HasPrefix(strings.ToLower(href), "file://") {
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

// relativeTo makes p relative to root when it is inside it, and cleans a relative path.
func relativeTo(p, root string) string {
	root = strings.TrimRight(strings.ReplaceAll(root, "\\", "/"), "/")
	if strings.HasPrefix(p, "/") {
		if root != "" && (p == root || strings.HasPrefix(p, root+"/")) {
			return strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
		}
		return path.Clean(p)
	}
	return strings.TrimPrefix(path.Clean(p), "./")
}

// ImageSource says where an image a reply refers to comes from: a URL the platform loads itself (remote), or a file in the workspace the daemon reads (Paseo assistant-image/file-acquisition.ts).
func ImageSource(src, root string) (remoteURL, workspacePath string) {
	src = strings.TrimSpace(src)
	lower := strings.ToLower(src)
	switch {
	case src == "":
		return "", ""
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"), strings.HasPrefix(lower, "data:"):
		return src, ""
	}
	l := ClassifyLink(src, root)
	if l.Kind != LinkFile {
		return "", ""
	}
	return "", l.Path
}

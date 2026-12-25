//go:build !js

package mcp

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/files"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	xhtml "golang.org/x/net/html"
)

// Limits on a published visual. A page stays within the size file.read returns as text, so every client can fetch it.
const (
	visualMaxBytes      = files.MaxEditableFileBytes
	visualMaxImages     = 20
	visualMaxImageBytes = 8 << 20
)

// visualCSP confines a visual to its own markup: inline styles and scripts, scripts from two public CDNs, https and data: images, styles and fonts, and no network requests, forms or base URL of its own. The policy travels in the page as a meta tag, so every client that shows the page, web and mobile ones among them, holds it to the policy. It stays a CSP rather than the web view's own allowlist (core.WebView.Subresources) because it differs by kind of resource, images from any https host but scripts from the two CDNs only and no fetch, where that allowlist names hosts and schemes for every kind alike.
const visualCSP = "default-src 'none'; img-src data: https:; style-src 'unsafe-inline' https:; font-src data: https:; script-src 'unsafe-inline' https://cdn.jsdelivr.net https://unpkg.com; connect-src 'none'; form-action 'none'; base-uri 'none'"

var visualCSPMeta = `<meta http-equiv="Content-Security-Policy" content="` + html.EscapeString(visualCSP) + `">`

// visualPage is a visual prepared for storage.
type visualPage struct {
	HTML   []byte
	Images int
}

// buildVisualPage prepares a session's HTML for storage: it drops <base> and meta refreshes, inlines <img> files under root as data: URIs so the visual survives the files moving, and injects the visual CSP. Relative image paths resolve against cwd.
func buildVisualPage(src, root, cwd string) (visualPage, error) {
	if strings.TrimSpace(src) == "" {
		return visualPage{}, errors.New("html is required")
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return visualPage{}, fmt.Errorf("workspace root: %w", err)
	}
	if cwd == "" {
		cwd = root
	}
	in := &visualInliner{root: realRoot, cwd: cwd}
	var out bytes.Buffer
	// cspAt is where the CSP meta goes: after <head>, else after <html>, else after the doctype, else first. It never moves past markup the page renders or runs, as a meta CSP only guards what follows it; fixed records that such markup was seen.
	cspAt, headSeen, htmlSeen, fixed := 0, false, false, false
	z := xhtml.NewTokenizer(strings.NewReader(src))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			if err := z.Err(); err != io.EOF {
				return visualPage{}, err
			}
			break
		}
		raw := append([]byte(nil), z.Raw()...)
		switch tt {
		case xhtml.DoctypeToken:
			out.Write(raw)
			if !fixed && !htmlSeen && !headSeen {
				cspAt = out.Len()
			}
			continue
		case xhtml.CommentToken:
			out.Write(raw)
			continue
		case xhtml.TextToken:
			out.Write(raw)
			fixed = fixed || strings.TrimSpace(string(raw)) != ""
			continue
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
		default:
			out.Write(raw)
			fixed = true
			continue
		}
		tok := z.Token()
		switch {
		case tok.Data == "head" && !headSeen && !fixed:
			out.Write(raw)
			headSeen, cspAt = true, out.Len()
			continue
		case tok.Data == "html" && !htmlSeen && !headSeen && !fixed:
			out.Write(raw)
			htmlSeen, cspAt = true, out.Len()
			continue
		}
		fixed = true
		switch tok.Data {
		case "base":
			continue
		case "meta":
			if strings.EqualFold(strings.TrimSpace(attr(tok, "http-equiv")), "refresh") {
				continue
			}
		case "img":
			changed, err := in.inline(&tok)
			if err != nil {
				return visualPage{}, err
			}
			if changed {
				out.WriteString(tok.String())
				continue
			}
		}
		out.Write(raw)
	}
	b := out.Bytes()
	page := make([]byte, 0, len(b)+len(visualCSPMeta))
	page = append(page, b[:cspAt]...)
	page = append(page, visualCSPMeta...)
	page = append(page, b[cspAt:]...)
	if len(page) > visualMaxBytes {
		return visualPage{}, fmt.Errorf("the visual is %d bytes after inlining images; the limit is %d bytes", len(page), visualMaxBytes)
	}
	return visualPage{HTML: page, Images: in.count}, nil
}

func attr(tok xhtml.Token, key string) string {
	for _, a := range tok.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// visualInliner turns <img> sources that name workspace files into data: URIs.
type visualInliner struct {
	root, cwd string
	count     int
	bytes     int
}

// inline rewrites tok's src when it names a local file, reporting whether it did.
func (in *visualInliner) inline(tok *xhtml.Token) (bool, error) {
	for i, a := range tok.Attr {
		if a.Key != "src" {
			continue
		}
		path, ok := localImagePath(a.Val, in.cwd)
		if !ok {
			return false, nil
		}
		uri, err := in.dataURI(a.Val, path)
		if err != nil {
			return false, err
		}
		tok.Attr[i].Val = uri
		return true, nil
	}
	return false, nil
}

func (in *visualInliner) dataURI(src, path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("image %q: %w", src, err)
	}
	if !withinDir(in.root, real) {
		return "", fmt.Errorf("image %q is outside the workspace", src)
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", fmt.Errorf("image %q: %w", src, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("image %q is a directory", src)
	}
	if in.count+1 > visualMaxImages {
		return "", fmt.Errorf("a visual can inline at most %d images", visualMaxImages)
	}
	if in.bytes+int(info.Size()) > visualMaxImageBytes {
		return "", fmt.Errorf("inlined images exceed %d bytes", visualMaxImageBytes)
	}
	data, err := store.ReadFile(real)
	if err != nil {
		return "", fmt.Errorf("image %q: %w", src, err)
	}
	mimeType := http.DetectContentType(data)
	if strings.EqualFold(filepath.Ext(real), ".svg") && !strings.HasPrefix(mimeType, "image/") {
		mimeType = "image/svg+xml"
	}
	if !strings.HasPrefix(mimeType, "image/") {
		return "", fmt.Errorf("image %q is not an image (%s)", src, mimeType)
	}
	in.count++
	in.bytes += len(data)
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// localImagePath resolves an <img> src naming a local file (a relative or absolute path, or a file: URL) to an absolute path; remote, data: and other URLs are not local.
func localImagePath(src, cwd string) (string, bool) {
	s := strings.TrimSpace(src)
	if s == "" || strings.HasPrefix(s, "//") {
		return "", false
	}
	var p string
	switch {
	case filepath.IsAbs(s):
		p = s
	case strings.HasPrefix(strings.ToLower(s), "file:"):
		u, err := url.Parse(s)
		if err != nil || u.Path == "" {
			return "", false
		}
		p = filepath.FromSlash(u.Path)
	default:
		if u, err := url.Parse(s); err != nil || u.Scheme != "" {
			return "", false
		}
		if i := strings.IndexAny(s, "?#"); i >= 0 {
			s = s[:i]
		}
		unescaped, err := url.PathUnescape(s)
		if err != nil || unescaped == "" {
			return "", false
		}
		p = filepath.FromSlash(unescaped)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p), true
}

// withinDir reports whether path is dir or inside it.
func withinDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

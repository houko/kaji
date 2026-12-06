// Package webui serves the Kaji NSGo web build from the daemon's own HTTP origin, so a headless daemon (for example in Docker) is also its own browser client. Ported from Paseo's PASEO_WEB_UI_ENABLED daemon web UI (docs/docker.md).
package webui

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

// SameOriginMeta is the connection hint the daemon adds to index.html: the app it serves connects back to the daemon at the page's own origin.
const SameOriginMeta = `<meta name="kaji-daemon" content="same-origin">`

// hashedAsset matches the content-hashed file names of an NSGo web build (app.60b8d1deb2.wasm), which never change and can be cached forever.
var hashedAsset = regexp.MustCompile(`\.[0-9a-f]{10}\.`)

// Validate reports whether assets hold a web build: an index.html at the root.
func Validate(assets fs.FS) error {
	if _, err := fs.Stat(assets, "index.html"); err != nil {
		return errors.New("web UI assets have no index.html: build them with `go tool nsgo build -target web`")
	}
	return nil
}

// Dir returns the web build in dir, the Kaji-<version>-web directory `nsgo build -target web` writes.
func Dir(dir string) (fs.FS, error) {
	assets := os.DirFS(dir)
	if err := Validate(assets); err != nil {
		return nil, err
	}
	return assets, nil
}

// Handler serves a web build. index.html carries the same-origin connection hint and is never cached; content-hashed assets are cached for a year; precompressed .br and .gz siblings are served to clients that accept them. Paths without an extension fall back to index.html so app links load the app. Static files need no daemon authentication: the API and WebSocket still do.
func Handler(assets fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if !fs.ValidPath(name) || strings.HasSuffix(name, ".br") || strings.HasSuffix(name, ".gz") {
			http.NotFound(w, r)
			return
		}
		info, err := fs.Stat(assets, name)
		if err != nil || info.IsDir() {
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if name == "index.html" {
			serveIndex(w, r, assets)
			return
		}
		serveAsset(w, r, assets, name)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, assets fs.FS) {
	b, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		http.Error(w, "web UI unavailable", http.StatusInternalServerError)
		return
	}
	if i := bytes.Index(b, []byte("</head>")); i >= 0 {
		b = append(append(append([]byte(nil), b[:i]...), []byte(SameOriginMeta)...), b[i:]...)
	} else {
		b = append([]byte(SameOriginMeta), b...)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(b))
}

func serveAsset(w http.ResponseWriter, r *http.Request, assets fs.FS, name string) {
	w.Header().Set("Content-Type", contentType(name))
	if hashedAsset.MatchString(path.Base(name)) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Add("Vary", "Accept-Encoding")
	accept := r.Header.Get("Accept-Encoding")
	for _, enc := range []struct{ token, ext string }{{"br", ".br"}, {"gzip", ".gz"}} {
		if !acceptsEncoding(accept, enc.token) {
			continue
		}
		f, err := assets.Open(name + enc.ext)
		if err != nil {
			continue
		}
		defer f.Close()
		w.Header().Set("Content-Encoding", enc.token)
		serveFile(w, r, name, f)
		return
	}
	f, err := assets.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	serveFile(w, r, name, f)
}

func serveFile(w http.ResponseWriter, r *http.Request, name string, f fs.File) {
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, name, time.Time{}, rs)
		return
	}
	b, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "read failed", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}

func contentType(name string) string {
	switch path.Ext(name) {
	case ".wasm":
		return "application/wasm"
	case ".webmanifest":
		return "application/manifest+json"
	case ".js":
		return "text/javascript; charset=utf-8"
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}

// acceptsEncoding reports whether an Accept-Encoding header allows token (a q=0 entry refuses it).
func acceptsEncoding(header, token string) bool {
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(fields[0]), token) {
			continue
		}
		for _, p := range fields[1:] {
			if q := strings.TrimSpace(p); q == "q=0" || q == "q=0.0" || q == "q=0.00" || q == "q=0.000" {
				return false
			}
		}
		return true
	}
	return false
}

// Package webui serves the Kaji NSGo web build from the daemon's own HTTP origin, so a headless daemon (for example in Docker) is also its own browser client. Ported from Paseo's PASEO_WEB_UI_ENABLED daemon web UI (docs/docker.md).
package webui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SameOriginMeta is the connection hint the daemon adds to index.html: the app it serves connects back to the daemon at the page's own origin.
const SameOriginMeta = `<meta name="kaji-daemon" content="same-origin">`

// isHashedAsset matches the content-hashed file names of an NSGo web build (app.60b8d1deb2.wasm), which never change and can be cached forever.
func isHashedAsset(base string) bool {
	for i := 0; i+11 < len(base); i++ {
		if base[i] != '.' || base[i+11] != '.' {
			continue
		}
		hexOK := true
		for j := i + 1; j <= i+10; j++ {
			c := base[j]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				hexOK = false
				break
			}
		}
		if hexOK {
			return true
		}
	}
	return false
}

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

type cachedIndex struct {
	body    []byte
	etag    string
	modTime time.Time
	size    int64
}

type cachedAssetMeta struct {
	exists       bool
	isDir        bool
	contentType  string
	cacheControl string
	hasBr        bool
	hasGz        bool
	brETag       string
	gzETag       string
	rawETag      string
	brModTime    time.Time
	gzModTime    time.Time
	rawModTime   time.Time
}

type assetServer struct {
	assets fs.FS

	mu       sync.RWMutex
	index    *cachedIndex
	metaByID map[string]cachedAssetMeta
}

// Handler serves a web build. index.html carries the same-origin connection hint and is never cached; content-hashed assets are cached for a year; precompressed .br and .gz siblings are served to clients that accept them. Paths without an extension fall back to index.html so app links load the app. Static files need no daemon authentication: the API and WebSocket still do.
func Handler(assets fs.FS) http.Handler {
	srv := &assetServer{
		assets:   assets,
		metaByID: make(map[string]cachedAssetMeta),
	}
	return srv
}

func (s *assetServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	if name == "index.html" {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		s.serveIndex(w, r)
		return
	}
	meta := s.lookupMeta(name)
	if !meta.exists || meta.isDir {
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		s.serveIndex(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.serveAsset(w, r, name, meta)
}

func (s *assetServer) loadIndex() (*cachedIndex, error) {
	s.mu.RLock()
	cached := s.index
	s.mu.RUnlock()
	if cached != nil {
		if cached.modTime.IsZero() {
			return cached, nil
		}
		if info, err := fs.Stat(s.assets, "index.html"); err == nil && info.Size() == cached.size && info.ModTime().Equal(cached.modTime) {
			return cached, nil
		}
	}
	info, _ := fs.Stat(s.assets, "index.html")
	b, err := fs.ReadFile(s.assets, "index.html")
	if err != nil {
		return nil, err
	}
	var body []byte
	if i := bytes.Index(b, []byte("</head>")); i >= 0 {
		body = make([]byte, 0, len(b)+len(SameOriginMeta))
		body = append(body, b[:i]...)
		body = append(body, SameOriginMeta...)
		body = append(body, b[i:]...)
	} else {
		body = make([]byte, 0, len(b)+len(SameOriginMeta))
		body = append(body, SameOriginMeta...)
		body = append(body, b...)
	}
	sum := sha256.Sum256(body)
	ci := &cachedIndex{
		body: body,
		etag: `"` + hex.EncodeToString(sum[:12]) + `"`,
	}
	if info != nil {
		ci.modTime = info.ModTime()
		ci.size = info.Size()
	}
	s.mu.Lock()
	s.index = ci
	s.mu.Unlock()
	return ci, nil
}

func (s *assetServer) serveIndex(w http.ResponseWriter, r *http.Request) {
	ci, err := s.loadIndex()
	if err != nil {
		http.Error(w, "web UI unavailable", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("ETag", ci.etag)
	if etagMatch(r.Header.Get("If-None-Match"), ci.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(ci.body)))
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ci.body)
}

func assetETag(info fs.FileInfo, suffix string) string {
	if info == nil {
		return ""
	}
	var b [64]byte
	p := append(b[:0], '"')
	p = strconv.AppendInt(p, info.Size(), 16)
	p = append(p, '-')
	p = strconv.AppendInt(p, info.ModTime().UnixNano(), 16)
	if suffix != "" {
		p = append(p, '-')
		p = append(p, suffix...)
	}
	p = append(p, '"')
	return string(p)
}

func (s *assetServer) lookupMeta(name string) cachedAssetMeta {
	s.mu.RLock()
	meta, ok := s.metaByID[name]
	s.mu.RUnlock()
	if ok {
		return meta
	}
	info, err := fs.Stat(s.assets, name)
	if err != nil || info.IsDir() {
		meta = cachedAssetMeta{exists: err == nil, isDir: err == nil && info.IsDir()}
	} else {
		cc := "no-cache"
		if isHashedAsset(path.Base(name)) {
			cc = "public, max-age=31536000, immutable"
		}
		meta = cachedAssetMeta{
			exists:       true,
			contentType:  contentType(name),
			cacheControl: cc,
			rawETag:      assetETag(info, ""),
			rawModTime:   info.ModTime(),
		}
		if brInfo, err := fs.Stat(s.assets, name+".br"); err == nil && !brInfo.IsDir() {
			meta.hasBr = true
			meta.brETag = assetETag(brInfo, "br")
			meta.brModTime = brInfo.ModTime()
		}
		if gzInfo, err := fs.Stat(s.assets, name+".gz"); err == nil && !gzInfo.IsDir() {
			meta.hasGz = true
			meta.gzETag = assetETag(gzInfo, "gz")
			meta.gzModTime = gzInfo.ModTime()
		}
	}
	s.mu.Lock()
	// Bound negative cache entries for arbitrary 404 paths.
	if meta.exists || len(s.metaByID) < 512 {
		s.metaByID[name] = meta
	}
	s.mu.Unlock()
	return meta
}

func (s *assetServer) serveAsset(w http.ResponseWriter, r *http.Request, name string, meta cachedAssetMeta) {
	h := w.Header()
	h.Set("Content-Type", meta.contentType)
	h.Set("Cache-Control", meta.cacheControl)
	h.Add("Vary", "Accept-Encoding")
	accept := r.Header.Get("Accept-Encoding")

	target := name
	etag := meta.rawETag
	modTime := meta.rawModTime
	if meta.hasBr && acceptsEncoding(accept, "br") {
		h.Set("Content-Encoding", "br")
		target = name + ".br"
		etag = meta.brETag
		modTime = meta.brModTime
	} else if meta.hasGz && acceptsEncoding(accept, "gzip") {
		h.Set("Content-Encoding", "gzip")
		target = name + ".gz"
		etag = meta.gzETag
		modTime = meta.gzModTime
	}
	if etag != "" {
		h.Set("ETag", etag)
		if etagMatch(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	f, err := s.assets.Open(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	serveFile(w, r, name, modTime, f)
}

func serveFile(w http.ResponseWriter, r *http.Request, name string, modTime time.Time, f fs.File) {
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, name, modTime, rs)
		return
	}
	b, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "read failed", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, modTime, bytes.NewReader(b))
}

func etagMatch(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	if ifNoneMatch == etag || ifNoneMatch == "*" {
		return true
	}
	for rest := ifNoneMatch; rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, ",")
		part = strings.TrimSpace(part)
		if part == etag || strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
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
	for rest := header; rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, ",")
		enc, params, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(enc), token) {
			continue
		}
		if hasParams {
			for pRest := params; pRest != ""; {
				var p string
				p, pRest, _ = strings.Cut(pRest, ";")
				if q := strings.TrimSpace(p); q == "q=0" || q == "q=0.0" || q == "q=0.00" || q == "q=0.000" {
					return false
				}
			}
		}
		return true
	}
	return false
}

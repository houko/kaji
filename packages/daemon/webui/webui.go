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
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SameOriginMeta is the connection hint the daemon adds to index.html: the app it serves connects back to the daemon at the page's own origin.
const SameOriginMeta = `<meta name="kaji-daemon" content="same-origin">`

// Pre-allocated single-element header value slices (len=cap=1) avoid per-request slice and canonicalization allocations on hot paths.
var (
	hdrNoSniff       = []string{"nosniff"}
	hdrHTML          = []string{"text/html; charset=utf-8"}
	hdrNoCache       = []string{"no-cache"}
	hdrImmutable     = []string{"public, max-age=31536000, immutable"}
	hdrVaryAcceptEnc = []string{"Accept-Encoding"}
	hdrEncBr         = []string{"br"}
	hdrEncGzip       = []string{"gzip"}
	hdrAllowGetHead  = []string{"GET, HEAD"}
	hdrAcceptRanges  = []string{"bytes"}
)

var (
	unixEpochTime    = time.Unix(0, 0)
	missingAssetMeta = &cachedAssetMeta{}
	copyBufPool      = sync.Pool{
		New: func() any {
			b := make([]byte, 32*1024)
			return &b
		},
	}
)

const maxInlineAssetBytes = 256 * 1024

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
	body          []byte
	etag          string
	etagVal       []string
	contentLenVal []string
	modTime       time.Time
	size          int64
}

type cachedVariant struct {
	target     string
	etag       string
	etagVal    []string
	lenVal     []string
	lastModVal []string
	modTime    time.Time
	size       int64
	body       []byte
}

type cachedAssetMeta struct {
	exists          bool
	isDir           bool
	contentTypeVal  []string
	cacheControlVal []string
	hasBr           bool
	hasGz           bool
	raw             cachedVariant
	br              cachedVariant
	gz              cachedVariant
}

type assetServer struct {
	assets fs.FS

	index   atomic.Pointer[cachedIndex]
	metaMap atomic.Pointer[map[string]*cachedAssetMeta]

	mu sync.Mutex
}

// Handler serves a web build. index.html carries the same-origin connection hint and is never cached; content-hashed assets are cached for a year; precompressed .br and .gz siblings are served to clients that accept them. Paths without an extension fall back to index.html so app links load the app. Static files need no daemon authentication: the API and WebSocket still do.
//
// Assets that hold a second build in phone/, the app for phones, serve that one at /phone/, where the page of a phone's browser is sent.
func Handler(assets fs.FS) http.Handler {
	desktop := newAssetServer(assets)
	phone, err := fs.Sub(assets, "phone")
	if err != nil || Validate(phone) != nil {
		return desktop
	}
	return &byDevice{desktop: desktop, phone: http.StripPrefix("/phone", newAssetServer(phone))}
}

func newAssetServer(assets fs.FS) *assetServer {
	srv := &assetServer{assets: assets}
	empty := make(map[string]*cachedAssetMeta)
	srv.metaMap.Store(&empty)
	return srv
}

type byDevice struct{ desktop, phone http.Handler }

func (d *byDevice) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/phone/") {
		d.phone.ServeHTTP(w, r)
		return
	}
	page := path.Ext(r.URL.Path) == "" || r.URL.Path == "/index.html"
	if !page || r.Method != http.MethodGet && r.Method != http.MethodHead {
		d.desktop.ServeHTTP(w, r)
		return
	}
	w.Header().Add("Vary", "User-Agent")
	// Browsers say Mobile, or in Opera Mobi, on a phone, and tablets with the room for the desktop's page do not.
	if r.URL.Path != "/phone" && !strings.Contains(r.UserAgent(), "Mobi") {
		d.desktop.ServeHTTP(w, r)
		return
	}
	to := url.URL{Path: "/phone/", RawQuery: r.URL.RawQuery}
	http.Redirect(w, r, to.String(), http.StatusFound)
}

// cleanAssetPath normalizes r.URL.Path into a relative fs.FS name with zero allocations for clean paths,
// and reports whether the resulting name is a valid fs.FS path.
func cleanAssetPath(raw string) (string, bool) {
	if raw == "" || raw == "/" {
		return "index.html", true
	}
	if raw[0] == '/' && raw[len(raw)-1] != '/' {
		clean := true
		for i := 1; i < len(raw); i++ {
			if raw[i] == '/' {
				if raw[i-1] == '/' {
					clean = false
					break
				}
			} else if raw[i] == '.' && raw[i-1] == '/' {
				if i+1 == len(raw) || raw[i+1] == '/' || (raw[i+1] == '.' && (i+2 == len(raw) || raw[i+2] == '/')) {
					clean = false
					break
				}
			}
		}
		if clean {
			return raw[1:], true
		}
	}
	name := strings.TrimPrefix(path.Clean("/"+raw), "/")
	if name == "" {
		return "index.html", true
	}
	return name, fs.ValidPath(name)
}

func (s *assetServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header()["Allow"] = hdrAllowGetHead
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name, valid := cleanAssetPath(r.URL.Path)
	if !valid || strings.HasSuffix(name, ".br") || strings.HasSuffix(name, ".gz") {
		http.NotFound(w, r)
		return
	}
	if name == "index.html" {
		h := w.Header()
		h["X-Content-Type-Options"] = hdrNoSniff
		s.serveIndex(w, h, r)
		return
	}
	meta := s.lookupMeta(name)
	if !meta.exists || meta.isDir {
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h["X-Content-Type-Options"] = hdrNoSniff
		s.serveIndex(w, h, r)
		return
	}
	h := w.Header()
	h["X-Content-Type-Options"] = hdrNoSniff
	s.serveAsset(w, h, r, name, meta)
}

func (s *assetServer) loadIndex() (*cachedIndex, error) {
	if cached := s.index.Load(); cached != nil {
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
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	ci := &cachedIndex{
		body:          body,
		etag:          etag,
		etagVal:       []string{etag},
		contentLenVal: []string{strconv.Itoa(len(body))},
	}
	if info != nil {
		ci.modTime = info.ModTime()
		ci.size = info.Size()
	}
	s.index.Store(ci)
	return ci, nil
}

func (s *assetServer) serveIndex(w http.ResponseWriter, h http.Header, r *http.Request) {
	ci, err := s.loadIndex()
	if err != nil {
		http.Error(w, "web UI unavailable", http.StatusInternalServerError)
		return
	}
	h["Content-Type"] = hdrHTML
	h["Cache-Control"] = hdrNoCache
	h["Etag"] = ci.etagVal
	if inm := headerFirst(r.Header, "If-None-Match"); inm != "" && etagMatch(inm, ci.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h["Content-Length"] = ci.contentLenVal
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(ci.body)
}

func headerFirst(h http.Header, key string) string {
	if v := h[key]; len(v) > 0 {
		return v[0]
	}
	return ""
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

func (s *assetServer) buildVariant(target string, info fs.FileInfo, suffix string, immutable bool) cachedVariant {
	etag := assetETag(info, suffix)
	v := cachedVariant{
		target:  target,
		etag:    etag,
		modTime: info.ModTime(),
		size:    info.Size(),
		lenVal:  []string{strconv.FormatInt(info.Size(), 10)},
	}
	if etag != "" {
		v.etagVal = []string{etag}
	}
	if !v.modTime.IsZero() && !v.modTime.Equal(unixEpochTime) {
		v.lastModVal = []string{v.modTime.UTC().Format(http.TimeFormat)}
	}
	// Cache small immutable or embedded-FS asset bodies so hot static requests avoid per-request fs.Open allocations.
	if (immutable || v.modTime.IsZero()) && v.size >= 0 && v.size <= maxInlineAssetBytes {
		if data, err := fs.ReadFile(s.assets, target); err == nil {
			v.body = data
		}
	}
	return v
}

func (s *assetServer) lookupMeta(name string) *cachedAssetMeta {
	m := s.metaMap.Load()
	if m != nil {
		if meta, ok := (*m)[name]; ok {
			return meta
		}
	}
	// If the top-level path segment does not exist as a directory in assets, no descendant can exist.
	// This keeps SPA routes like /sessions/<id> off disk and avoids cloning metaMap for every unique route.
	if slash := strings.IndexByte(name, '/'); slash > 0 {
		top := name[:slash]
		var topMeta *cachedAssetMeta
		if m != nil {
			topMeta = (*m)[top]
		}
		if topMeta == nil {
			topMeta = s.lookupMeta(top)
		}
		if !topMeta.exists || !topMeta.isDir {
			return missingAssetMeta
		}
	}
	var meta *cachedAssetMeta
	info, err := fs.Stat(s.assets, name)
	if err != nil || info.IsDir() {
		meta = &cachedAssetMeta{exists: err == nil, isDir: err == nil && info.IsDir()}
	} else {
		hashed := isHashedAsset(path.Base(name))
		ccVal := hdrNoCache
		if hashed {
			ccVal = hdrImmutable
		}
		meta = &cachedAssetMeta{
			exists:          true,
			contentTypeVal:  []string{contentType(name)},
			cacheControlVal: ccVal,
			raw:             s.buildVariant(name, info, "", hashed),
		}
		if brInfo, err := fs.Stat(s.assets, name+".br"); err == nil && !brInfo.IsDir() {
			meta.hasBr = true
			meta.br = s.buildVariant(name+".br", brInfo, "br", hashed)
		}
		if gzInfo, err := fs.Stat(s.assets, name+".gz"); err == nil && !gzInfo.IsDir() {
			meta.hasGz = true
			meta.gz = s.buildVariant(name+".gz", gzInfo, "gz", hashed)
		}
	}
	s.mu.Lock()
	cur := *s.metaMap.Load()
	if existing, ok := cur[name]; ok {
		s.mu.Unlock()
		return existing
	}
	// Bound negative cache entries for arbitrary 404 paths.
	if meta.exists || len(cur) < 512 {
		next := make(map[string]*cachedAssetMeta, len(cur)+1)
		for k, v := range cur {
			next[k] = v
		}
		next[name] = meta
		s.metaMap.Store(&next)
	}
	s.mu.Unlock()
	return meta
}

func (s *assetServer) serveAsset(w http.ResponseWriter, h http.Header, r *http.Request, name string, meta *cachedAssetMeta) {
	h["Content-Type"] = meta.contentTypeVal
	h["Cache-Control"] = meta.cacheControlVal
	if len(h["Vary"]) == 0 {
		h["Vary"] = hdrVaryAcceptEnc
	} else {
		h.Add("Vary", "Accept-Encoding")
	}

	reqHdr := r.Header
	hdrCount := len(reqHdr)
	checked := 0

	v := &meta.raw
	if hdrCount > 0 && (meta.hasBr || meta.hasGz) {
		if accept := headerFirst(reqHdr, "Accept-Encoding"); accept != "" {
			checked++
			switch preferredEncoding(accept, meta.hasBr, meta.hasGz) {
			case 1:
				h["Content-Encoding"] = hdrEncBr
				v = &meta.br
			case 2:
				h["Content-Encoding"] = hdrEncGzip
				v = &meta.gz
			}
		}
	}
	if v.etag != "" {
		h["Etag"] = v.etagVal
		if hdrCount > checked {
			if inm := headerFirst(reqHdr, "If-None-Match"); inm != "" {
				checked++
				if etagMatch(inm, v.etag) {
					w.WriteHeader(http.StatusNotModified)
					return
				}
			}
		}
	}
	// Fast path for ordinary GET/HEAD without Range or additional conditional headers.
	noCond := hdrCount <= checked || (headerFirst(reqHdr, "Range") == "" &&
		headerFirst(reqHdr, "If-Modified-Since") == "" &&
		headerFirst(reqHdr, "If-Unmodified-Since") == "" &&
		headerFirst(reqHdr, "If-Match") == "")
	if noCond {
		if v.lastModVal != nil {
			h["Last-Modified"] = v.lastModVal
		}
		h["Accept-Ranges"] = hdrAcceptRanges
		if v.body != nil {
			h["Content-Length"] = v.lenVal
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = w.Write(v.body)
			}
			return
		}
		f, err := s.assets.Open(v.target)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		h["Content-Length"] = v.lenVal
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			bufPtr := copyBufPool.Get().(*[]byte)
			_, _ = io.CopyBuffer(w, f, *bufPtr)
			copyBufPool.Put(bufPtr)
		}
		return
	}
	if v.body != nil {
		http.ServeContent(w, r, name, v.modTime, bytes.NewReader(v.body))
		return
	}
	f, err := s.assets.Open(v.target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	serveFile(w, r, name, v.modTime, f)
}

// preferredEncoding returns 1 for br, 2 for gzip, or 0 for identity in a single scan of Accept-Encoding.
func preferredEncoding(header string, hasBr, hasGz bool) int {
	switch header {
	case "gzip, deflate, br", "gzip, deflate, br, zstd":
		if hasBr {
			return 1
		}
		if hasGz {
			return 2
		}
		return 0
	case "br":
		if hasBr {
			return 1
		}
		return 0
	case "gzip":
		if hasGz {
			return 2
		}
		return 0
	}
	wantGz := false
	for rest := header; rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, ",")
		enc, params, hasParams := strings.Cut(part, ";")
		enc = strings.TrimSpace(enc)
		isBr := hasBr && strings.EqualFold(enc, "br")
		isGz := !isBr && hasGz && !wantGz && strings.EqualFold(enc, "gzip")
		if !isBr && !isGz {
			continue
		}
		if hasParams && encodingRefused(params) {
			continue
		}
		if isBr {
			return 1
		}
		wantGz = true
	}
	if wantGz {
		return 2
	}
	return 0
}

func encodingRefused(params string) bool {
	for pRest := params; pRest != ""; {
		var p string
		p, pRest, _ = strings.Cut(pRest, ";")
		if q := strings.TrimSpace(p); q == "q=0" || q == "q=0.0" || q == "q=0.00" || q == "q=0.000" {
			return true
		}
	}
	return false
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

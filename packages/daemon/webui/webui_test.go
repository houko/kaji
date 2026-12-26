package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandlerServesWebBuild(t *testing.T) {
	assets := fstest.MapFS{
		"index.html":             {Data: []byte("<html><head><title>Kaji</title></head><body></body></html>")},
		"app.60b8d1deb2.wasm":    {Data: []byte("wasm")},
		"app.60b8d1deb2.wasm.br": {Data: []byte("br-wasm")},
		"app.60b8d1deb2.wasm.gz": {Data: []byte("gz-wasm")},
		"manifest.webmanifest":   {Data: []byte("{}")},
		"nsgo.01c4fe1ef3.js":     {Data: []byte("js")},
	}
	if err := Validate(assets); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(assets))
	defer srv.Close()
	get := func(p, enc string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+p, nil)
		// Disable the transport's transparent gzip so the test sees the encoding the handler chose.
		req.Header.Set("Accept-Encoding", enc)
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	resp, body := get("/", "")
	if resp.StatusCode != 200 || !strings.Contains(body, SameOriginMeta+"</head>") || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("index: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	if _, body := get("/workspace/abc", ""); !strings.Contains(body, SameOriginMeta) {
		t.Fatal("app routes must fall back to index.html")
	}
	resp, body = get("/app.60b8d1deb2.wasm", "gzip, br")
	if body != "br-wasm" || resp.Header.Get("Content-Encoding") != "br" || resp.Header.Get("Content-Type") != "application/wasm" || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("brotli wasm: %q %v", body, resp.Header)
	}
	if _, body := get("/app.60b8d1deb2.wasm", "br;q=0, gzip"); body != "gz-wasm" {
		t.Fatalf("q=0 must refuse brotli, got %q", body)
	}
	if resp, body := get("/app.60b8d1deb2.wasm", ""); body != "wasm" || resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("identity wasm: %q", body)
	}
	if resp, _ := get("/manifest.webmanifest", ""); resp.Header.Get("Content-Type") != "application/manifest+json" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("manifest: %v", resp.Header)
	}
	for _, p := range []string{"/missing.js", "/app.60b8d1deb2.wasm.br", "/../index.html.gz"} {
		if resp, _ := get(p, ""); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: want 404, got %d", p, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST must be refused: %v %v", resp, err)
	}
	if err := Validate(fstest.MapFS{}); err == nil {
		t.Fatal("a build without index.html must not validate")
	}
}

func TestHandlerSendsPhonesToTheirOwnApp(t *testing.T) {
	const (
		iPhone = "Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Mobile/15E148 Safari/604.1"
		mac    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15"
	)
	both := fstest.MapFS{
		"index.html":                {Data: []byte("<head></head>desktop")},
		"app.60b8d1deb2.wasm":       {Data: []byte("desktop-wasm")},
		"phone/index.html":          {Data: []byte("<head></head>phone")},
		"phone/app.0a1b2c3d4e.wasm": {Data: []byte("phone-wasm")},
	}
	get := func(assets fstest.MapFS, path, agent string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("User-Agent", agent)
		rec := httptest.NewRecorder()
		Handler(assets).ServeHTTP(rec, req)
		return rec
	}
	for _, tc := range []struct{ path, agent, to, body string }{
		{"/", iPhone, "/phone/", ""},
		{"/workspace/abc?x=1", iPhone, "/phone/?x=1", ""},
		{"/", mac, "", SameOriginMeta + "</head>desktop"},
		{"/phone", mac, "/phone/", ""},
		{"/phone/", iPhone, "", SameOriginMeta + "</head>phone"},
		{"/phone/workspace/abc", iPhone, "", SameOriginMeta + "</head>phone"},
		{"/phone/app.0a1b2c3d4e.wasm", iPhone, "", "phone-wasm"},
		{"/app.60b8d1deb2.wasm", iPhone, "", "desktop-wasm"},
	} {
		rec := get(both, tc.path, tc.agent)
		if got := rec.Header().Get("Location"); got != tc.to {
			t.Errorf("%s leads to %q, want %q", tc.path, got, tc.to)
		}
		if tc.to == "" && !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s holds %q, want %q", tc.path, rec.Body.String(), tc.body)
		}
	}
	// A build without the phone's app serves the one it has.
	alone := fstest.MapFS{"index.html": both["index.html"]}
	if rec := get(alone, "/", iPhone); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "desktop") {
		t.Errorf("without a phone build a phone got %d %q", rec.Code, rec.Body.String())
	}
}

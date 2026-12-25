package webui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func benchAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":             {Data: []byte("<!doctype html><html><head><title>Kaji</title></head><body><div id='app'></div></body></html>")},
		"app.60b8d1deb2.wasm":    {Data: bytes.Repeat([]byte("w"), 4096)},
		"app.60b8d1deb2.wasm.br": {Data: bytes.Repeat([]byte("b"), 1024)},
		"app.60b8d1deb2.wasm.gz": {Data: bytes.Repeat([]byte("g"), 1536)},
		"manifest.webmanifest":   {Data: []byte(`{"name":"Kaji","short_name":"Kaji"}`)},
	}
}

func BenchmarkWebUI_ServeIndex(b *testing.B) {
	h := Handler(benchAssets())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkWebUI_ServeHashedAsset_Brotli(b *testing.B) {
	h := Handler(benchAssets())
	req := httptest.NewRequest(http.MethodGet, "/app.60b8d1deb2.wasm", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkWebUI_ServeIndex_ConditionalETag(b *testing.B) {
	h := Handler(benchAssets())
	seedReq := httptest.NewRequest(http.MethodGet, "/", nil)
	seedRec := httptest.NewRecorder()
	h.ServeHTTP(seedRec, seedReq)
	etag := seedRec.Header().Get("ETag")
	if etag == "" {
		b.Fatal("expected ETag header")
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("If-None-Match", etag)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func TestHandlerETagConditionalRequests(t *testing.T) {
	h := Handler(benchAssets())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag on index.html")
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	h.ServeHTTP(rec304, req)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("index conditional status = %d, want 304", rec304.Code)
	}

	brReq := httptest.NewRequest(http.MethodGet, "/app.60b8d1deb2.wasm", nil)
	brReq.Header.Set("Accept-Encoding", "br")
	brRec := httptest.NewRecorder()
	h.ServeHTTP(brRec, brReq)
	brETag := brRec.Header().Get("ETag")

	gzReq := httptest.NewRequest(http.MethodGet, "/app.60b8d1deb2.wasm", nil)
	gzReq.Header.Set("Accept-Encoding", "gzip")
	gzRec := httptest.NewRecorder()
	h.ServeHTTP(gzRec, gzReq)
	gzETag := gzRec.Header().Get("ETag")
	if brETag == "" || gzETag == "" || brETag == gzETag {
		t.Fatalf("distinct encodings must have distinct ETags: br=%q gz=%q", brETag, gzETag)
	}
	brReq.Header.Set("If-None-Match", brETag)
	br304 := httptest.NewRecorder()
	h.ServeHTTP(br304, brReq)
	if br304.Code != http.StatusNotModified {
		t.Fatalf("asset conditional status = %d, want 304", br304.Code)
	}
}

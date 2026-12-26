package webui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func BenchmarkWebUI_ServeSPAFallback_UniqueRoutes(b *testing.B) {
	h := Handler(benchAssets())
	routes := make([]string, 256)
	for i := range routes {
		routes[i] = fmt.Sprintf("/sessions/sess-%04d", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		req := httptest.NewRequest(http.MethodGet, routes[i&255], nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status=%d", rec.Code)
		}
	}
}

func BenchmarkWebUI_ServeIndex_DiskFS(b *testing.B) {
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><html><head><title>Kaji</title></head><body><div id='app'></div></body></html>"), 0o600); err != nil {
		b.Fatal(err)
	}
	assets, err := Dir(dir)
	if err != nil {
		b.Fatal(err)
	}
	h := Handler(assets)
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

func TestWebUISPAMissingTopDirAndExistingSubdir(t *testing.T) {
	assets := benchAssets()
	assets["assets/logo.svg"] = &fstest.MapFile{Data: []byte("<svg/>")}
	h := Handler(assets)

	// Missing top-level dir routes fall back to index.html for extensionless SPA paths, 404 for extensions.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sessions/abc-123", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("SPA route status = %d, want 200", rec.Code)
	}
	rec404 := httptest.NewRecorder()
	h.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/sessions/missing.js", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("missing extension under missing dir = %d, want 404", rec404.Code)
	}
	// Existing subdir asset is still served normally.
	recAsset := httptest.NewRecorder()
	h.ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/assets/logo.svg", nil))
	if recAsset.Code != http.StatusOK || recAsset.Body.String() != "<svg/>" {
		t.Fatalf("subdir asset = %d %q", recAsset.Code, recAsset.Body.String())
	}
}

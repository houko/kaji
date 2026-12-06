package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveWebUI(t *testing.T) {
	t.Setenv("KAJI_WEB_UI_ENABLED", "")
	t.Setenv("KAJI_WEB_UI_DIR", "")
	if h, err := resolveWebUI(false, ""); h != nil || err != nil {
		t.Fatalf("off by default: %v %v", h, err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<head></head>"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := resolveWebUI(false, dir)
	if err != nil || h == nil {
		t.Fatalf("a web build directory enables the UI: %v", err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), `name="kaji-daemon"`) {
		t.Fatalf("index without the same-origin hint: %q", rec.Body.String())
	}
	if _, err := resolveWebUI(false, t.TempDir()); err == nil {
		t.Fatal("a directory without index.html must be refused")
	}
	if _, embedded := embeddedWebUI(); !embedded {
		t.Setenv("KAJI_WEB_UI_ENABLED", "true")
		if _, err := resolveWebUI(false, ""); err == nil || !strings.Contains(err.Error(), "-tags webui") {
			t.Fatalf("enabling the UI without assets must explain how to get them, got %v", err)
		}
	}
	t.Setenv("KAJI_WEB_UI_ENABLED", "maybe")
	if _, err := resolveWebUI(false, ""); err == nil {
		t.Fatal("an invalid KAJI_WEB_UI_ENABLED must be refused")
	}
}

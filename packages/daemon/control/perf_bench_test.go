//go:build !js && !ios && !android

package control

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func BenchmarkControl_ProbeHealth(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok","serverId":"srv-bench-1"}`)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !probeHealth(addr, "srv-bench-1", time.Second) {
			b.Fatal("probeHealth returned false")
		}
	}
}

func BenchmarkControl_ParseHealthFast(b *testing.B) {
	raw := []byte(`{"status":"ok","serverId":"srv-bench-0123456789abcdef","version":"0.2.0.12","ready":true}`)
	b.ReportAllocs()
	for b.Loop() {
		ok, handled := parseHealthFast(raw, "srv-bench-0123456789abcdef")
		if !ok || !handled {
			b.Fatal("unexpected")
		}
	}
}

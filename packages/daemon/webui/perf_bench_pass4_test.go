package webui

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestWebUIPass4LockFreeAndHeadersParity(t *testing.T) {
	h := Handler(benchAssets())

	// Verify preferredEncoding fast paths and q=0 refusals.
	for _, tc := range []struct {
		hdr          string
		hasBr, hasGz bool
		want         int
	}{
		{"gzip, deflate, br", true, true, 1},
		{"gzip, deflate, br", false, true, 2},
		{"gzip, deflate, br, zstd", true, true, 1},
		{"br", true, true, 1},
		{"br", false, true, 0},
		{"gzip", true, true, 2},
		{"gzip", true, false, 0},
		{"br;q=0, gzip", true, true, 2},
		{"gzip;q=0, br;q=0", true, true, 0},
	} {
		if got := preferredEncoding(tc.hdr, tc.hasBr, tc.hasGz); got != tc.want {
			t.Errorf("preferredEncoding(%q, %v, %v) = %d, want %d", tc.hdr, tc.hasBr, tc.hasGz, got, tc.want)
		}
	}

	// Verify Range header still falls through to http.ServeContent even with Accept-Encoding.
	req := httptest.NewRequest(http.MethodGet, "/app.60b8d1deb2.wasm", nil)
	req.Header.Set("Accept-Encoding", "br")
	req.Header.Set("Range", "bytes=0-15")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.Len() != 16 {
		t.Fatalf("range request: status=%d len=%d", rec.Code, rec.Body.Len())
	}

	// Concurrent asset + 404 lookups under -race exercise lock-free metaMap reads and COW writes.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 50 {
				path := "/app.60b8d1deb2.wasm"
				if (g+i)%3 == 0 {
					path = "/missing.js"
				} else if (g+i)%5 == 0 {
					path = "/workspace/demo"
				}
				r := httptest.NewRequest(http.MethodGet, path, nil)
				r.Header.Set("Accept-Encoding", "gzip, deflate, br")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
			}
		})
	}
	wg.Wait()
}

func BenchmarkWebUI_ServeHashedAsset_Brotli_Parallel(b *testing.B) {
	h := Handler(benchAssets())
	// Warm metadata map once before parallel reads.
	warmReq := httptest.NewRequest(http.MethodGet, "/app.60b8d1deb2.wasm", nil)
	warmReq.Header.Set("Accept-Encoding", "gzip, deflate, br")
	h.ServeHTTP(httptest.NewRecorder(), warmReq)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		req := httptest.NewRequest(http.MethodGet, "/app.60b8d1deb2.wasm", nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate, br")
		for pb.Next() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("status=%d", rec.Code)
			}
		}
	})
}

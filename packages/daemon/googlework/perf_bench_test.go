//go:build !js

package googlework

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func BenchmarkGoogleWork_Inbox_6Messages_CPU(b *testing.B) {
	ctx := context.Background()
	s := Service{
		Email:  "author@example.org",
		Access: Access{Mail: true},
		Client: &http.Client{Transport: trace(func(r *http.Request) string {
			if strings.HasSuffix(r.URL.Path, "/messages") {
				return `{"messages":[{"id":"m1"},{"id":"m2"},{"id":"m3"},{"id":"m4"},{"id":"m5"},{"id":"m6"}]}`
			}
			return `{"threadId":"t1","payload":{"headers":[{"name":"Subject","value":"Quarterly planning update"},{"name":"From","value":"Alice <alice@example.org>"}]}}`
		})},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		items, err := s.Recent(ctx, Gmail)
		if err != nil || len(items) != 6 {
			b.Fatalf("items=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkGoogleWork_Inbox_6Messages_5msRTT(b *testing.B) {
	ctx := context.Background()
	s := Service{
		Email:  "author@example.org",
		Access: Access{Mail: true},
		Client: &http.Client{Transport: trace(func(r *http.Request) string {
			time.Sleep(5 * time.Millisecond)
			if strings.HasSuffix(r.URL.Path, "/messages") {
				return `{"messages":[{"id":"m1"},{"id":"m2"},{"id":"m3"},{"id":"m4"},{"id":"m5"},{"id":"m6"}]}`
			}
			id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			return fmt.Sprintf(`{"threadId":"t-%s","payload":{"headers":[{"name":"Subject","value":"Subject %s"},{"name":"From","value":"Sender %s <s@example.org>"}]}}`, id, id, id)
		})},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		items, err := s.Recent(ctx, Gmail)
		if err != nil || len(items) != 6 {
			b.Fatalf("items=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkGoogleWork_DraftEncode(b *testing.B) {
	d := Draft{
		To:      "Team Lead <team@example.org>",
		Subject: "Weekly engineering update — 2026-12-25",
		Body:    strings.Repeat("Here is a paragraph of plain text content in the email body.\n", 40),
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		raw, err := d.encode()
		if err != nil || len(raw) == 0 {
			b.Fatalf("err=%v len=%d", err, len(raw))
		}
	}
}

func BenchmarkGoogleWork_RecentDrive(b *testing.B) {
	ctx := context.Background()
	payload := `{"files":[` + strings.Repeat(`{"name":"Design Doc","modifiedTime":"2026-12-01T12:00:00Z","webViewLink":"https://drive.google.com/file/d/abc"},`, 11) + `{"name":"Final","modifiedTime":"2026-12-01T12:00:00Z","webViewLink":"https://drive.google.com/file/d/xyz"}]}`
	s := Service{
		Access: Access{Files: true},
		Client: &http.Client{Transport: trace(func(r *http.Request) string { return payload })},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		items, err := s.Recent(ctx, Docs)
		if err != nil || len(items) != 12 {
			b.Fatalf("items=%d err=%v", len(items), err)
		}
	}
}

func BenchmarkGoogleWork_ImportClient(b *testing.B) {
	doc := `{"installed":{"client_id":"1234567890-abcdef.apps.googleusercontent.com","client_secret":"GOCSPX-example-secret-value"}}`
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		c, err := Import(strings.NewReader(doc))
		if err != nil || c.ID == "" {
			b.Fatalf("err=%v", err)
		}
	}
}

var _ = io.Discard

func TestInboxParallelOrderAndError(t *testing.T) {
	ctx := t.Context()
	s := Service{
		Email:  "author@example.org",
		Access: Access{Mail: true},
		Client: &http.Client{Transport: trace(func(r *http.Request) string {
			if strings.HasSuffix(r.URL.Path, "/messages") {
				return `{"messages":[{"id":"m1"},{"id":"m2"},{"id":"m3"},{"id":"m4"}]}`
			}
			id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			if id == "m2" {
				return `{"threadId":"t2"}` // nil payload must be skipped
			}
			// Stagger latency in reverse order so out-of-order completion still yields deterministic ordering.
			if id == "m1" {
				time.Sleep(15 * time.Millisecond)
			}
			return fmt.Sprintf(`{"threadId":"t-%s","payload":{"headers":[{"name":"Subject","value":"Subj %s"},{"name":"FROM","value":"From %s"}]}}`, id, id, id)
		})},
	}
	items, err := s.Recent(ctx, Gmail)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("len=%d want 3: %+v", len(items), items)
	}
	wantTitles := []string{"Subj m1", "Subj m3", "Subj m4"}
	for i, w := range wantTitles {
		if items[i].Title != w {
			t.Fatalf("items[%d].Title = %q, want %q", i, items[i].Title, w)
		}
	}
}

func TestDraftEncodeChunkBoundaries(t *testing.T) {
	for _, n := range []int{1, 2, 3, 55, 56, 57, 58, 113, 114, 115, 250} {
		body := strings.Repeat("A", n)
		d := Draft{To: "team@example.org", Subject: "Boundary Test", Body: body}
		got, err := d.encode()
		if err != nil {
			t.Fatalf("len=%d err=%v", n, err)
		}
		if got == "" {
			t.Fatalf("len=%d empty encoded draft", n)
		}
	}
}

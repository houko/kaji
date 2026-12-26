//go:build !js

package eventhooks

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkSenderEmitFiltered(b *testing.B) {
	cfg := protocol.EventWebhookConfig{
		URL:    "http://127.0.0.1:9999/hook",
		Secret: "s3cret",
		Events: []string{protocol.HookSessionFinished, protocol.HookSessionFailed},
	}
	s := newSender("srv", "", func() protocol.EventWebhookConfig { return cfg }, slog.New(slog.NewTextHandler(io.Discard, nil)), 1024, time.Millisecond)
	defer s.Close(0)
	ev := protocol.HookEvent{Type: protocol.HookSessionStarted}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		s.Emit(ev)
	}
}

func BenchmarkSenderEmitParallel(b *testing.B) {
	var delivered atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		delivered.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cfg := protocol.EventWebhookConfig{
		URL:    srv.URL,
		Secret: "kaji_wh_bench_secret_1234567890",
		Events: []string{protocol.HookSessionFinished},
	}
	s := newSender("srv", "", func() protocol.EventWebhookConfig { return cfg }, slog.New(slog.NewTextHandler(io.Discard, nil)), 4096, time.Millisecond)
	defer s.Close(5 * time.Second)

	ev := protocol.HookEvent{
		Type: protocol.HookSessionFinished,
		Session: &protocol.HookSession{
			ID:       "ag-12345678",
			Title:    "Refactor benchmark runner",
			Provider: "claude",
			Model:    "claude-sonnet",
		},
		Turn: &protocol.HookTurn{
			ID:      "turn-1",
			Outcome: protocol.HookTurnCompleted,
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			s.Emit(ev)
		}
	})
}

func BenchmarkSenderDeliverOne(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	cfg := protocol.EventWebhookConfig{
		URL:    srv.URL,
		Secret: "kaji_wh_bench_secret_1234567890",
	}
	s := newSender("srv", "", func() protocol.EventWebhookConfig { return cfg }, slog.New(slog.NewTextHandler(io.Discard, nil)), 16, time.Millisecond)
	defer s.Close(0)

	d := delivery{
		id:        "evt-12345678",
		eventType: protocol.HookSessionFinished,
		body:      []byte(`{"id":"evt-12345678","type":"agent.finished","serverId":"srv","sequence":1}`),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := s.deliver(d); err != nil {
			b.Fatal(err)
		}
	}
}

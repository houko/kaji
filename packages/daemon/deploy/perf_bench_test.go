//go:build !js

package deploy

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBenchMask(stored map[string]string) *mask {
	r := secrets.NewRedactor(stored)
	return &mask{
		workspace: func() *secrets.Redactor { return r },
		values:    map[string]string{},
	}
}

func BenchmarkMaskOutput_PlainASCII(b *testing.B) {
	m := newBenchMask(map[string]string{"API_KEY": "sk-live-secret-token-value-12345", "DB_PASS": "super-secret-password"})
	const line = "2026-12-26T00:40:00Z INFO http.server handled GET /api/v1/workspaces/ws-1234/status 200 OK in 3.4ms\r\n"
	b.ReportAllocs()
	for b.Loop() {
		out := m.output(line)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkMaskOutput_ANSIAndSecrets(b *testing.B) {
	m := newBenchMask(map[string]string{"API_KEY": "sk-live-secret-token-value-12345"})
	m.add(flyToken, "fly-token-abcdef123456")
	const line = "\x1b[32mINFO\x1b[0m connecting with token=fly-token-abcdef123456 key=sk-live-secret-token-value-12345\r\n"
	b.ReportAllocs()
	for b.Loop() {
		out := m.output(line)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPrintable_Clean(b *testing.B) {
	const line = "2026-12-26T00:40:00Z INFO deployment web-prod-7f8b9c6d4-xk2p9 ready replicas=3/3\tlatency=12ms"
	b.ReportAllocs()
	for b.Loop() {
		if out := printable(line, "\t"); len(out) != len(line) {
			b.Fatal("changed")
		}
	}
}

func BenchmarkPrintable_ControlChars(b *testing.B) {
	const line = "hello \x1b[31mworld\u202e\x07 line\n\tsecond\x00end"
	b.ReportAllocs()
	for b.Loop() {
		if out := printable(line, "\t"); len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkMaskJSON(b *testing.B) {
	m := newBenchMask(map[string]string{"API_KEY": "sk-live-secret-token-value-12345"})
	m.add(flyToken, "fly-token-abcdef123456")
	raw := json.RawMessage(`{"kind":"Deployment","metadata":{"name":"web","namespace":"prod","labels":{"app":"web","tier":"backend"}},"spec":{"replicas":3,"template":{"spec":{"containers":[{"name":"web","image":"ghcr.io/acme/web:v1.2.3","env":[{"name":"API_KEY","value":"sk-live-secret-token-value-12345"},{"name":"PORT","value":"8080"}]}]}}}}`)
	b.ReportAllocs()
	for b.Loop() {
		out := m.json(raw)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkRunLogStream(b *testing.B) {
	s := New(Options{})
	b.Cleanup(s.Close)
	line := protocol.DeployLogLine{
		Time:     time.Now(),
		Instance: "web-01",
		Text:     "2026-12-26T00:40:00Z INFO handled request /api/health 200 OK 1.2ms",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		r := s.newRun("bench", "apply", "req")
		for range 200 {
			if !r.line(line) {
				b.Fatal("closed")
			}
		}
		r.mu.Lock()
		part := r.take()
		r.mu.Unlock()
		if len(part.Lines) != 200 {
			b.Fatalf("lines=%d", len(part.Lines))
		}
		r.end(nil)
	}
}

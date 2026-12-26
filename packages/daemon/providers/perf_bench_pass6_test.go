//go:build !js

package providers

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func BenchmarkIsPassingError_Status(b *testing.B) {
	texts := []string{
		"API Error: 529 Overloaded. This is a server-side issue, usually temporary — try again in a moment.",
		"unexpected status 503 Service Unavailable: Service unavailable, url: http://127.0.0.1:47341/v1/responses",
		"exceeded retry limit, last status: 429 Too Many Requests. Try again later.",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, s := range texts {
			if !IsPassingError(s) {
				b.Fatalf("expected passing for %q", s)
			}
		}
	}
}

func BenchmarkIsPassingError_Text(b *testing.B) {
	texts := []string{
		"API Error: Connection dropped (ECONNRESET). Check the gateway set in ANTHROPIC_BASE_URL, then try again.",
		"stream disconnected before completion: error sending request",
		`Post "https://api.example.com/v1/messages": dial tcp: lookup api.example.com: no such host`,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, s := range texts {
			if !IsPassingError(s) {
				b.Fatalf("expected passing for %q", s)
			}
		}
	}
}

func BenchmarkIsPassingError_Miss(b *testing.B) {
	longTail := "mcp server lost: connection reset by peer\n" + strings.Repeat("loading\n", 200) + `error: unknown model "gpt-nope"`
	texts := []string{
		"API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)",
		"claude exited with error: signal: killed",
		"codex CLI not found on PATH; install Codex or choose another provider",
		longTail,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, s := range texts {
			if IsPassingError(s) {
				b.Fatalf("unexpected passing for %q", s)
			}
		}
	}
}

func BenchmarkIsRefusedError(b *testing.B) {
	hit := []string{
		"Failed to authenticate. API Error: 401 Service unavailable",
		"Not logged in · Please run /login",
		"There's an issue with the selected model (opus-9). It may not exist or you may not have access to it.",
		"Your access token could not be refreshed. Please log out and sign in again.",
	}
	miss := []string{
		"API Error: 529 Overloaded",
		"claude exited with error: signal: killed",
		"open /repo/main.go: file not found",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, s := range hit {
			if !IsRefusedError(s) {
				b.Fatalf("expected refused for %q", s)
			}
		}
		for _, s := range miss {
			if IsRefusedError(s) {
				b.Fatalf("unexpected refused for %q", s)
			}
		}
	}
}

func BenchmarkClaudeFamilyAndModelName(b *testing.B) {
	models := []string{
		"opus",
		"sonnet[1m]",
		"claude-haiku-4-5-20251001",
		"claude-sonnet-4-6",
		"claude-opus-4-20250514",
		"custom-gateway-model-v2",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, m := range models {
			_ = claudeModelName(m)
		}
	}
}

func benchPNG(b *testing.B, w, h int) []byte {
	b.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, halves(w, h, false)); err != nil {
		b.Fatal(err)
	}
	return buf.Bytes()
}

func benchJPEG(b *testing.B, w, h int, rotated bool) []byte {
	b.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, halves(w, h, rotated), nil); err != nil {
		b.Fatal(err)
	}
	if !rotated {
		return buf.Bytes()
	}
	exif := []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	out := append([]byte{}, buf.Bytes()[:2]...)
	out = append(out, 0xff, 0xe1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(exif)+2))
	return append(append(out, exif...), buf.Bytes()[2:]...)
}

func BenchmarkReadyPicture_SmallPNGPassthrough(b *testing.B) {
	data := benchPNG(b, 800, 600)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		p, err := readyPicture(data)
		if err != nil || p.Data != nil {
			b.Fatalf("unexpected: err=%v data=%d", err, len(p.Data))
		}
	}
}

func BenchmarkReadyPicture_SmallJPEGPassthrough(b *testing.B) {
	data := benchJPEG(b, 800, 600, false)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		p, err := readyPicture(data)
		if err != nil || p.Data != nil {
			b.Fatalf("unexpected: err=%v data=%d", err, len(p.Data))
		}
	}
}

func BenchmarkReadyPicture_RotatedPhoneJPEG(b *testing.B) {
	data := benchJPEG(b, 2400, 1800, true)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		p, err := readyPicture(data)
		if err != nil || p.MimeType != "image/jpeg" || len(p.Data) == 0 {
			b.Fatalf("unexpected: err=%v mime=%s len=%d", err, p.MimeType, len(p.Data))
		}
	}
}

func BenchmarkReadyPicture_OversizedPNG(b *testing.B) {
	data := benchPNG(b, 3000, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		p, err := readyPicture(data)
		if err != nil || p.MimeType != "image/png" || len(p.Data) == 0 {
			b.Fatalf("unexpected: err=%v mime=%s len=%d", err, p.MimeType, len(p.Data))
		}
	}
}

func BenchmarkCodexTurnTokensObserve(b *testing.B) {
	rawMain := json.RawMessage(`{"threadId":"thr-1","turnId":"turn-2","tokenUsage":{"last":{"inputTokens":12000,"cachedInputTokens":9000,"outputTokens":450,"totalTokens":12450},"total":{"inputTokens":48000,"cachedInputTokens":35000,"outputTokens":1800,"totalTokens":49800},"modelContextWindow":200000}}`)
	rawSub := json.RawMessage(`{"threadId":"thr-sub-1","turnId":"turn-sub-1","tokenUsage":{"last":{"inputTokens":5000,"cachedInputTokens":3000,"outputTokens":200,"totalTokens":5200},"total":{"inputTokens":15000,"cachedInputTokens":9000,"outputTokens":600,"totalTokens":15600},"modelContextWindow":200000}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var c codexTurnTokens
		_, _ = c.observe(rawMain, "thr-1", "turn-2")
		_, _ = c.observe(rawSub, "thr-1", "turn-2")
		_, _ = c.observe(rawMain, "thr-1", "turn-2")
	}
}

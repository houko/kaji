//go:build !js

package secrets

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRedactorInPatternWithSpaceAndSpecialSecrets(t *testing.T) {
	r := NewRedactor(map[string]string{
		"WITH_SPACE":   "my secret token with spaces",
		"WITH_NEWLINE": "first line\nsecond line",
		"WITH_DOT":     "prefix.secret.value.",
		"SHORT_FOUR":   "ab cd",
	})
	samples := []string{
		"",
		"ordinary text without secrets ",
		"leak: my secret token with spaces here.",
		"multi\nfirst line\nsecond line\nend",
		"dot prefix.secret.value. tail",
		"short ab cd and partial ab c",
		"trailing partial my secret tok",
	}
	for _, s := range samples {
		want := r.redactSimple(s)
		if got := r.Redact(s); got != want {
			t.Fatalf("Redact(%q) = %q, want %q", s, got, want)
		}
		for _, chunk := range []int{1, 3, 7} {
			st := r.NewStream()
			var b strings.Builder
			for i := 0; i < len(s); i += chunk {
				b.WriteString(st.Write(s[i:min(i+chunk, len(s))]))
			}
			b.WriteString(st.Flush())
			if b.String() != want {
				t.Fatalf("%d-byte stream(%q) = %q, want %q", chunk, s, b.String(), want)
			}
		}
	}
	if cut := r.SafeCut("hello my secret"); cut != 6 {
		t.Fatalf("SafeCut with space-containing secret = %d, want 6", cut)
	}
	if tail := r.CutTail("with spaces!!!"); tail != len("with spaces") {
		t.Fatalf("CutTail with space-containing secret = %d, want %d", tail, len("with spaces"))
	}
}

func TestRedactor3ByteWuManberAllLengthsAndOffsets(t *testing.T) {
	for _, length := range []int{4, 5, 6, 7, 8, 12, 32} {
		val := strings.Repeat("Ab9_", 10)[:length]
		r := NewRedactor(map[string]string{"KEY": val})
		for pad := 0; pad <= 12; pad++ {
			s := strings.Repeat("x", pad) + val + strings.Repeat("y", pad)
			want := strings.Repeat("x", pad) + "[REDACTED:KEY]" + strings.Repeat("y", pad)
			if got := r.Redact(s); got != want {
				t.Fatalf("len=%d pad=%d: Redact = %q, want %q", length, pad, got, want)
			}
			st := r.NewStream()
			var out strings.Builder
			for i := 0; i < len(s); i += 2 {
				out.WriteString(st.Write(s[i:min(i+2, len(s))]))
			}
			out.WriteString(st.Flush())
			if out.String() != want {
				t.Fatalf("len=%d pad=%d: Stream = %q, want %q", length, pad, out.String(), want)
			}
		}
	}
}

func BenchmarkSealer_SealAndOpen(b *testing.B) {
	key, err := memoryKey()
	if err != nil {
		b.Fatal(err)
	}
	sl, err := newSealer(key)
	if err != nil {
		b.Fatal(err)
	}
	var adBuf [128]byte
	ad := appendAdditionalData(adBuf[:0], "workspace", "ws-123", "OPENAI_API_KEY")
	nonce, ct, err := sl.seal("sk-live-0123456789abcdef0123456789abcdef", ad)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("Open", func(b *testing.B) {
		b.ReportAllocs()
		var buf [128]byte
		for range b.N {
			a := appendAdditionalData(buf[:0], "workspace", "ws-123", "OPENAI_API_KEY")
			v, err := sl.open(nonce, ct, a)
			if err != nil || len(v) == 0 {
				b.Fatalf("open failed: %v", err)
			}
		}
	})
	b.Run("OpenBuf", func(b *testing.B) {
		b.ReportAllocs()
		var aBuf [128]byte
		var pBuf [256]byte
		for range b.N {
			a := appendAdditionalData(aBuf[:0], "workspace", "ws-123", "OPENAI_API_KEY")
			v, err := sl.openBuf(pBuf[:0], nonce, ct, a)
			if err != nil || len(v) == 0 {
				b.Fatalf("openBuf failed: %v", err)
			}
		}
	})
}

func BenchmarkService_List20Secrets(b *testing.B) {
	home := b.TempDir()
	st, err := store.Open(home)
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	svc := NewService(st, home)
	for i := range 20 {
		if _, err := svc.Set(protocol.SecretSetRequest{
			Scope: protocol.SecretScopeDaemon,
			Name:  fmt.Sprintf("SECRET_%02d", i),
			Value: fmt.Sprintf("sk-live-secret-value-%02d-abcdef0123456789", i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		infos, err := svc.List(protocol.SecretScopeDaemon, "")
		if err != nil || len(infos) != 20 {
			b.Fatalf("len=%d err=%v", len(infos), err)
		}
	}
}

//go:build !js

package secrets

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkNewRedactor_20Secrets(b *testing.B) {
	vals := make(map[string]string, 20)
	for i := range 20 {
		vals[fmt.Sprintf("SECRET_%02d", i)] = fmt.Sprintf("sk-live-secret-token-%02d-abcdef0123456789xyz", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		r := NewRedactor(vals)
		if r == nil {
			b.Fatal("nil redactor")
		}
	}
}

func BenchmarkSealer_Seal(b *testing.B) {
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
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		nonce, ct, err := sl.seal("sk-live-0123456789abcdef0123456789abcdef", ad)
		if err != nil || len(nonce) == 0 || len(ct) == 0 {
			b.Fatalf("seal failed: %v", err)
		}
	}
}

func BenchmarkService_Redactor_Cached(b *testing.B) {
	home := b.TempDir()
	st, err := store.Open(home)
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	svc := NewService(st, home)
	for i := range 10 {
		if _, err := svc.Set(protocol.SecretSetRequest{
			Scope: protocol.SecretScopeDaemon,
			Name:  fmt.Sprintf("DAEMON_KEY_%02d", i),
			Value: fmt.Sprintf("sk-live-daemon-secret-%02d-0123456789abcdef", i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	// Warm cache.
	if r := svc.Redactor(""); r == nil {
		b.Fatal("expected redactor")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if r := svc.Redactor(""); r == nil {
			b.Fatal("expected redactor")
		}
	}
}

func TestStreamWriteToParityAndIsolation(t *testing.T) {
	r := NewRedactor(map[string]string{
		"API_KEY": "sk-live-0123456789abcdef",
		"SHORT":   "abcd",
	})
	pieces := []string{
		"hello world ",
		"key=sk-live-012",
		"3456789abcdef tail ",
		"ab",
		"cd end",
	}
	want := r.Redact("hello world key=sk-live-0123456789abcdef tail abcd end")

	st := r.NewStream()
	var out []byte
	buf := make([]byte, 64)
	for _, p := range pieces {
		n := copy(buf, p)
		st.WriteTo(buf[:n], func(chunk string) {
			out = append(out, chunk...)
		})
		// Mutate caller buffer immediately after WriteTo to verify st.carry never aliases it.
		for i := range n {
			buf[i] = 'X'
		}
	}
	out = append(out, st.Flush()...)
	if string(out) != want {
		t.Fatalf("WriteTo = %q, want %q", string(out), want)
	}
}

func TestServiceListShortFlagParity(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := NewService(st, home)
	if _, err := svc.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "SHORT_KEY", Value: "short1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Set(protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "LONG_KEY", Value: "sk-live-0123456789abcdef0123456789"}); err != nil {
		t.Fatal(err)
	}
	infos, err := svc.List(protocol.SecretScopeDaemon, "")
	if err != nil || len(infos) != 2 {
		t.Fatalf("infos=%+v err=%v", infos, err)
	}
	byName := map[string]bool{}
	for _, info := range infos {
		byName[info.Name] = info.Short
	}
	if !byName["SHORT_KEY"] || byName["LONG_KEY"] {
		t.Fatalf("unexpected short flags: %+v", byName)
	}
}

func TestRedactorURLSpecialCharsParity(t *testing.T) {
	// Exhaustively verify isURLUnreserved only returns true when all three net/url encoders are identity no-ops.
	for c := 0; c < 256; c++ {
		s := string([]byte{byte(c)})
		if isURLUnreserved(s) {
			if url.QueryEscape(s) != s || url.PathEscape(s) != s || strings.TrimPrefix(url.UserPassword("u", s).String(), "u:") != s {
				t.Fatalf("isURLUnreserved(%q) returned true but net/url escapes it", s)
			}
		}
	}
	secret := "p@ss:w/rd?a=1#b+c d"
	r := NewRedactor(map[string]string{"DB_PASS": secret})
	userPass := strings.TrimPrefix(url.UserPassword("u", secret).String(), "u:")
	for _, sample := range []string{
		"raw=" + secret,
		"url=https://user:" + userPass + "@example.com/db",
		"query=" + url.QueryEscape(secret),
		"path=" + url.PathEscape(secret),
	} {
		got := r.Redact(sample)
		if got == sample || got == "" {
			t.Fatalf("expected redaction for %q, got %q", sample, got)
		}
	}
}

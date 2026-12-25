package protocol

import (
	"bytes"
	"testing"
)

func BenchmarkPackUnpackGitHostOutput(b *testing.B) {
	payload := bytes.Repeat([]byte("a1b2c3d4e5f6 10 10 1\nauthor Alice\nauthor-mail <alice@example.com>\nauthor-time 1700000000\nsummary optimize git blame parsing\nfilename main.go\n\treturn result\n"), 400) // ~60 KB

	b.Run("Pack", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(payload)))
		b.ResetTimer()
		for range b.N {
			out, packed := PackGitHostOutput(payload)
			if !packed || len(out) == 0 {
				b.Fatal("expected packed output")
			}
		}
	})

	packedData, ok := PackGitHostOutput(payload)
	if !ok {
		b.Fatal("expected packed data")
	}
	b.Run("Unpack", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(payload)))
		b.ResetTimer()
		for range b.N {
			out, err := UnpackGitHostOutput(packedData, true)
			if err != nil || len(out) != len(payload) {
				b.Fatalf("unpack failed: len=%d err=%v", len(out), err)
			}
		}
	})
}

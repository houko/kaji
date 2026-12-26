//go:build !js

package cmdutil

import (
	"bytes"
	"testing"
)

func BenchmarkWriteOutputJSON(b *testing.B) {
	sessions := makeBenchmarkSessions(200)
	prevFormat := FlagFormat
	prevJSON := FlagJSONOut
	FlagFormat = FormatJSON
	FlagJSONOut = true
	defer func() {
		FlagFormat = prevFormat
		FlagJSONOut = prevJSON
	}()
	var buf bytes.Buffer
	buf.Grow(128 * 1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		writeOutput(&buf, sessions, func() {})
		if buf.Len() == 0 {
			b.Fatal("empty")
		}
	}
}

package appicon

import "testing"

func BenchmarkPNG(b *testing.B) {
	if !Supported {
		b.Skip("unsupported platform")
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = PNG(Names[i%len(Names)])
	}
}

func BenchmarkName(b *testing.B) {
	inputs := []string{"ice", "sunset", "classic", "unknown", ""}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = Name(inputs[i%len(inputs)])
	}
}

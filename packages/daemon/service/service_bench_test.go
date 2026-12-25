//go:build !js && !ios && !android

package service

import "testing"

func BenchmarkRenderPlist(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = RenderPlist(testSpec)
	}
}

func BenchmarkRenderUnit(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = RenderUnit(testSpec)
	}
}

func BenchmarkSystemdQuote(b *testing.B) {
	inputs := []string{
		"/usr/bin/kaji",
		"/home/my dir/kaji",
		`PATH=/a:$HOME/b`,
		"100%",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, in := range inputs {
			_ = systemdQuote(in)
		}
	}
}

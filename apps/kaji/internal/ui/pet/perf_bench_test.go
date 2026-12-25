//go:build !js && !ios && !android

package pet

import "testing"

func BenchmarkCharacterLookup(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = Character("mira")
		_ = Character("ceo")
		_ = Character("unknown")
	}
}

func BenchmarkPacksLookup(b *testing.B) {
	_ = packs()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = packs()["mira"]
		_ = packs()["ken"]
	}
}

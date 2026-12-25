package theme

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkProviderMonoSVG(b *testing.B) {
	cases := []struct {
		name, provider, extends string
	}{
		{"claude", "claude", ""},
		{"codex", "codex", ""},
		{"gemini", "gemini", ""},
		{"extends", "custom-bot", "claude"},
		{"unknown", "nonexistent-provider", ""},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			// Warm once for comparison with cached paths.
			_ = ProviderMonoSVG(tc.provider, tc.extends)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_ = ProviderMonoSVG(tc.provider, tc.extends)
			}
		})
	}
}

func BenchmarkProviderIconSVG(b *testing.B) {
	_ = ProviderIconSVG("claude", "", true)
	_ = ProviderIconSVG("custom-bot", "codex", false)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = ProviderIconSVG("claude", "", true)
		_ = ProviderIconSVG("custom-bot", "codex", false)
		_ = ProviderIconSVG("demo", "", true)
	}
}

func BenchmarkProviderFill(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = ProviderFill("claude", "")
		_ = ProviderFill("custom-bot", "gemini")
		_ = ProviderFill("unknown", "")
	}
}

func BenchmarkCampusTheme(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = CampusTheme("")
		_ = CampusTheme("midnight")
	}
}

func BenchmarkPhoneTheme(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = PhoneTheme("")
		_ = PhoneTheme("claude")
	}
}

func BenchmarkVariantTheme(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = VariantTheme("ghostty")
		_ = VariantTheme("")
	}
}

func BenchmarkIdentityColors(b *testing.B) {
	keys := []string{"workspace-alpha", "workspace-beta", "kaji-desktop", "prod-api"}
	b.ReportAllocs()
	for b.Loop() {
		for _, k := range keys {
			name := DeriveIdentityName(k)
			_ = IdentityFill(name)
			_ = IdentityForeground(name, true)
			_ = IdentityTint(name, false)
		}
	}
}

func BenchmarkPluginTheme(b *testing.B) {
	plugins := []protocol.PluginManifest{
		{ID: "acme", Name: "Acme", Enabled: true, Themes: []protocol.PluginTheme{
			{ID: "ocean", Name: "Ocean", Light: map[string]string{"accent": "#006963"}, Dark: map[string]string{"accent": "#ffda90"}},
		}},
		{ID: "solar", Name: "Solar", Enabled: true, Themes: []protocol.PluginTheme{
			{ID: "dawn", Name: "Dawn", Light: map[string]string{"accent": "#c05621"}, Dark: map[string]string{"accent": "#f6ad55"}},
		}},
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = PluginTheme("solar/dawn", plugins)
		_ = PluginTheme("missing/none", plugins)
	}
}

func TestPluginThemeCacheInvalidation(t *testing.T) {
	plugins := []protocol.PluginManifest{
		{ID: "cachetest", Name: "CacheTest", Enabled: true, Themes: []protocol.PluginTheme{
			{ID: "t1", Name: "T1", Light: map[string]string{"accent": "#112233"}, Dark: map[string]string{"accent": "#445566"}},
		}},
	}
	first := PluginTheme("cachetest/t1", plugins)
	if first == nil {
		t.Fatal("expected theme")
	}
	second := PluginTheme("cachetest/t1", plugins)
	if second != first {
		t.Fatal("expected cached theme pointer on identical tokens")
	}
	// Mutating the plugin tokens must invalidate the cached theme.
	plugins[0].Themes[0].Light["accent"] = "#aabbcc"
	third := PluginTheme("cachetest/t1", plugins)
	if third == nil || third == first {
		t.Fatal("expected cache miss after token change")
	}
	if third.Light.Accent == first.Light.Accent {
		t.Fatalf("expected updated accent color, still got %v", third.Light.Accent)
	}
}

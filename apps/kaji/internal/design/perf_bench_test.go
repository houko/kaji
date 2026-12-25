package design

import (
	"strings"
	"testing"
)

func BenchmarkBriefGenerate(b *testing.B) {
	brief := Brief{
		Kind:    Web,
		Style:   "Bento",
		Text:    "Create a responsive product overview page with pricing tiers and interactive comparison cards.",
		Source:  "designs/web-abcdef123456.html",
		Element: "section#pricing > div.card:nth-child(2)",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = brief.Generate()
	}
}

func makeSampleDesignHTML() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><style>body{font-family:system-ui;background:#0b1020;color:#fff}.card{padding:16px;border:1px solid rgba(255,255,255,.1)}</style></head><body><main>`)
	for i := 0; i < 400; i++ {
		b.WriteString(`<section class="card"><h2>Feature &amp; Overview "Item"</h2><p>Compare <a href="#details">specs &gt; pricing</a> and check 'details' in real time.</p><svg viewBox="0 0 100 100"><circle cx="50" cy="50" r="40" fill="#6366f1"/></svg></section>`)
	}
	b.WriteString(`</main></body></html>`)
	return b.String()
}

func BenchmarkPreviewPicker(b *testing.B) {
	src := makeSampleDesignHTML()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Preview(src, false)
	}
}

func BenchmarkPreviewInteractive(b *testing.B) {
	src := makeSampleDesignHTML()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Preview(src, true)
	}
}

func BenchmarkElementHint(b *testing.B) {
	inputs := []string{
		"main > section#hero > button:nth-child(2) • Get Started",
		"  header\n\t  nav   >   a.primary   •   Sign\n   in  ",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ElementHint(inputs[i%len(inputs)])
	}
}

func BenchmarkValidPath(b *testing.B) {
	paths := []string{"designs/web-1234567890ab.html", "landing.html", "../escape.html", "designs/sub/file.html"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ValidPath(paths[i%len(paths)])
	}
}

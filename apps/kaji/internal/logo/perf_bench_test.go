package logo

import (
	"strings"
	"testing"
)

func makeSampleLogoPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><title>Kaji Logos</title><style>body{display:grid}</style></head><body><main>`)
	concepts := []struct {
		name string
		bg   string
		fg   string
	}{
		{
			name: "Harbour",
			bg:   `<defs><linearGradient id="g1" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#123456"/><stop offset="1" stop-color="#1f5f4a"/></linearGradient></defs><g data-layer="background"><rect width="1024" height="1024" fill="url(#g1)"/></g>`,
			fg:   `<g data-layer="foreground"><path d="M260 560h504l-90 150H350z" fill="#ffffff"/><path d="M490 220v300H310z" fill="#ffd184"/></g>`,
		},
		{
			name: "Anvil",
			bg:   `<g data-layer="background"><rect width="1024" height="1024" fill="#182032"/></g>`,
			fg:   `<g data-layer="foreground"><rect x="260" y="340" width="504" height="160" rx="40" fill="#ffffff"/><path d="M360 500h304l60 190H300z" fill="#f59e0b"/></g>`,
		},
		{
			name: "Spark",
			bg:   `<g data-layer="background"><rect width="1024" height="1024" fill="#0f172a"/></g>`,
			fg:   `<g data-layer="foreground"><polygon points="512,180 610,414 844,512 610,610 512,844 414,610 180,512 414,414" fill="#38bdf8"/></g>`,
		},
		{
			name: "Beacon",
			bg:   `<g data-layer="background"><rect width="1024" height="1024" fill="#1e1b4b"/></g>`,
			fg:   `<g data-layer="foreground"><circle cx="512" cy="512" r="280" fill="none" stroke="#ffffff" stroke-width="72"/><circle cx="512" cy="512" r="110" fill="#a855f7"/></g>`,
		},
	}
	for _, c := range concepts {
		b.WriteString(`<section><h2>`)
		b.WriteString(c.name)
		b.WriteString(`</h2><svg data-logo="`)
		b.WriteString(c.name)
		b.WriteString(`" viewBox="0 0 1024 1024" xmlns="http://www.w3.org/2000/svg">`)
		b.WriteString(c.bg)
		b.WriteString(c.fg)
		b.WriteString(`</svg></section>`)
	}
	b.WriteString(`</main></body></html>`)
	return b.String()
}

func BenchmarkParse(b *testing.B) {
	page := makeSampleLogoPage()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		concepts := Parse(page)
		if len(concepts) != 4 {
			b.Fatalf("got %d concepts", len(concepts))
		}
	}
}

func BenchmarkConceptDocuments(b *testing.B) {
	c := Parse(makeSampleLogoPage())[0]
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = c.Master()
		_ = c.Rounded()
		_ = c.Mac()
		_ = c.AndroidBackground()
		_ = c.AndroidForeground()
		_ = c.AndroidRound()
	}
}

func BenchmarkCheck(b *testing.B) {
	c := Parse(makeSampleLogoPage())[0]
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		checked := c.Check()
		if len(checked.Issues) != 0 {
			b.Fatalf("unexpected issues: %+v", checked.Issues)
		}
	}
}

func BenchmarkExport(b *testing.B) {
	c := Parse(makeSampleLogoPage())[0].Check()
	if len(c.Ready()) != len(Formats) {
		b.Fatalf("not all formats ready: %v", c.Issues)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		data, err := c.Export()
		if err != nil || len(data) == 0 {
			b.Fatalf("export failed: %v", err)
		}
	}
}

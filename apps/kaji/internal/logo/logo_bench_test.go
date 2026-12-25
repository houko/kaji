package logo

import (
	"strings"
	"testing"
)

func benchPage() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><title>Logo Concepts</title><style>svg{width:200px}</style></head><body><main>`)
	names := []string{"Harbour", "Compass", "Lantern", "Forge"}
	for _, name := range names {
		b.WriteString(`<section><h2>` + name + `</h2>`)
		b.WriteString(`<svg data-logo="` + name + `" viewBox="0 0 1024 1024" width="256" height="256" class="preview">`)
		b.WriteString(`<defs><linearGradient id="bg-` + name + `" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#1f5f4a"/><stop offset="1" stop-color="#0f3d2e"/></linearGradient></defs>`)
		b.WriteString(`<title>` + name + ` icon</title>`)
		b.WriteString(`<g data-layer="background"><rect x="0" y="0" width="1024" height="1024" fill="url(#bg-` + name + `)"/></g>`)
		b.WriteString(`<g data-layer="foreground"><circle cx="512" cy="512" r="300" fill="#ffffff"/><path d="M360 560h304l-64 120H424z" fill="#1f5f4a"/></g>`)
		b.WriteString(`</svg></section>`)
	}
	b.WriteString(`</main></body></html>`)
	return b.String()
}

func benchConcept() Concept {
	all := Parse(benchPage())
	return all[0]
}

func BenchmarkParse(b *testing.B) {
	page := benchPage()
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
	c := benchConcept()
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
	c := benchConcept()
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
	c := benchConcept().Check()
	if len(c.Ready()) != len(Formats) {
		b.Fatalf("unexpected ready: %v", c.Ready())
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

func BenchmarkFileName(b *testing.B) {
	c := Concept{Name: "Green Harbour Icon v2!"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = c.FileName()
	}
}

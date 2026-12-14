package design

import (
	"strings"
	"testing"
)

func TestVersionNeverTargetsOriginal(t *testing.T) {
	b := Brief{Kind: Slides, Style: "Bento", Text: "Quarterly update"}
	first := b.Generate()
	b.Source = first.Path
	b.Element = "h1 Quarterly update"
	next := b.Generate()
	if next.Path == first.Path || !ValidPath(next.Path) || !strings.HasPrefix(next.Path, "designs/") {
		t.Fatal(first.Path, next.Path)
	}
	for _, part := range []string{first.Path, next.Path, b.Element, b.Text, "slides", "#FAD4C0"} {
		if !strings.Contains(next.Prompt, part) {
			t.Errorf("missing %q", part)
		}
	}
}

func TestProjectStyleAndHandoff(t *testing.T) {
	b := Brief{Text: "Landing", Kind: Web}
	if !strings.Contains(b.Generate().Prompt, "DESIGN.md") {
		t.Fatal("missing project style")
	}
	for _, path := range []string{"../demo.html", "designs/../app.html", "/demo.html", "src/demo.html", "designs/a.js", "a\nb.html", "a\\b.html"} {
		if ValidPath(path) {
			t.Errorf("accepted %q", path)
		}
	}
	for _, path := range []string{"landing page.HTML", "designs/one.html"} {
		if !ValidPath(path) || !strings.Contains(Handoff(path), path) {
			t.Errorf("invalid handoff for %q", path)
		}
	}
}

func TestPreviewIsolatesArtifact(t *testing.T) {
	source := `</iframe><script>parent.open("https://example.org")</script>`
	for _, run := range []bool{false, true} {
		page := Preview(source, run)
		if strings.Contains(page, source) || !strings.Contains(page, `sandbox="allow-scripts"`) || strings.Contains(page, "allow-same-origin") || strings.Contains(page, "script-src &#39;unsafe-inline&#39;") != run {
			t.Fatalf("incorrect preview boundary, interactive=%t", run)
		}
	}
	if ElementHint(strings.Repeat("x", 501)) != "" || ElementHint("header\n  Login") != "header Login" {
		t.Fatal("invalid element hint handling")
	}
}

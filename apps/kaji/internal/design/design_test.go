package design

import (
	"html"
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

func TestRevisionKeepsFormat(t *testing.T) {
	deck := Brief{Kind: Slides, Text: "Quarterly update"}.Generate()
	for source, want := range map[string]string{deck.Path: Slides, "designs/app-one.html": App, "landing.html": Web, "slideshow.html": Web} {
		if next := (Brief{Kind: Web, Source: source, Text: "Shorter"}).Generate(); KindOf(next.Path) != want {
			t.Errorf("a revision of %s became %s, want %s", source, next.Path, want)
		}
	}
}

// The policy forbids any base, so the frame's own has to come first; without it "#section" links load the page around the frame.
func TestPreviewLinksStayInDesign(t *testing.T) {
	for _, run := range []bool{false, true} {
		page := html.UnescapeString(Preview("<a href='#walks'>Walks</a>", run))
		if !strings.Contains(page, "background:#fff") {
			t.Errorf("interactive=%t: a page without a background would show the app's", run)
		}
		base, policy := strings.Index(page, `<base href="about:srcdoc">`), strings.Index(page, "Content-Security-Policy")
		if base < 0 || base > policy {
			t.Errorf("interactive=%t: base at %d, policy at %d", run, base, policy)
		}
	}
}

func TestNameSaysWhatItIs(t *testing.T) {
	for text, want := range map[string]string{
		"A weekend field guide for the coastal trail, on phones": "designs/web-weekend-field-guide-coastal-",
		"周末海岸徒步指南":                                               "designs/web-",
		"../../etc/passwd":                                       "designs/web-etc-passwd-",
	} {
		got := Brief{Kind: Web, Text: text}.Generate()
		if !strings.HasPrefix(got.Path, want) || len(got.Path) != len(want)+len("abcdef.html") || !ValidPath(got.Path) {
			t.Errorf("%q became %s", text, got.Path)
		}
		if !strings.Contains(got.Prompt[:min(120, len(got.Prompt))], got.Path) {
			t.Error("the prompt does not start with its file")
		}
		next := Brief{Kind: Web, Source: got.Path, Text: "Make the title smaller"}.Generate()
		if next.Path == got.Path || !strings.HasPrefix(next.Path, want) || len(next.Path) != len(got.Path) {
			t.Errorf("a revision of %s became %s", got.Path, next.Path)
		}
	}
}

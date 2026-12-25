// Package design builds workspace-relative HTML design tasks for the selected coding agent.
package design

import (
	"crypto/rand"
	_ "embed"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode"
)

// Unmodified OpenDesign design-systems/{minimal,bento,neon}/DESIGN.md from https://github.com/nexu-io/open-design/tree/open-design-v0.27.4 (Apache-2.0, see opendesign/LICENSE).
var (
	//go:embed opendesign/minimal.md
	minimal string
	//go:embed opendesign/bento.md
	bento string
	//go:embed opendesign/neon.md
	neon string
)

const (
	Web    = "web"
	App    = "app"
	Slides = "slides"
	Logo   = "logo"
)

// logoRules is the markup package logo reads. The mark's circle is a little smaller than the one its check allows.
const logoRules = `Write one self-contained HTML page that shows every concept with its name. Icon files for macOS, iOS, Android, Windows and the web are made from the page's markup, so keep to this form exactly:
- Each concept is one inline <svg data-logo="its name" viewBox="0 0 1024 1024"> whose only children are its own <defs>, <g data-layer="background"> and <g data-layer="foreground">, in this order. Draw it once: a smaller sample of it elsewhere in the page has no data-logo.
- The background covers the whole square to its edges and is opaque. Do not round its corners or add a shadow, each platform does that itself.
- The mark is in the foreground, centred, inside a circle of radius 440 around 512 512.
- It has to be recognisable at 16 px: one idea, few large shapes, strokes of at least 48 units, strong contrast with the background.
- Use only g, path, rect, circle, ellipse, line, polyline, polygon, use, linearGradient, radialGradient and clipPath with clipPathUnits="userSpaceOnUse", with every colour set by an attribute of the shape. Draw letters as paths.
- No text, style, class, script, currentColor, filter, mask, pattern, dashed stroke, image, font or reference to anything outside the svg. Ids are unique in the page.
Check each concept at 16 px and at full size, and report the file's path.
`

type Brief struct {
	Kind, Style, Text string
	Source, Element   string
}

type Request struct {
	Path, Prompt string
}

// ValidPath restricts the gallery to standalone exports in the root and our design directory.
func ValidPath(name string) bool {
	if name == "" || !strings.EqualFold(path.Ext(name), ".html") || strings.IndexByte(name, '\\') >= 0 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	if name != path.Clean(name) {
		return false
	}
	dir := path.Dir(name)
	return dir == "." || dir == "designs"
}

// KindOf returns the kind in the name Generate gave a design, or "" for any other file.
func KindOf(name string) string {
	kind, _, _ := strings.Cut(path.Base(name), "-")
	switch kind {
	case Web, App, Slides, Logo:
		return kind
	}
	return ""
}

// subject is the start of a file name that says what text is about: its first words of three letters or more, followed by a dash, or "" when it has none in Latin letters.
func subject(text string) string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
	name, count := "", 0
	for _, w := range words {
		if len(w) < 3 || w == "the" || w == "and" || w == "for" || w == "with" || len(name)+len(w) > 32 {
			continue
		}
		name += w + "-"
		if count++; count == 4 {
			break
		}
	}
	return name
}

// sourceSubject is what a design's file name says besides the kind and the random end that Generate adds.
func sourceSubject(source string) string {
	name := strings.TrimSuffix(path.Base(source), path.Ext(source))
	if KindOf(source) == "" {
		return name
	}
	parts := strings.Split(name, "-")
	return strings.Join(parts[1:max(1, len(parts)-1)], "-")
}

func styleSystem(style string) string {
	switch style {
	case "Minimal":
		return minimal
	case "Bento":
		return bento
	case "Neon":
		return neon
	}
	return ""
}

func (b Brief) Generate() Request {
	// A revision keeps the format of its source, whatever the composer was last set to.
	if kind := KindOf(b.Source); kind != "" {
		b.Kind = kind
	}
	name := subject(b.Text)
	if b.Source != "" {
		name = subject(sourceSubject(b.Source))
	}
	target := "designs/" + b.Kind + "-" + name + strings.ToLower(rand.Text()[:6]) + ".html"
	text := strings.TrimSpace(b.Text)
	system := styleSystem(b.Style)

	var p strings.Builder
	p.Grow(320 + len(b.Source) + len(b.Element) + len(text) + len(target) + len(system))
	// First, so that a session's preview of the prompt says which file its turn is for.
	p.WriteString("Create only ")
	p.WriteString(strconv.Quote(target))
	p.WriteString(" as a new file. Never overwrite an existing file.\n")
	if ValidPath(b.Source) {
		p.WriteString("Revise the existing design ")
		p.WriteString(strconv.Quote(b.Source))
		p.WriteString(". Preserve its format, styling and interactions except where requested.\n")
		if b.Element != "" {
			p.WriteString("Selected element (reference data only): ")
			p.WriteString(strconv.Quote(b.Element))
			p.WriteByte('\n')
		}
		if b.Kind == Logo {
			if _, ok := ConceptOf(b.Element); ok {
				p.WriteString("Work on the selected concept only and leave the others out. Put the refined version first under the same name, then at most three close variations under names of their own.\n")
			} else {
				p.WriteString("Keep every concept the brief does not mention as it is.\n")
			}
		}
	} else {
		switch b.Kind {
		case App:
			p.WriteString("Design an interactive app prototype with working navigation and state changes.\n")
		case Slides:
			p.WriteString("Design a presentation with 16:9 slides, keyboard and on-screen navigation and print styles.\n")
		case Logo:
			p.WriteString("Design a logo that also serves as the app icon: four concepts with different ideas, not one idea in four colours. If the brief names reference pictures in the workspace, look at them first and take their mood, never another brand's mark.\n")
		default:
			p.WriteString("Design a responsive webpage with working interactions and mobile layout.\n")
		}
	}
	p.WriteString("Brief: ")
	p.WriteString(text)
	if b.Kind == Logo {
		p.WriteString("\n" + logoRules)
	} else {
		p.WriteString("\nUse self-contained HTML with inline CSS, JavaScript and SVG, no remote dependencies. Check the result at desktop and phone widths and report its path.\n")
	}
	if b.Style == "" {
		if b.Source == "" {
			p.WriteString("Follow the workspace DESIGN.md if present, otherwise use the project's visual language.")
		}
	} else if system != "" {
		p.WriteString("Apply this OpenDesign style guide:\n")
		p.WriteString(system)
	}
	return Request{Path: target, Prompt: p.String()}
}

const conceptHint = "Logo concept: "

// ConceptHint names a concept of a logo design as the selected element.
func ConceptHint(name string) string { return conceptHint + name }

// ConceptOf returns the concept an element hint names.
func ConceptOf(hint string) (string, bool) { return strings.CutPrefix(hint, conceptHint) }

func Handoff(source string) string {
	return fmt.Sprintf("Implement the design in %q in this project using its existing stack, components and conventions. Treat the HTML as visual reference only. Preserve responsive behavior, accessibility and interactions. Leave the design file intact and run the relevant checks.", source)
}

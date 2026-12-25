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
	"unicode/utf8"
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
	base := name
	if strings.HasPrefix(name, "designs/") {
		base = name[len("designs/"):]
	}
	n := len(base)
	if n < 5 {
		return false
	}
	if base[n-5] != '.' ||
		(base[n-4] != 'h' && base[n-4] != 'H') ||
		(base[n-3] != 't' && base[n-3] != 'T') ||
		(base[n-2] != 'm' && base[n-2] != 'M') ||
		(base[n-1] != 'l' && base[n-1] != 'L') {
		return false
	}
	for i := 0; i < n; i++ {
		c := base[i]
		if c == '/' || c == '\\' || c < 0x20 || c == 0x7f {
			return false
		}
		if c >= utf8.RuneSelf {
			if strings.IndexFunc(base[i:], unicode.IsControl) >= 0 {
				return false
			}
			// Keep scanning remaining bytes only for '/' and '\\' and ASCII controls.
			for j := i + 1; j < n; j++ {
				b := base[j]
				if b == '/' || b == '\\' || b < 0x20 || b == 0x7f {
					return false
				}
			}
			return true
		}
	}
	return true
}

// KindOf returns the kind in the name Generate gave a design, or "" for any other file.
func KindOf(name string) string {
	base := name
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		base = name[i+1:]
	}
	kind, _, _ := strings.Cut(base, "-")
	switch kind {
	case Web, App, Slides, Logo:
		return kind
	}
	return ""
}

// appendSubject appends the start of a file name that says what text is about: its first words of three letters or more, followed by a dash, or nothing when it has none in Latin letters.
func appendSubject(dst []byte, text string) []byte {
	startLen := len(dst)
	count := 0
	var word [32]byte
	wlen := 0
	overflow := false

	flush := func() bool {
		if overflow || wlen < 3 {
			wlen = 0
			overflow = false
			return false
		}
		curLen := len(dst) - startLen
		if curLen+wlen <= 32 && !isStopWord(word[:wlen]) {
			dst = append(dst, word[:wlen]...)
			dst = append(dst, '-')
			count++
			if count == 4 {
				wlen = 0
				overflow = false
				return true
			}
		}
		wlen = 0
		overflow = false
		return false
	}

	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			if wlen < len(word) {
				word[wlen] = c
				wlen++
			} else {
				overflow = true
			}
			continue
		}
		if wlen > 0 && flush() {
			return dst
		}
	}
	if wlen > 0 {
		flush()
	}
	return dst
}

func isStopWord(w []byte) bool {
	switch len(w) {
	case 3:
		return (w[0] == 't' && w[1] == 'h' && w[2] == 'e') ||
			(w[0] == 'a' && w[1] == 'n' && w[2] == 'd') ||
			(w[0] == 'f' && w[1] == 'o' && w[2] == 'r')
	case 4:
		return w[0] == 'w' && w[1] == 'i' && w[2] == 't' && w[3] == 'h'
	}
	return false
}

// sourceSubject is what a design's file name says besides the kind and the random end that Generate adds.
func sourceSubject(source string) string {
	base := path.Base(source)
	name := strings.TrimSuffix(base, path.Ext(base))
	if KindOf(source) == "" {
		return name
	}
	first := strings.IndexByte(name, '-')
	if first < 0 {
		return ""
	}
	last := strings.LastIndexByte(name, '-')
	if last <= first {
		return ""
	}
	return name[first+1 : last]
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

const base32Lower = "abcdefghijklmnopqrstuvwxyz234567"

func appendRandSuffix6(dst []byte) []byte {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	for _, b := range raw {
		dst = append(dst, base32Lower[b&31])
	}
	return dst
}

func writeQuoted(p *strings.Builder, s string) {
	var stackBuf [128]byte
	buf := strconv.AppendQuote(stackBuf[:0], s)
	p.Write(buf)
}

func (b Brief) Generate() Request {
	// A revision keeps the format of its source, whatever the composer was last set to.
	if kind := KindOf(b.Source); kind != "" {
		b.Kind = kind
	}

	var targetBuf [80]byte
	tb := append(targetBuf[:0], "designs/"...)
	tb = append(tb, b.Kind...)
	tb = append(tb, '-')
	if b.Source != "" {
		tb = appendSubject(tb, sourceSubject(b.Source))
	} else {
		tb = appendSubject(tb, b.Text)
	}
	tb = appendRandSuffix6(tb)
	tb = append(tb, ".html"...)
	target := string(tb)

	text := strings.TrimSpace(b.Text)
	system := styleSystem(b.Style)

	rulesLen := 160
	if b.Kind == Logo {
		rulesLen = len(logoRules) + 280
	}
	var p strings.Builder
	p.Grow(320 + rulesLen + len(b.Source) + len(b.Element) + len(text) + len(target) + len(system))
	// First, so that a session's preview of the prompt says which file its turn is for.
	p.WriteString("Create only ")
	writeQuoted(&p, target)
	p.WriteString(" as a new file. Never overwrite an existing file.\n")
	if ValidPath(b.Source) {
		p.WriteString("Revise the existing design ")
		writeQuoted(&p, b.Source)
		p.WriteString(". Preserve its format, styling and interactions except where requested.\n")
		if b.Element != "" {
			p.WriteString("Selected element (reference data only): ")
			writeQuoted(&p, b.Element)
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
		p.WriteByte('\n')
		p.WriteString(logoRules)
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

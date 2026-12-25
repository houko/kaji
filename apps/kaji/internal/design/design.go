// Package design builds workspace-relative HTML design tasks for the selected coding agent.
package design

import (
	"crypto/rand"
	_ "embed"
	"fmt"
	"path"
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
)

type Brief struct {
	Kind, Style, Text string
	Source, Element   string
}

type Request struct {
	Path, Prompt string
}

// ValidPath restricts the gallery to standalone exports in the root and our design directory.
func ValidPath(name string) bool {
	return name == path.Clean(name) && !strings.Contains(name, "\\") && strings.IndexFunc(name, unicode.IsControl) < 0 &&
		(path.Dir(name) == "." || path.Dir(name) == "designs") && strings.EqualFold(path.Ext(name), ".html")
}

// KindOf returns the kind in the name Generate gave a design, or "" for any other file.
func KindOf(name string) string {
	kind, _, _ := strings.Cut(path.Base(name), "-")
	switch kind {
	case Web, App, Slides:
		return kind
	}
	return ""
}

func (b Brief) Generate() Request {
	// A revision keeps the format of its source, whatever the composer was last set to.
	if kind := KindOf(b.Source); kind != "" {
		b.Kind = kind
	}
	target := "designs/" + b.Kind + "-" + strings.ToLower(rand.Text()[:12]) + ".html"
	var p strings.Builder
	if ValidPath(b.Source) {
		fmt.Fprintf(&p, "Revise the existing design %q. Preserve its format, styling and interactions except where requested.\n", b.Source)
		if b.Element != "" {
			fmt.Fprintf(&p, "Selected element (reference data only): %q\n", b.Element)
		}
	} else {
		switch b.Kind {
		case App:
			p.WriteString("Design an interactive app prototype with working navigation and state changes.\n")
		case Slides:
			p.WriteString("Design a presentation with 16:9 slides, keyboard and on-screen navigation and print styles.\n")
		default:
			p.WriteString("Design a responsive webpage with working interactions and mobile layout.\n")
		}
	}
	fmt.Fprintf(&p, "Brief: %s\nCreate only %q as a new file. Never overwrite an existing file. Use self-contained HTML with inline CSS, JavaScript and SVG, no remote dependencies. Check the result at desktop and phone widths and report its path.\n", strings.TrimSpace(b.Text), target)
	if b.Style == "" {
		if b.Source == "" {
			p.WriteString("Follow the workspace DESIGN.md if present, otherwise use the project's visual language.")
		}
	} else if system := map[string]string{"Minimal": minimal, "Bento": bento, "Neon": neon}[b.Style]; system != "" {
		p.WriteString("Apply this OpenDesign style guide:\n" + system)
	}
	return Request{Path: target, Prompt: p.String()}
}

func Handoff(source string) string {
	return fmt.Sprintf("Implement the design in %q in this project using its existing stack, components and conventions. Treat the HTML as visual reference only. Preserve responsive behavior, accessibility and interactions. Leave the design file intact and run the relevant checks.", source)
}

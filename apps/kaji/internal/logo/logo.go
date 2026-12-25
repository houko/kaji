// Package logo reads the concepts out of a logo design, checks them and turns one into the icon files of every platform.
package logo

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	// Canvas is the side of the square every concept is drawn on.
	Canvas = 1024
	// maxConcepts bounds the work a page from anywhere can ask for. The prompt asks for four.
	maxConcepts = 16
	maxName     = 40
)

// Concept is one logo of a design, taken apart into its two layers. Defs, Background and Foreground are SVG markup.
type Concept struct {
	Name   string
	Issues []Issue

	attrs                        string // of the root, inherited by the layers
	defs, background, foreground string
}

// Parse returns the concepts of a page in their order, each with what is wrong with its markup. Check looks at the picture.
func Parse(page string) []Concept {
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return nil
	}
	var concepts []Concept
	names := make(map[string]bool)
	for n := doc; n != nil && len(concepts) < maxConcepts; {
		if n.Type == html.ElementNode && n.Namespace == "svg" && n.Data == "svg" {
			if name, ok := attr(n, "data-logo"); ok {
				c := read(n)
				c.Name = unique(names, name, len(concepts)+1)
				concepts = append(concepts, c)
				n = after(n)
				continue
			}
		}
		if n.FirstChild != nil {
			n = n.FirstChild
		} else {
			n = after(n)
		}
	}
	return concepts
}

// after is the node that follows n and everything in it.
func after(n *html.Node) *html.Node {
	for ; n != nil; n = n.Parent {
		if n.NextSibling != nil {
			return n.NextSibling
		}
	}
	return nil
}

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func unique(names map[string]bool, name string, number int) string {
	name = strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(name) > maxName {
		name = string([]rune(name)[:maxName])
	}
	if name == "" {
		name = strconv.Itoa(number)
	}
	free := name
	for i := 2; names[free]; i++ {
		free = name + " " + strconv.Itoa(i)
	}
	names[free] = true
	return free
}

func read(svg *html.Node) Concept {
	c := Concept{}
	if box, _ := attr(svg, "viewBox"); !squareBox(box) {
		c.report(BadCanvas, box)
	}
	var defs, background, foreground strings.Builder
	for n := range svg.ChildNodes() {
		switch {
		case n.Type == html.TextNode && strings.TrimSpace(n.Data) == "", n.Type == html.CommentNode:
		case n.Type != html.ElementNode:
			c.report(Loose, "text")
		case described(n):
		case definition(n.Data):
			c.write(&defs, n)
		case n.Data == "g" && layer(n) == "background" && background.Len() == 0:
			c.write(&background, n)
		case n.Data == "g" && layer(n) == "foreground" && foreground.Len() == 0:
			c.write(&foreground, n)
		default:
			// Named as what it is when it could not be drawn in a layer either.
			before := len(c.Issues)
			c.write(new(strings.Builder), n)
			if len(c.Issues) == before {
				c.report(Loose, "<"+n.Data+">")
			}
		}
	}
	c.defs, c.background, c.foreground = defs.String(), background.String(), foreground.String()
	if c.background == "" {
		c.report(NoBackground, "")
	}
	if c.foreground == "" {
		c.report(NoForeground, "")
	}
	var attrs strings.Builder
	for _, a := range svg.Attr {
		// What places the picture in its page means nothing in a file of its own.
		switch a.Key {
		case "xmlns", "viewBox", "width", "height", "x", "y", "id", "class", "style", "version", "preserveAspectRatio", "overflow", "role", "focusable", "xlink":
			continue
		}
		if strings.HasPrefix(a.Key, "data-") || strings.HasPrefix(a.Key, "aria-") {
			continue
		}
		c.attribute(&attrs, svg, a)
	}
	c.attrs = attrs.String()
	return c
}

func squareBox(box string) bool {
	fields := strings.FieldsFunc(box, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(fields) != 4 {
		return false
	}
	for i, want := range []float64{0, 0, Canvas, Canvas} {
		if v, err := strconv.ParseFloat(fields[i], 64); err != nil || v != want {
			return false
		}
	}
	return true
}

func layer(n *html.Node) string {
	name, _ := attr(n, "data-layer")
	return name
}

// described reports whether n is words about the picture. They are left out of the files.
func described(n *html.Node) bool {
	return n.Data == "title" || n.Data == "desc" || n.Data == "metadata"
}

func definition(name string) bool {
	switch name {
	case "defs", "linearGradient", "radialGradient", "clipPath":
		return true
	}
	return false
}

func shape(name string) bool {
	switch name {
	case "g", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "use", "stop":
		return true
	}
	return definition(name)
}

// write appends n as XML, which html.Render does not promise, and reports what the files could not hold.
func (c *Concept) write(w *strings.Builder, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		if strings.TrimSpace(n.Data) != "" {
			c.report(Unsupported, "text")
		}
		return
	case html.ElementNode:
	default:
		return
	}
	if described(n) {
		return
	}
	if n.Namespace != "svg" || !shape(n.Data) {
		c.report(Unsupported, "<"+n.Data+">")
		return
	}
	w.WriteByte('<')
	w.WriteString(n.Data)
	for _, a := range n.Attr {
		c.attribute(w, n, a)
	}
	if n.FirstChild == nil {
		w.WriteString("/>")
		return
	}
	w.WriteByte('>')
	for child := range n.ChildNodes() {
		c.write(w, child)
	}
	w.WriteString("</" + n.Data + ">")
}

func (c *Concept) attribute(w *strings.Builder, n *html.Node, a html.Attribute) {
	key, value := a.Key, strings.TrimSpace(a.Val)
	lower := strings.ToLower(value)
	switch {
	case a.Namespace == "xlink" && key == "href":
	case a.Namespace != "" || key == "xmlns" || strings.HasPrefix(key, "data-") || strings.HasPrefix(key, "aria-"):
		return
	case key == "class" || strings.HasPrefix(key, "on"):
		// The page's style sheet is not part of a file, so a class would lose its look there.
		c.report(Unsupported, key)
		return
	case strings.Contains(lower, "currentcolor"):
		c.report(Unsupported, "currentColor")
		return
	case strings.Contains(lower, "var("):
		c.report(Unsupported, "var()")
		return
	case strings.IndexFunc(key, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-'
	}) >= 0:
		c.report(Unsupported, key)
		return
	}
	if key == "href" && !strings.HasPrefix(value, "#") || external(lower) {
		c.report(External, "<"+n.Data+">")
		return
	}
	switch key {
	case "filter", "mask":
		if lower != "none" {
			c.report(Unsupported, key)
		}
		return
	}
	fmt.Fprintf(w, ` %s="%s"`, key, html.EscapeString(value))
}

// external reports whether a lower-case value has a url() to anything but an element of its own picture.
func external(value string) bool {
	for {
		_, rest, found := strings.Cut(value, "url(")
		if !found {
			return false
		}
		if !strings.HasPrefix(strings.TrimLeft(rest, " \t\r\n'\""), "#") {
			return true
		}
		value = rest
	}
}

func (c *Concept) report(p Problem, detail string) {
	issue := Issue{Problem: p, Detail: detail}
	if !slices.Contains(c.Issues, issue) {
		c.Issues = append(c.Issues, issue)
	}
}

// corners is the outline of an app icon on the whole canvas: the continuous corners of Apple's rounded rectangle, in its published proportions of 824 to 185.4.
var corners = func() string {
	const r = Canvas * 185.4 / 824
	// One corner from the top edge to the right one, as distances from the right and the top edge in radii.
	curve := [][2]float64{
		{1.52866498, 0},
		{1.08849296, 0}, {0.86840694, 0}, {0.63149379, 0.07491139},
		{0.37282383, 0.16905956}, {0.16905956, 0.37282383}, {0.07491139, 0.63149379},
		{0, 0.86840694}, {0, 1.08849296}, {0, 1.52866498},
	}
	var b strings.Builder
	for corner := range 4 {
		for i, p := range curve {
			x, y := Canvas-p[0]*r, p[1]*r
			for range corner { // a quarter turn clockwise
				x, y = Canvas-y, x
			}
			switch {
			case i == 0 && corner == 0:
				b.WriteByte('M')
			case i == 0:
				b.WriteByte('L')
			case i%3 == 1:
				b.WriteByte('C')
			default:
				b.WriteByte(' ')
			}
			b.WriteString(strconv.FormatFloat(x, 'f', 2, 64) + " " + strconv.FormatFloat(y, 'f', 2, 64))
		}
	}
	return b.String() + "Z"
}()

const (
	cornerClip = "kaji-corners"
	circleClip = "kaji-circle"
	// macContent is the side of an app icon on Apple's 1024 grid. The rest is a transparent margin.
	macContent = 824
	// Android draws the middle 72 of a layer's 108 units and may cut that to a circle, of which it keeps 66 free of any mask.
	androidLayer, androidShown, androidSafe = 108, 72, 66
)

func (c Concept) document(defs, body string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d"%s>`, Canvas, Canvas, c.attrs)
	b.WriteString(c.defs)
	b.WriteString(defs)
	b.WriteString(body)
	b.WriteString("</svg>\n")
	return b.Bytes()
}

// Master is the whole concept as it was drawn: a square, because each platform cuts its own corners.
func (c Concept) Master() []byte { return c.document("", c.background+c.foreground) }

// Rounded fills the canvas and has the corners of an app icon, for places that do not cut them, such as a taskbar and a browser's tab.
func (c Concept) Rounded() []byte {
	return c.document(clip(cornerClip, `<path d="`+corners+`"/>`), clipped(cornerClip, c.background+c.foreground))
}

// Mac is Rounded with the margin macOS expects around it.
func (c Concept) Mac() []byte {
	return c.document(clip(cornerClip, `<path d="`+corners+`"/>`), scaled(float64(macContent)/Canvas, clipped(cornerClip, c.background+c.foreground)))
}

// AndroidForeground is the mark on a layer of an adaptive icon, as large on the part a phone shows as it is on the canvas.
func (c Concept) AndroidForeground() []byte {
	return c.document("", scaled(float64(androidShown)/androidLayer, c.foreground))
}

// AndroidBackground is the bottom layer of an adaptive icon.
func (c Concept) AndroidBackground() []byte { return c.document("", c.background) }

// AndroidRound is what a phone with round icons shows of the two layers.
func (c Concept) AndroidRound() []byte {
	circle := fmt.Sprintf(`<circle cx="%d" cy="%d" r="%d"/>`, Canvas/2, Canvas/2, Canvas/2)
	return c.document(clip(circleClip, circle), clipped(circleClip, scaled(float64(androidLayer)/androidShown, c.background)+c.foreground))
}

func clip(id, outline string) string {
	return `<clipPath id="` + id + `">` + outline + `</clipPath>`
}

func clipped(id, body string) string {
	return `<g clip-path="url(#` + id + `)">` + body + `</g>`
}

// scaled draws body smaller or larger around the middle of the canvas.
func scaled(by float64, body string) string {
	offset := Canvas * (1 - by) / 2
	return `<g transform="translate(` + decimal(offset) + " " + decimal(offset) + `) scale(` + decimal(by) + `)">` + body + `</g>`
}

func decimal(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

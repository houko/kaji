// Package logo reads the concepts out of a logo design, checks them and turns one into the icon files of every platform.
package logo

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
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
	names := make(map[string]bool, 4)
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

func normalizeConceptName(name string) string {
	if name == "" {
		return ""
	}
	// Fast path: already normalized ASCII within maxName bytes.
	if len(name) <= maxName && name[0] != ' ' && name[len(name)-1] != ' ' {
		clean := true
		prevSpace := false
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c >= utf8.RuneSelf || c < ' ' {
				clean = false
				break
			}
			if c == ' ' {
				if prevSpace {
					clean = false
					break
				}
				prevSpace = true
			} else {
				prevSpace = false
			}
		}
		if clean {
			return name
		}
	}
	var b strings.Builder
	b.Grow(min(len(name), maxName*4))
	runes := 0
	pendingSpace := false
	started := false
	for _, r := range name {
		if unicode.IsSpace(r) {
			if started {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			if runes >= maxName {
				break
			}
			b.WriteByte(' ')
			runes++
			pendingSpace = false
		}
		if runes >= maxName {
			break
		}
		b.WriteRune(r)
		runes++
		started = true
	}
	return b.String()
}

func unique(names map[string]bool, name string, number int) string {
	name = normalizeConceptName(name)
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

func isBlank(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return strings.TrimSpace(s[i:]) == ""
		}
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\v' && c != '\f' {
			return false
		}
	}
	return true
}

func read(svg *html.Node) Concept {
	c := Concept{}
	if box, _ := attr(svg, "viewBox"); !squareBox(box) {
		c.report(BadCanvas, box)
	}
	var defs, background, foreground strings.Builder
	for n := range svg.ChildNodes() {
		switch {
		case n.Type == html.TextNode && isBlank(n.Data), n.Type == html.CommentNode:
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
			c.write(nil, n)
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

func isBoxSep(c byte) bool {
	return c == ',' || c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func squareBox(box string) bool {
	want := [4]float64{0, 0, Canvas, Canvas}
	i, count := 0, 0
	for i < len(box) {
		for i < len(box) && isBoxSep(box[i]) {
			i++
		}
		if i >= len(box) {
			break
		}
		start := i
		for i < len(box) && !isBoxSep(box[i]) {
			i++
		}
		if count >= 4 {
			return false
		}
		v, err := strconv.ParseFloat(box[start:i], 64)
		if err != nil || v != want[count] {
			return false
		}
		count++
	}
	return count == 4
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
// When w is nil, it validates the subtree and records issues without formatting XML.
func (c *Concept) write(w *strings.Builder, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		if !isBlank(n.Data) {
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
	if w != nil {
		w.WriteByte('<')
		w.WriteString(n.Data)
	}
	for _, a := range n.Attr {
		c.attribute(w, n, a)
	}
	if n.FirstChild == nil {
		if w != nil {
			w.WriteString("/>")
		}
		return
	}
	if w != nil {
		w.WriteByte('>')
	}
	for child := range n.ChildNodes() {
		c.write(w, child)
	}
	if w != nil {
		w.WriteString("</")
		w.WriteString(n.Data)
		w.WriteByte('>')
	}
}

func asciiLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// containsFoldASCII reports whether s contains lowerNeedle (which must be all lowercase ASCII).
func containsFoldASCII(s, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(s) < n {
		return false
	}
	first := lowerNeedle[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if asciiLower(s[i]) != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			if asciiLower(s[i+j]) != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func equalFoldASCII(s, lowerTarget string) bool {
	if len(s) != len(lowerTarget) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if asciiLower(s[i]) != lowerTarget[i] {
			return false
		}
	}
	return true
}

func isValidAttrKey(key string) bool {
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func writeEscapedAttr(w *strings.Builder, s string) {
	last := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '\'':
			esc = "&#39;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '"':
			esc = "&#34;"
		default:
			continue
		}
		if i > last {
			w.WriteString(s[last:i])
		}
		w.WriteString(esc)
		last = i + 1
	}
	if last < len(s) {
		w.WriteString(s[last:])
	}
}

func (c *Concept) attribute(w *strings.Builder, n *html.Node, a html.Attribute) {
	key := a.Key
	switch {
	case a.Namespace == "xlink" && key == "href":
	case a.Namespace != "" || key == "xmlns" || strings.HasPrefix(key, "data-") || strings.HasPrefix(key, "aria-"):
		return
	case key == "class" || strings.HasPrefix(key, "on"):
		// The page's style sheet is not part of a file, so a class would lose its look there.
		c.report(Unsupported, key)
		return
	}
	value := strings.TrimSpace(a.Val)
	switch {
	case containsFoldASCII(value, "currentcolor"):
		c.report(Unsupported, "currentColor")
		return
	case containsFoldASCII(value, "var("):
		c.report(Unsupported, "var()")
		return
	case !isValidAttrKey(key):
		c.report(Unsupported, key)
		return
	}
	if key == "href" && !strings.HasPrefix(value, "#") || external(value) {
		c.report(External, "<"+n.Data+">")
		return
	}
	switch key {
	case "filter", "mask":
		if !equalFoldASCII(value, "none") {
			c.report(Unsupported, key)
		}
		return
	}
	if w != nil {
		w.WriteByte(' ')
		w.WriteString(key)
		w.WriteString(`="`)
		writeEscapedAttr(w, value)
		w.WriteByte('"')
	}
}

// external reports whether value has a case-insensitive url() to anything but an element of its own picture.
func external(value string) bool {
	for i := 0; i+4 <= len(value); i++ {
		if asciiLower(value[i]) == 'u' && asciiLower(value[i+1]) == 'r' && asciiLower(value[i+2]) == 'l' && value[i+3] == '(' {
			j := i + 4
			for j < len(value) {
				c := value[j]
				if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\'' || c == '"' {
					j++
					continue
				}
				break
			}
			if j >= len(value) || value[j] != '#' {
				return true
			}
			i = j
		}
	}
	return false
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
			b.WriteString(strconv.FormatFloat(x, 'f', 2, 64))
			b.WriteByte(' ')
			b.WriteString(strconv.FormatFloat(y, 'f', 2, 64))
		}
	}
	b.WriteByte('Z')
	return b.String()
}()

const (
	cornerClip = "kaji-corners"
	circleClip = "kaji-circle"
	// macContent is the side of an app icon on Apple's 1024 grid. The rest is a transparent margin.
	macContent = 824
	// Android draws the middle 72 of a layer's 108 units and may cut that to a circle, of which it keeps 66 free of any mask.
	androidLayer, androidShown, androidSafe = 108, 72, 66
)

var (
	svgOpenPrefix         = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + strconv.Itoa(Canvas) + ` ` + strconv.Itoa(Canvas) + `"`
	cornerClipDef         = `<clipPath id="` + cornerClip + `"><path d="` + corners + `"/></clipPath>`
	cornerClipOpen        = `<g clip-path="url(#` + cornerClip + `)">`
	macScaleOpen          = scaleOpen(float64(macContent) / Canvas)
	androidFgScaleOpen    = scaleOpen(float64(androidShown) / androidLayer)
	androidRoundClipDef   = `<clipPath id="` + circleClip + `"><circle cx="` + strconv.Itoa(Canvas/2) + `" cy="` + strconv.Itoa(Canvas/2) + `" r="` + strconv.Itoa(Canvas/2) + `"/></clipPath>`
	circleClipOpen        = `<g clip-path="url(#` + circleClip + `)">`
	androidRoundScaleOpen = scaleOpen(float64(androidLayer) / androidShown)
)

func scaleOpen(by float64) string {
	offset := Canvas * (1 - by) / 2
	return `<g transform="translate(` + decimal(offset) + " " + decimal(offset) + `) scale(` + decimal(by) + `)">`
}

func (c Concept) documentParts(parts ...string) []byte {
	n := len(svgOpenPrefix) + len(c.attrs) + 1 + len(c.defs) + len("</svg>\n")
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	out = append(out, svgOpenPrefix...)
	out = append(out, c.attrs...)
	out = append(out, '>')
	out = append(out, c.defs...)
	for _, p := range parts {
		out = append(out, p...)
	}
	out = append(out, "</svg>\n"...)
	return out
}

// Master is the whole concept as it was drawn: a square, because each platform cuts its own corners.
func (c Concept) Master() []byte { return c.documentParts(c.background, c.foreground) }

// Rounded fills the canvas and has the corners of an app icon, for places that do not cut them, such as a taskbar and a browser's tab.
func (c Concept) Rounded() []byte {
	return c.documentParts(cornerClipDef, cornerClipOpen, c.background, c.foreground, "</g>")
}

// Mac is Rounded with the margin macOS expects around it.
func (c Concept) Mac() []byte {
	return c.documentParts(cornerClipDef, macScaleOpen, cornerClipOpen, c.background, c.foreground, "</g></g>")
}

// AndroidForeground is the mark on a layer of an adaptive icon, as large on the part a phone shows as it is on the canvas.
func (c Concept) AndroidForeground() []byte {
	return c.documentParts(androidFgScaleOpen, c.foreground, "</g>")
}

// AndroidBackground is the bottom layer of an adaptive icon.
func (c Concept) AndroidBackground() []byte { return c.documentParts(c.background) }

// AndroidRound is what a phone with round icons shows of the two layers.
func (c Concept) AndroidRound() []byte {
	return c.documentParts(androidRoundClipDef, circleClipOpen, androidRoundScaleOpen, c.background, "</g>", c.foreground, "</g>")
}

func decimal(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

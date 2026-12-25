package office

import (
	"path"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

// wordStyle is what a paragraph style says that the viewer shows.
type wordStyle struct {
	name, basedOn string
	numID, level  string
}

type word struct {
	*prose
	links  map[string]link
	styles map[string]wordStyle
	// formats are the marker formats of a list's levels by "list ID/level", and counts the numbers given so far.
	formats map[string]string
	counts  map[string]int
}

func (d *Document) loadWord(edits Edits) error {
	part, err := d.pkg.main()
	if err != nil {
		return err
	}
	root, err := d.pkg.xml(part)
	if err != nil {
		return err
	}
	body := child(root, "body")
	if body == nil {
		return ErrNotDocument
	}
	w := &word{prose: &prose{doc: d, part: part, edits: edits, word: true}, links: d.pkg.links(part), counts: map[string]int{}}
	w.readStyles()
	w.readLists()
	d.Blocks = w.blocks(body)
	return nil
}

func (w *word) readStyles() {
	w.styles = map[string]wordStyle{}
	root, err := w.doc.pkg.xml(w.doc.pkg.linked(w.part, "styles"))
	if err != nil {
		return
	}
	for _, s := range root.ChildElements() {
		if s.Tag == "style" && attr(s, "type") == "paragraph" {
			num := child(s, "pPr", "numPr")
			w.styles[attr(s, "styleId")] = wordStyle{
				name:    strings.ToLower(attr(child(s, "name"), "val")),
				basedOn: attr(child(s, "basedOn"), "val"),
				numID:   attr(child(num, "numId"), "val"),
				level:   attr(child(num, "ilvl"), "val"),
			}
		}
	}
}

func (w *word) readLists() {
	w.formats = map[string]string{}
	root, err := w.doc.pkg.xml(w.doc.pkg.linked(w.part, "numbering"))
	if err != nil {
		return
	}
	kinds := map[string]*etree.Element{}
	for _, e := range root.ChildElements() {
		if e.Tag == "abstractNum" {
			kinds[attr(e, "abstractNumId")] = e
		}
	}
	for _, e := range root.ChildElements() {
		kind := kinds[attr(child(e, "abstractNumId"), "val")]
		if e.Tag != "num" || kind == nil {
			continue
		}
		for _, l := range kind.ChildElements() {
			if l.Tag == "lvl" {
				w.formats[attr(e, "numId")+"/"+attr(l, "ilvl")] = attr(child(l, "numFmt"), "val")
			}
		}
	}
}

// blocks reads the content of a body or a table cell.
func (w *word) blocks(parent *etree.Element) []Block {
	var out []Block
	for _, e := range parent.ChildElements() {
		switch e.Tag {
		case "p":
			p := w.paragraph(e)
			w.describe(p, child(e, "pPr"))
			media := w.media(e)
			// A paragraph that only holds a picture has no text to show.
			if len(media) == 0 || len(p.Runs) > 0 {
				out = append(out, Block{Paragraph: p})
			}
			out = append(out, media...)
		case "tbl":
			out = append(out, Block{Table: w.table(e)})
		case "sdt", "sdtContent", "customXml", "ins", "moveTo":
			out = append(out, w.blocks(e)...)
		}
	}
	return out
}

// describe fills in what the paragraph properties pr and the style they name say of p.
func (w *word) describe(p *Paragraph, pr *etree.Element) {
	switch attr(child(pr, "jc"), "val") {
	case "center":
		p.Align = "center"
	case "right", "end":
		p.Align = "right"
	}
	num := child(pr, "numPr")
	numID, level := attr(child(num, "numId"), "val"), attr(child(num, "ilvl"), "val")
	id := attr(child(pr, "pStyle"), "val")
	// A style may be based on another, and a damaged file may do so in a circle.
	for range 16 {
		s, ok := w.styles[id]
		if !ok {
			break
		}
		if p.Heading == 0 {
			if s.name == "title" {
				p.Heading = 1
			} else if n, err := strconv.Atoi(strings.TrimPrefix(s.name, "heading ")); err == nil && strings.HasPrefix(s.name, "heading ") {
				p.Heading = min(max(n, 1), 6)
			}
		}
		if numID == "" && s.numID != "" {
			numID = s.numID
			if level == "" {
				level = s.level
			}
		}
		id = s.basedOn
	}
	if level == "" {
		level = "0"
	}
	format, listed := w.formats[numID+"/"+level]
	if !listed || numID == "0" || format == "none" {
		return
	}
	p.Level, _ = strconv.Atoi(level)
	p.Level = min(max(p.Level, 0), 8)
	for deeper := p.Level + 1; deeper <= 8; deeper++ {
		delete(w.counts, numID+"/"+strconv.Itoa(deeper))
	}
	if format == "bullet" {
		p.Marker = "•"
		return
	}
	w.counts[numID+"/"+level]++
	p.Marker = number(w.counts[numID+"/"+level], format) + "."
}

// number writes n in a list's number format; formats without a case here show as decimals.
func number(n int, format string) string {
	switch format {
	case "lowerLetter", "upperLetter":
		letters := strings.Repeat(string(rune('a'+(n-1)%26)), (n-1)/26+1)
		if format == "upperLetter" {
			return strings.ToUpper(letters)
		}
		return letters
	case "lowerRoman", "upperRoman":
		var b strings.Builder
		for _, r := range []struct {
			value int
			text  string
		}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for ; n >= r.value; n -= r.value {
				b.WriteString(r.text)
			}
		}
		if format == "upperRoman" {
			return strings.ToUpper(b.String())
		}
		return b.String()
	}
	return strconv.Itoa(n)
}

func (w *word) table(tbl *etree.Element) *Table {
	t := &Table{}
	for _, tr := range find(tbl, "tr", "tc") {
		var row []TableCell
		for _, tc := range find(tr, "tc", "tc") {
			span, _ := strconv.Atoi(attr(child(tc, "tcPr", "gridSpan"), "val"))
			row = append(row, TableCell{Span: min(max(span, 1), 64), Blocks: w.blocks(tc)})
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// media returns the pictures of paragraph p, and names what else is drawn in it.
func (w *word) media(p *etree.Element) []Block {
	var out []Block
	for _, d := range find(p, "drawing", "txbxContent") {
		blips := find(d, "blip", "txbxContent")
		if len(blips) == 0 {
			if len(find(d, "chart", "txbxContent")) > 0 {
				out = append(out, Block{Other: "chart"})
			}
			continue
		}
		var width, height float64
		if extent := find(d, "extent"); len(extent) > 0 {
			width, height = size(extent[0], "cx", "cy")
		}
		for _, b := range blips {
			if l, ok := w.links[relAttr(b, "embed")]; ok {
				out = append(out, picture(l.target, width, height))
			}
		}
	}
	return out
}

// picture returns the block of the picture in part, or names it when it is in a format the app cannot draw.
func picture(part string, width, height float64) Block {
	switch strings.ToLower(path.Ext(part)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp":
		return Block{Picture: &Picture{Part: part, Width: width, Height: height}}
	}
	return Block{Other: "picture"}
}

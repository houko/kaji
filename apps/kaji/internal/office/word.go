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

type listKey struct {
	numID string
	level int
}

type word struct {
	*prose
	links  map[string]link
	styles map[string]wordStyle
	// formats are the marker formats of a list's levels by (numID, level), and counts the numbers given so far.
	formats map[listKey]string
	counts  map[listKey]int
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
	w := &word{prose: &prose{doc: d, part: part, edits: edits, word: true}, links: d.pkg.links(part), counts: map[listKey]int{}}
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
	for _, tok := range root.Child {
		s, ok := tok.(*etree.Element)
		if !ok || s.Tag != "style" || attr(s, "type") != "paragraph" {
			continue
		}
		var st wordStyle
		for _, ctok := range s.Child {
			c, ok := ctok.(*etree.Element)
			if !ok {
				continue
			}
			switch c.Tag {
			case "name":
				st.name = strings.ToLower(attr(c, "val"))
			case "basedOn":
				st.basedOn = attr(c, "val")
			case "pPr":
				if num := child(c, "numPr"); num != nil {
					for _, ntok := range num.Child {
						nc, ok := ntok.(*etree.Element)
						if !ok {
							continue
						}
						switch nc.Tag {
						case "numId":
							st.numID = attr(nc, "val")
						case "ilvl":
							st.level = attr(nc, "val")
						}
					}
				}
			}
		}
		w.styles[attr(s, "styleId")] = st
	}
}

func (w *word) readLists() {
	w.formats = map[listKey]string{}
	root, err := w.doc.pkg.xml(w.doc.pkg.linked(w.part, "numbering"))
	if err != nil {
		return
	}
	kinds := map[string]*etree.Element{}
	for _, tok := range root.Child {
		if e, ok := tok.(*etree.Element); ok && e.Tag == "abstractNum" {
			kinds[attr(e, "abstractNumId")] = e
		}
	}
	for _, tok := range root.Child {
		e, ok := tok.(*etree.Element)
		if !ok || e.Tag != "num" {
			continue
		}
		kind := kinds[attr(child(e, "abstractNumId"), "val")]
		if kind == nil {
			continue
		}
		numID := attr(e, "numId")
		for _, ltok := range kind.Child {
			l, ok := ltok.(*etree.Element)
			if !ok || l.Tag != "lvl" {
				continue
			}
			lvl, _ := strconv.Atoi(attr(l, "ilvl"))
			w.formats[listKey{numID, lvl}] = attr(child(l, "numFmt"), "val")
		}
	}
}

// blocks reads the content of a body or a table cell.
func (w *word) blocks(parent *etree.Element) []Block {
	out := make([]Block, 0, len(parent.Child))
	for _, tok := range parent.Child {
		e, ok := tok.(*etree.Element)
		if !ok {
			continue
		}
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
	var numID, level, id string
	if pr != nil {
		for _, tok := range pr.Child {
			c, ok := tok.(*etree.Element)
			if !ok {
				continue
			}
			switch c.Tag {
			case "jc":
				switch attr(c, "val") {
				case "center":
					p.Align = "center"
				case "right", "end":
					p.Align = "right"
				}
			case "numPr":
				for _, ntok := range c.Child {
					nc, ok := ntok.(*etree.Element)
					if !ok {
						continue
					}
					switch nc.Tag {
					case "numId":
						numID = attr(nc, "val")
					case "ilvl":
						level = attr(nc, "val")
					}
				}
			case "pStyle":
				id = attr(c, "val")
			}
		}
	}
	// A style may be based on another, and a damaged file may do so in a circle.
	for range 16 {
		if id == "" {
			break
		}
		s, ok := w.styles[id]
		if !ok {
			break
		}
		if p.Heading == 0 {
			if s.name == "title" {
				p.Heading = 1
			} else if rest, ok := strings.CutPrefix(s.name, "heading "); ok {
				if n, err := strconv.Atoi(rest); err == nil {
					p.Heading = min(max(n, 1), 6)
				}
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
	if numID == "" || numID == "0" {
		return
	}
	lvl := 0
	if level != "" {
		lvl, _ = strconv.Atoi(level)
	}
	key := listKey{numID, lvl}
	format, listed := w.formats[key]
	if !listed || format == "none" {
		return
	}
	p.Level = min(max(lvl, 0), 8)
	for deeper := p.Level + 1; deeper <= 8; deeper++ {
		delete(w.counts, listKey{numID, deeper})
	}
	if format == "bullet" {
		p.Marker = "•"
		return
	}
	w.counts[key]++
	p.Marker = number(w.counts[key], format) + "."
}

var romanNumerals = [...]struct {
	value int
	text  string
}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}}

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
		for _, r := range romanNumerals {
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

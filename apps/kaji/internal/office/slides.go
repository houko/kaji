package office

import (
	"strconv"

	"github.com/beevik/etree"
)

type slide struct {
	*prose
	links map[string]link
}

func (d *Document) loadSlides(edits Edits) error {
	part, err := d.pkg.main()
	if err != nil {
		return err
	}
	root, err := d.pkg.xml(part)
	if err != nil {
		return err
	}
	if root.Tag != "presentation" {
		return ErrNotDocument
	}
	links := d.pkg.links(part)
	ids := child(root, "sldIdLst")
	if ids == nil {
		return nil
	}
	number := 0
	for _, tok := range ids.Child {
		id, ok := tok.(*etree.Element)
		if !ok {
			continue
		}
		l, ok := links[relAttr(id, "id")]
		if !ok {
			continue
		}
		number++
		d.Blocks = append(d.Blocks, Block{Slide: number})
		// A slide that cannot be read leaves the others.
		blocks, err := d.slide(l.target, edits)
		if err != nil {
			d.Blocks = append(d.Blocks, Block{Other: "slide"})
			continue
		}
		d.Blocks = append(d.Blocks, blocks...)
		if part := d.pkg.linked(l.target, "notesSlide"); part != "" {
			if notes, err := d.slide(part, edits); err == nil && len(notes) > 0 {
				d.Blocks = append(d.Blocks, Block{Notes: true})
				d.Blocks = append(d.Blocks, notes...)
			}
		}
	}
	return nil
}

// slide reads the shapes of a slide or of its notes page, in the order they are stacked.
func (d *Document) slide(part string, edits Edits) ([]Block, error) {
	root, err := d.pkg.xml(part)
	if err != nil {
		return nil, err
	}
	s := &slide{prose: &prose{doc: d, part: part, edits: edits}, links: d.pkg.links(part)}
	tree := child(root, "cSld", "spTree")
	if tree == nil {
		return nil, ErrNotDocument
	}
	return s.shapes(tree), nil
}

func (s *slide) shapes(parent *etree.Element) []Block {
	var out []Block
	for _, tok := range parent.Child {
		e, ok := tok.(*etree.Element)
		if !ok {
			continue
		}
		switch e.Tag {
		case "sp":
			out = append(out, s.shape(e)...)
		case "grpSp":
			out = append(out, s.shapes(e)...)
		case "AlternateContent":
			if choice := child(e, "Choice"); choice != nil {
				out = append(out, s.shapes(choice)...)
			}
		case "pic":
			width, height := size(child(e, "spPr", "xfrm", "ext"), "cx", "cy")
			if l, ok := s.links[relAttr(child(e, "blipFill", "blip"), "embed")]; ok {
				out = append(out, picture(l.target, width, height))
			}
		case "graphicFrame":
			data := child(e, "graphic", "graphicData")
			if tbl := child(data, "tbl"); tbl != nil {
				out = append(out, Block{Table: s.table(tbl)})
			} else if child(data, "chart") != nil {
				out = append(out, Block{Other: "chart"})
			} else {
				out = append(out, Block{Other: "object"})
			}
		}
	}
	return out
}

func (s *slide) shape(sp *etree.Element) []Block {
	body := child(sp, "txBody")
	if body == nil {
		return nil
	}
	holder := child(sp, "nvSpPr", "nvPr", "ph")
	kind := attr(holder, "type")
	switch kind {
	case "sldNum", "dt", "ftr", "hdr":
		return nil
	}
	title := kind == "title" || kind == "ctrTitle"
	// An outline placeholder has bullets unless it says otherwise.
	outline := holder != nil && (kind == "" || kind == "body" || kind == "obj") && child(body, "lstStyle", "lvl1pPr", "buNone") == nil
	return s.paragraphs(body, title, outline)
}

func (s *slide) paragraphs(body *etree.Element, title, outline bool) []Block {
	var out []Block
	numbered := 0
	for _, tok := range body.Child {
		e, ok := tok.(*etree.Element)
		if !ok || e.Tag != "p" {
			continue
		}
		p := s.paragraph(e)
		pr := child(e, "pPr")
		if title {
			p.Heading = 1
		}
		if pr != nil {
			switch attr(pr, "algn") {
			case "ctr":
				p.Align = "center"
			case "r":
				p.Align = "right"
			}
			if lvl := attr(pr, "lvl"); lvl != "" {
				p.Level, _ = strconv.Atoi(lvl)
				p.Level = min(max(p.Level, 0), 8)
			}
			var hasAuto, hasNone, hasChar bool
			for _, ptok := range pr.Child {
				if pc, ok := ptok.(*etree.Element); ok {
					switch pc.Tag {
					case "buAutoNum":
						hasAuto = true
					case "buNone":
						hasNone = true
					case "buChar":
						hasChar = true
					}
				}
			}
			switch {
			case hasAuto:
				numbered++
				p.Marker = strconv.Itoa(numbered) + "."
			case hasNone || len(p.Runs) == 0:
			case hasChar || outline:
				p.Marker = "•"
			}
		} else if outline && len(p.Runs) > 0 {
			p.Marker = "•"
		}
		out = append(out, Block{Paragraph: p})
	}
	return out
}

func (s *slide) table(tbl *etree.Element) *Table {
	t := &Table{}
	for _, tr := range find(tbl, "tr") {
		var row []TableCell
		for _, tok := range tr.Child {
			tc, ok := tok.(*etree.Element)
			// A cell that a wider one to its left covers stays in the file, and keeps its paragraphs' numbers.
			if !ok || tc.Tag != "tc" {
				continue
			}
			var blocks []Block
			if body := child(tc, "txBody"); body != nil {
				blocks = s.paragraphs(body, false, false)
			}
			if hm := attr(tc, "hMerge"); hm == "1" || hm == "true" {
				continue
			}
			span, _ := strconv.Atoi(attr(tc, "gridSpan"))
			row = append(row, TableCell{Span: min(max(span, 1), 64), Blocks: blocks})
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

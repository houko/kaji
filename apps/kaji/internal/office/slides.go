package office

import (
	"runtime"
	"strconv"
	"sync"

	"github.com/beevik/etree"
)

type slide struct {
	*prose
	links    map[string]link
	relSlice []relEntry
}

func (s *slide) findLink(id string) (link, bool) {
	if s.links != nil {
		l, ok := s.links[id]
		return l, ok
	}
	for i := range s.relSlice {
		if s.relSlice[i].id == id {
			return link{kind: s.relSlice[i].kind, target: s.relSlice[i].target}, true
		}
	}
	return link{}, false
}

func findRelKindSlice(rels []relEntry, kind string) string {
	for i := range rels {
		if rels[i].kind == kind {
			return rels[i].target
		}
	}
	return ""
}

func (d *Document) loadSlides(edits Edits) error {
	part, err := d.pkg.main()
	if err != nil {
		return err
	}
	links := d.pkg.links(part)
	targets, err := d.scanPresentation(part, links)
	if err != nil {
		return err
	}
	if len(edits) == 0 && len(targets) >= 4 {
		d.loadSlidesParallel(targets)
		return nil
	}
	shared := &proseShared{useArena: len(edits) == 0}
	for i, target := range targets {
		d.Blocks = append(d.Blocks, Block{Slide: i + 1})
		if len(edits) == 0 {
			sLinks := d.pkg.readLinksSlice(target)
			blocks, err := d.scanSlideWithRelSlice(target, sLinks, shared)
			if err != nil {
				d.Blocks = append(d.Blocks, Block{Other: "slide"})
				continue
			}
			d.Blocks = append(d.Blocks, blocks...)
			if notesPart := findRelKindSlice(sLinks, "notesSlide"); notesPart != "" {
				nLinks := d.pkg.readLinksSlice(notesPart)
				if notes, err := d.scanSlideWithRelSlice(notesPart, nLinks, shared); err == nil && len(notes) > 0 {
					d.Blocks = append(d.Blocks, Block{Notes: true})
					d.Blocks = append(d.Blocks, notes...)
				}
			}
			continue
		}
		// A slide that cannot be read leaves the others.
		blocks, err := d.loadSlidePart(target, edits, shared)
		if err != nil {
			d.Blocks = append(d.Blocks, Block{Other: "slide"})
			continue
		}
		d.Blocks = append(d.Blocks, blocks...)
		if notesPart := d.pkg.linked(target, "notesSlide"); notesPart != "" {
			if notes, err := d.loadSlidePart(notesPart, edits, shared); err == nil && len(notes) > 0 {
				d.Blocks = append(d.Blocks, Block{Notes: true})
				d.Blocks = append(d.Blocks, notes...)
			}
		}
	}
	shared.finalizeArena()
	return nil
}

func findLinkKind(links map[string]link, kind string) string {
	for _, l := range links {
		if l.kind == kind {
			return l.target
		}
	}
	return ""
}

func (d *Document) loadSlidesParallel(targets []string) {
	type slideResult struct {
		blocks []Block
		notes  []Block
		failed bool
	}
	n := len(targets)
	results := make([]slideResult, n)
	workers := min(runtime.GOMAXPROCS(0), n, 8)
	if workers < 2 {
		workers = 2
	}
	chunk := (n + workers - 1) / workers
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo := w * chunk
		if lo >= n {
			break
		}
		hi := min(lo+chunk, n)
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			count := hi - lo
			estParas := count * 16
			shared := &proseShared{
				useArena:    true,
				paraSlab:    make([]Paragraph, estParas),
				runSlab:     make([]Run, estParas*2),
				blockSlab:   make([]Block, estParas),
				keyArena:    make([]byte, 0, estParas*28),
				keyPatches:  make([]keyPatch, 0, estParas),
				textArena:   make([]byte, 0, estParas*48),
				textPatches: make([]runTextPatch, 0, estParas*2),
			}
			for i := lo; i < hi; i++ {
				target := targets[i]
				sLinks := d.pkg.readLinksSlice(target)
				blocks, err := d.scanSlideWithRelSlice(target, sLinks, shared)
				if err != nil {
					results[i].failed = true
					continue
				}
				results[i].blocks = blocks
				if notesPart := findRelKindSlice(sLinks, "notesSlide"); notesPart != "" {
					nLinks := d.pkg.readLinksSlice(notesPart)
					if notes, err := d.scanSlideWithRelSlice(notesPart, nLinks, shared); err == nil && len(notes) > 0 {
						results[i].notes = notes
					}
				}
			}
			shared.finalizeArena()
		}(lo, hi)
	}
	wg.Wait()

	total := n
	for i := range results {
		if results[i].failed {
			total++
		} else {
			total += len(results[i].blocks)
			if len(results[i].notes) > 0 {
				total += 1 + len(results[i].notes)
			}
		}
	}
	d.Blocks = make([]Block, 0, total)
	for i := range results {
		d.Blocks = append(d.Blocks, Block{Slide: i + 1})
		if results[i].failed {
			d.Blocks = append(d.Blocks, Block{Other: "slide"})
			continue
		}
		d.Blocks = append(d.Blocks, results[i].blocks...)
		if len(results[i].notes) > 0 {
			d.Blocks = append(d.Blocks, Block{Notes: true})
			d.Blocks = append(d.Blocks, results[i].notes...)
		}
	}
}

func (d *Document) scanPresentation(part string, links map[string]link) ([]string, error) {
	data, bp, err := d.pkg.readPooled(part)
	if err != nil {
		return nil, err
	}
	defer releaseZipBuf(bp)
	sc := newXMLScanner(data)
	var targets []string
	depth := 0
	sawRoot := false
	inSldIdLst := false
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF {
			break
		}
		switch kind {
		case xmlStart:
			depth++
			switch depth {
			case 1:
				sawRoot = true
				if string(name) != "presentation" {
					return nil, ErrNotDocument
				}
			case 2:
				if string(name) == "sldIdLst" {
					inSldIdLst = true
				}
			case 3:
				if inSldIdLst {
					if rid := xmlAttrPrefixed(attrs, "id"); rid != "" {
						if l, ok := links[rid]; ok {
							targets = append(targets, l.target)
						}
					}
				}
			}
		case xmlEnd:
			if depth == 2 {
				inSldIdLst = false
			}
			depth--
		}
	}
	if sc.err != nil {
		return nil, sc.err
	}
	if !sawRoot {
		return nil, ErrNotDocument
	}
	return targets, nil
}

func (d *Document) loadSlidePart(part string, edits Edits, shared *proseShared) ([]Block, error) {
	if !hasEditsForPart(edits, part) {
		return d.scanSlide(part, shared)
	}
	return d.slide(part, edits, shared)
}

// slide reads the shapes of a slide or of its notes page, in the order they are stacked.
func (d *Document) slide(part string, edits Edits, shared *proseShared) ([]Block, error) {
	root, err := d.pkg.xml(part)
	if err != nil {
		return nil, err
	}
	s := &slide{prose: &prose{doc: d, part: part, edits: edits, shared: shared}, links: d.pkg.links(part)}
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

// Streaming read-only Slide parser (bypasses etree DOM construction when slide part has no edits).

func (d *Document) scanSlide(part string, shared *proseShared) ([]Block, error) {
	return d.scanSlideWithLinks(part, d.pkg.links(part), shared)
}

func (d *Document) scanSlideWithLinks(part string, links map[string]link, shared *proseShared) ([]Block, error) {
	return d.scanSlideInner(part, links, nil, shared)
}

func (d *Document) scanSlideWithRelSlice(part string, rels []relEntry, shared *proseShared) ([]Block, error) {
	return d.scanSlideInner(part, nil, rels, shared)
}

func (d *Document) scanSlideInner(part string, links map[string]link, rels []relEntry, shared *proseShared) ([]Block, error) {
	data, bp, err := d.pkg.readPooled(part)
	if err != nil {
		return nil, err
	}
	defer releaseZipBuf(bp)
	sc := newXMLScanner(data)
	s := &slide{prose: &prose{doc: d, part: part, shared: shared}, links: links, relSlice: rels}
	var blkBuf [24]Block
	out := blkBuf[:0]
	sawTree := false
	for {
		kind, _, _, _ := sc.next()
		if kind == xmlEOF {
			if sc.err != nil {
				return nil, sc.err
			}
			return nil, ErrNotDocument
		}
		if kind == xmlStart {
			// Scan root's children for cSld -> spTree.
			for {
				ck, cname, _, _ := sc.next()
				if ck == xmlEOF {
					return nil, errMalformedXML
				}
				if ck == xmlEnd {
					break
				}
				if ck == xmlStart {
					if string(cname) == "cSld" && !sawTree {
						for {
							tk, tname, _, _ := sc.next()
							if tk == xmlEOF {
								return nil, errMalformedXML
							}
							if tk == xmlEnd {
								break
							}
							if tk == xmlStart {
								if string(tname) == "spTree" && !sawTree {
									sawTree = true
									s.scanShapes(&sc, &out)
								} else {
									sc.skipElement()
								}
							}
						}
					} else {
						sc.skipElement()
					}
				}
			}
			break
		}
	}
	if sc.err != nil {
		return nil, sc.err
	}
	if !sawTree {
		return nil, ErrNotDocument
	}
	return s.pool().copyBlocks(out), nil
}

func (s *slide) scanShapes(sc *xmlScanner, out *[]Block) {
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "sp":
			s.scanShape(sc, out)
		case "grpSp":
			s.scanShapes(sc, out)
		case "AlternateContent":
			for {
				ak, aname, _, _ := sc.next()
				if ak == xmlEOF || ak == xmlEnd {
					break
				}
				if ak != xmlStart {
					continue
				}
				if string(aname) == "Choice" {
					s.scanShapes(sc, out)
				} else {
					sc.skipElement()
				}
			}
		case "pic":
			s.scanPic(sc, out)
		case "graphicFrame":
			s.scanGraphicFrame(sc, out)
		default:
			sc.skipElement()
		}
	}
}

func (s *slide) scanShape(sc *xmlScanner, out *[]Block) {
	var hasHolder bool
	var phKind string
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "nvSpPr":
			for {
				nk, nname, _, _ := sc.next()
				if nk == xmlEOF || nk == xmlEnd {
					break
				}
				if nk != xmlStart {
					continue
				}
				if string(nname) == "nvPr" {
					for {
						pk, pname, pattrs, _ := sc.next()
						if pk == xmlEOF || pk == xmlEnd {
							break
						}
						if pk != xmlStart {
							continue
						}
						if string(pname) == "ph" {
							hasHolder = true
							if raw, ok := xmlAttrRaw(pattrs, "type", false); ok {
								switch string(raw) {
								case "sldNum":
									phKind = "sldNum"
								case "dt":
									phKind = "dt"
								case "ftr":
									phKind = "ftr"
								case "hdr":
									phKind = "hdr"
								case "title":
									phKind = "title"
								case "ctrTitle":
									phKind = "ctrTitle"
								case "body":
									phKind = "body"
								case "obj":
									phKind = "obj"
								default:
									phKind = xmlUnescapeString(raw)
								}
							} else {
								phKind = ""
							}
						}
						sc.skipElement()
					}
				} else {
					sc.skipElement()
				}
			}
		case "txBody":
			switch phKind {
			case "sldNum", "dt", "ftr", "hdr":
				sc.skipElement()
				continue
			}
			title := phKind == "title" || phKind == "ctrTitle"
			maybeOutline := hasHolder && (phKind == "" || phKind == "body" || phKind == "obj")
			s.scanSlideTxBody(sc, title, maybeOutline, out)
		default:
			sc.skipElement()
		}
	}
}

func (s *slide) scanSlideTxBody(sc *xmlScanner, title, maybeOutline bool, out *[]Block) {
	outline := maybeOutline
	numbered := 0
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "lstStyle":
			if outline {
				for {
					lk, lname, _, _ := sc.next()
					if lk == xmlEOF || lk == xmlEnd {
						break
					}
					if lk != xmlStart {
						continue
					}
					if string(lname) == "lvl1pPr" {
						for {
							bk, bname, _, _ := sc.next()
							if bk == xmlEOF || bk == xmlEnd {
								break
							}
							if bk != xmlStart {
								continue
							}
							if string(bname) == "buNone" {
								outline = false
							}
							sc.skipElement()
						}
					} else {
						sc.skipElement()
					}
				}
			} else {
				sc.skipElement()
			}
		case "p":
			*out = append(*out, Block{Paragraph: s.scanSlideParagraph(sc, title, outline, &numbered)})
		default:
			sc.skipElement()
		}
	}
}

func (s *slide) scanSlideParagraph(sc *xmlScanner, title, outline bool, numbered *int) *Paragraph {
	p := s.allocParagraphNextKey()
	if title {
		p.Heading = 1
	}
	acc := s.newRunAcc()
	var hasPPr, hasAuto, hasNone, hasChar bool
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			break
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "pPr":
			hasPPr = true
			if algn, ok := xmlAttrRaw(attrs, "algn", false); ok {
				switch string(algn) {
				case "ctr":
					p.Align = "center"
				case "r":
					p.Align = "right"
				}
			}
			if lvl, ok := xmlAttrInt(attrs, "lvl"); ok {
				p.Level = min(max(lvl, 0), 8)
			}
			for {
				pk, pname, _, _ := sc.next()
				if pk == xmlEOF || pk == xmlEnd {
					break
				}
				if pk != xmlStart {
					continue
				}
				switch string(pname) {
				case "buAutoNum":
					hasAuto = true
				case "buNone":
					hasNone = true
				case "buChar":
					hasChar = true
				}
				sc.skipElement()
			}
		case "r":
			s.scanSlideRun(sc, &acc)
		case "br":
			var look Run
			for {
				bk, bname, battrs, _ := sc.next()
				if bk == xmlEOF || bk == xmlEnd {
					break
				}
				if bk != xmlStart {
					continue
				}
				if string(bname) == "rPr" {
					look = s.scanSlideRPr(sc, battrs)
				} else {
					sc.skipElement()
				}
			}
			acc.add(look, "\n")
		default:
			sc.skipElement()
		}
	}
	p.Runs = acc.finish()
	if hasPPr {
		switch {
		case hasAuto:
			*numbered++
			p.Marker = strconv.Itoa(*numbered) + "."
		case hasNone || len(p.Runs) == 0:
		case hasChar || outline:
			p.Marker = "•"
		}
	} else if outline && len(p.Runs) > 0 {
		p.Marker = "•"
	}
	if s.doc.texts != nil {
		s.doc.texts[p.Key] = p
	}
	return p
}

func (s *slide) scanSlideRun(sc *xmlScanner, acc *runAcc) {
	var look Run
	var extraParts []rawPiece
	var singlePart rawPiece
	hasParts := false
	sawRPr := false
	addRaw := func(raw []byte, isCData bool) {
		if len(raw) == 0 {
			return
		}
		if sawRPr {
			acc.addRaw(look, raw, isCData)
			return
		}
		if !hasParts {
			singlePart = rawPiece{data: raw, isCData: isCData}
			hasParts = true
		} else {
			if extraParts == nil {
				extraParts = append(extraParts, singlePart)
			}
			extraParts = append(extraParts, rawPiece{data: raw, isCData: isCData})
		}
	}
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			break
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "rPr":
			sawRPr = true
			look = s.scanSlideRPr(sc, attrs)
			if hasParts {
				if extraParts != nil {
					for _, tp := range extraParts {
						acc.addRaw(look, tp.data, tp.isCData)
					}
					extraParts = nil
				} else {
					acc.addRaw(look, singlePart.data, singlePart.isCData)
				}
				singlePart = rawPiece{}
				hasParts = false
			}
		case "t":
			raw, isCData := s.scanElementTextRaw(sc)
			addRaw(raw, isCData)
		default:
			sc.skipElement()
		}
	}
	if hasParts {
		if extraParts != nil {
			for _, tp := range extraParts {
				acc.addRaw(look, tp.data, tp.isCData)
			}
		} else {
			acc.addRaw(look, singlePart.data, singlePart.isCData)
		}
	}
}

func (s *slide) scanSlideRPr(sc *xmlScanner, attrs []byte) Run {
	var r Run
	if v, ok := xmlAttrRaw(attrs, "b", false); ok {
		r.Bold = string(v) == "1" || string(v) == "true"
	}
	if v, ok := xmlAttrRaw(attrs, "i", false); ok {
		r.Italic = string(v) == "1" || string(v) == "true"
	}
	if v, ok := xmlAttrRaw(attrs, "u", false); ok {
		r.Underline = len(v) > 0 && string(v) != "none"
	}
	if v, ok := xmlAttrRaw(attrs, "strike", false); ok {
		r.Strike = len(v) > 0 && string(v) != "noStrike"
	}
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return r
		}
		if kind != xmlStart {
			continue
		}
		if string(name) == "solidFill" {
			for {
				ck, cname, cattrs, _ := sc.next()
				if ck == xmlEOF || ck == xmlEnd {
					break
				}
				if ck != xmlStart {
					continue
				}
				if string(cname) == "srgbClr" {
					if raw, ok := xmlAttrRaw(cattrs, "val", false); ok {
						r.Color = s.pool().internRGB(raw)
					}
				}
				sc.skipElement()
			}
		} else {
			sc.skipElement()
		}
	}
}

func (s *slide) scanPic(sc *xmlScanner, out *[]Block) {
	var width, height float64
	var embed string
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			break
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "spPr":
			for {
				xk, xname, _, _ := sc.next()
				if xk == xmlEOF || xk == xmlEnd {
					break
				}
				if xk != xmlStart {
					continue
				}
				if string(xname) == "xfrm" {
					for {
						ek, ename, eattrs, _ := sc.next()
						if ek == xmlEOF || ek == xmlEnd {
							break
						}
						if ek != xmlStart {
							continue
						}
						if string(ename) == "ext" {
							width, height = sizeAttrs(eattrs, "cx", "cy")
						}
						sc.skipElement()
					}
				} else {
					sc.skipElement()
				}
			}
		case "blipFill":
			for {
				bk, bname, battrs, _ := sc.next()
				if bk == xmlEOF || bk == xmlEnd {
					break
				}
				if bk != xmlStart {
					continue
				}
				if string(bname) == "blip" {
					embed = xmlAttrPrefixed(battrs, "embed")
				}
				sc.skipElement()
			}
		default:
			sc.skipElement()
		}
	}
	if embed != "" {
		if l, ok := s.findLink(embed); ok {
			*out = append(*out, picture(l.target, width, height))
		}
	}
}

func (s *slide) scanGraphicFrame(sc *xmlScanner, out *[]Block) {
	var tbl *Table
	hasChart := false
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			break
		}
		if kind != xmlStart {
			continue
		}
		if string(name) == "graphic" {
			for {
				gk, gname, _, _ := sc.next()
				if gk == xmlEOF || gk == xmlEnd {
					break
				}
				if gk != xmlStart {
					continue
				}
				if string(gname) == "graphicData" {
					for {
						dk, dname, _, _ := sc.next()
						if dk == xmlEOF || dk == xmlEnd {
							break
						}
						if dk != xmlStart {
							continue
						}
						switch string(dname) {
						case "tbl":
							tbl = s.scanSlideTable(sc)
						case "chart":
							hasChart = true
							sc.skipElement()
						default:
							sc.skipElement()
						}
					}
				} else {
					sc.skipElement()
				}
			}
		} else {
			sc.skipElement()
		}
	}
	if tbl != nil {
		*out = append(*out, Block{Table: tbl})
	} else if hasChart {
		*out = append(*out, Block{Other: "chart"})
	} else {
		*out = append(*out, Block{Other: "object"})
	}
}

func (s *slide) scanSlideTable(sc *xmlScanner) *Table {
	t := &Table{}
	s.scanSlideTableRows(sc, &t.Rows)
	return t
}

func (s *slide) scanSlideTableRows(sc *xmlScanner, rows *[][]TableCell) {
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			return
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "tr":
			var row []TableCell
			for {
				ck, cname, cattrs, _ := sc.next()
				if ck == xmlEOF || ck == xmlEnd {
					break
				}
				if ck != xmlStart {
					continue
				}
				if string(cname) != "tc" {
					sc.skipElement()
					continue
				}
				var blocks []Block
				for {
					tk, tname, _, _ := sc.next()
					if tk == xmlEOF || tk == xmlEnd {
						break
					}
					if tk != xmlStart {
						continue
					}
					if string(tname) == "txBody" {
						s.scanSlideTxBody(sc, false, false, &blocks)
					} else {
						sc.skipElement()
					}
				}
				hm, _ := xmlAttrRaw(cattrs, "hMerge", false)
				if string(hm) == "1" || string(hm) == "true" {
					continue
				}
				span, _ := xmlAttrInt(cattrs, "gridSpan")
				row = append(row, TableCell{Span: min(max(span, 1), 64), Blocks: blocks})
			}
			*rows = append(*rows, row)
		case "Fallback":
			sc.skipElement()
		default:
			s.scanSlideTableRows(sc, rows)
		}
	}
}

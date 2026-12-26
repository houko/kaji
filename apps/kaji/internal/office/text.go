package office

import (
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/beevik/etree"
)

// Block is a piece of a Word document or a presentation: one of its fields is set.
type Block struct {
	Paragraph *Paragraph
	Table     *Table
	Picture   *Picture
	// Slide starts a slide with its number from 1, and Notes its speaker notes.
	Slide int
	Notes bool
	// Other names content that is not shown, such as "chart".
	Other string
}

// Paragraph is a paragraph of text. Key names it in Edits.
type Paragraph struct {
	Key  string
	Runs []Run
	// Heading is the level of a heading from 1, 0 for body text.
	Heading int
	// Marker is what stands before a list item, and Level how deep it is indented.
	Marker string
	Level  int
	Align  string // "" | center | right
}

// Text is the paragraph without its formatting.
func (p *Paragraph) Text() string {
	switch len(p.Runs) {
	case 0:
		return ""
	case 1:
		return p.Runs[0].Text
	}
	total := 0
	for _, r := range p.Runs {
		total += len(r.Text)
	}
	var b strings.Builder
	b.Grow(total)
	for _, r := range p.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// Run is text of one look. A line break in it is "\n" and a tab "\t".
type Run struct {
	Text                            string
	Bold, Italic, Underline, Strike bool
	Color                           string // RRGGBB, or "" for the default
}

// Table is a table as rows of cells.
type Table struct{ Rows [][]TableCell }

// TableCell is a cell over Span columns.
type TableCell struct {
	Span   int
	Blocks []Block
}

// Picture is a picture in the document's archive (Document.Media) and its size in points, 0 when the document gives none.
type Picture struct {
	Part          string
	Width, Height float64
}

const emuPerPoint = 12700

// piece is a stretch of a paragraph's text in one element: a text element, or a tab or line break that counts as one character.
type piece struct {
	el, run *etree.Element
	text    string
}

func (p piece) plain() bool { return p.el.Tag == "t" }

type keyPatch struct {
	p          *Paragraph
	start, end int
}

type runTextPatch struct {
	runs       []Run
	idx        int
	start, end int
}

// proseShared holds reusable scratch buffers and slabs shared across all parts of a single Load (or worker).
type proseShared struct {
	runBuf       []byte
	rawScratch   []byte
	runScratch   []Run
	spanScratch  [][2]int
	paraSlab     []Paragraph
	runSlab      []Run
	blockSlab    []Block
	cellSlab     []TableCell
	rowSlab      [][]TableCell
	tableSlab    []Table
	useArena     bool
	keyArena     []byte
	keyPatches   []keyPatch
	textArena    []byte
	textPatches  []runTextPatch
	colorInterns [8]string
	colorCount   int
	colorMap     map[string]string
}

func (sh *proseShared) internRGB(b []byte) string {
	if len(b) != 6 {
		return ""
	}
	for i := range 6 {
		c := b[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return ""
		}
	}
	if sh.colorMap != nil {
		if s, ok := sh.colorMap[string(b)]; ok {
			return s
		}
		s := string(b)
		sh.colorMap[s] = s
		return s
	}
	for i := range sh.colorCount {
		if sh.colorInterns[i] == string(b) {
			return sh.colorInterns[i]
		}
	}
	s := string(b)
	if sh.colorCount < len(sh.colorInterns) {
		sh.colorInterns[sh.colorCount] = s
		sh.colorCount++
		return s
	}
	sh.colorMap = make(map[string]string, 16)
	for i := range sh.colorCount {
		c := sh.colorInterns[i]
		sh.colorMap[c] = c
	}
	sh.colorMap[s] = s
	return s
}

func (sh *proseShared) allocTable() *Table {
	if len(sh.tableSlab) == 0 {
		sh.tableSlab = make([]Table, 16)
	}
	t := &sh.tableSlab[0]
	sh.tableSlab = sh.tableSlab[1:]
	return t
}

func (sh *proseShared) copyBlocks(src []Block) []Block {
	n := len(src)
	if n == 0 {
		return nil
	}
	if len(sh.blockSlab) < n {
		sh.blockSlab = make([]Block, max(64, n))
	}
	out := sh.blockSlab[:n:n]
	sh.blockSlab = sh.blockSlab[n:]
	copy(out, src)
	return out
}

func (sh *proseShared) copyCells(src []TableCell) []TableCell {
	n := len(src)
	if n == 0 {
		return nil
	}
	if len(sh.cellSlab) < n {
		sh.cellSlab = make([]TableCell, max(64, n))
	}
	out := sh.cellSlab[:n:n]
	sh.cellSlab = sh.cellSlab[n:]
	copy(out, src)
	return out
}

func (sh *proseShared) copyTableRows(src [][]TableCell) [][]TableCell {
	n := len(src)
	if n == 0 {
		return nil
	}
	if len(sh.rowSlab) < n {
		sh.rowSlab = make([][]TableCell, max(32, n))
	}
	out := sh.rowSlab[:n:n]
	sh.rowSlab = sh.rowSlab[n:]
	copy(out, src)
	return out
}

func bytesToOwnedString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if cap(b) <= len(b)*2+4096 {
		return unsafe.String(unsafe.SliceData(b), len(b))
	}
	return string(b)
}

// finalizeArena materializes batched arena strings into Paragraph.Key and Run.Text with at most two string allocations.
func (sh *proseShared) finalizeArena() {
	if len(sh.keyPatches) > 0 {
		s := bytesToOwnedString(sh.keyArena)
		for _, kp := range sh.keyPatches {
			kp.p.Key = s[kp.start:kp.end]
		}
		sh.keyPatches = sh.keyPatches[:0]
		sh.keyArena = nil
	}
	if len(sh.textPatches) > 0 {
		s := bytesToOwnedString(sh.textArena)
		for _, tp := range sh.textPatches {
			tp.runs[tp.idx].Text = s[tp.start:tp.end]
		}
		sh.textPatches = sh.textPatches[:0]
		sh.textArena = nil
	}
}

// prose reads and changes the paragraphs of one part. Word (w:) and PowerPoint (a:) write runs alike: r elements with an rPr and a t.
type prose struct {
	doc       *Document
	part      string
	keyPrefix string
	edits     Edits
	count     int
	word      bool
	pieceBuf  []piece
	shared    *proseShared
}

func (w *prose) pool() *proseShared {
	if w.shared == nil {
		w.shared = &proseShared{}
	}
	return w.shared
}

func (w *prose) allocParagraph(key string) *Paragraph {
	sh := w.pool()
	if len(sh.paraSlab) == 0 {
		sh.paraSlab = make([]Paragraph, 32)
	}
	p := &sh.paraSlab[0]
	sh.paraSlab = sh.paraSlab[1:]
	p.Key = key
	return p
}

func (w *prose) allocParagraphNextKey() *Paragraph {
	sh := w.pool()
	if len(sh.paraSlab) == 0 {
		sh.paraSlab = make([]Paragraph, 32)
	}
	p := &sh.paraSlab[0]
	sh.paraSlab = sh.paraSlab[1:]
	if w.keyPrefix == "" {
		w.keyPrefix = w.part + "#"
	}
	if sh.useArena {
		start := len(sh.keyArena)
		sh.keyArena = append(sh.keyArena, w.keyPrefix...)
		sh.keyArena = strconv.AppendInt(sh.keyArena, int64(w.count), 10)
		sh.keyPatches = append(sh.keyPatches, keyPatch{p: p, start: start, end: len(sh.keyArena)})
		w.count++
		return p
	}
	p.Key = w.nextKey()
	return p
}

func (w *prose) copyRuns(src []Run) []Run {
	n := len(src)
	if n == 0 {
		return nil
	}
	sh := w.pool()
	if len(sh.runSlab) < n {
		sh.runSlab = make([]Run, max(64, n))
	}
	out := sh.runSlab[:n:n]
	sh.runSlab = sh.runSlab[n:]
	copy(out, src)
	return out
}

func (w *prose) nextKey() string {
	if w.keyPrefix == "" {
		w.keyPrefix = w.part + "#"
	}
	var buf [96]byte
	out := append(buf[:0], w.keyPrefix...)
	out = strconv.AppendInt(out, int64(w.count), 10)
	w.count++
	return string(out)
}

// runAcc merges adjacent text fragments with identical formatting into Run slices
// using reusable buffers in proseShared so runAcc never escapes to the heap.
type runAcc struct {
	w      *prose
	sh     *proseShared
	cur    Run
	hasCur bool
}

func (w *prose) newRunAcc() runAcc {
	sh := w.pool()
	sh.runBuf = sh.runBuf[:0]
	sh.runScratch = sh.runScratch[:0]
	sh.spanScratch = sh.spanScratch[:0]
	return runAcc{w: w, sh: sh}
}

func (a *runAcc) add(look Run, text string) {
	if text == "" {
		return
	}
	if a.hasCur && a.cur == look {
		a.sh.runBuf = append(a.sh.runBuf, text...)
		return
	}
	a.flush()
	a.cur = look
	a.hasCur = true
	a.sh.runBuf = append(a.sh.runBuf[:0], text...)
}

func (a *runAcc) addRaw(look Run, raw []byte, isCData bool) {
	if len(raw) == 0 {
		return
	}
	if !a.hasCur || a.cur != look {
		a.flush()
		a.cur = look
		a.hasCur = true
		a.sh.runBuf = a.sh.runBuf[:0]
	}
	if isCData {
		a.sh.runBuf = append(a.sh.runBuf, raw...)
	} else {
		a.sh.runBuf = xmlAppendUnescaped(a.sh.runBuf, raw)
	}
}

func (a *runAcc) flush() {
	if !a.hasCur {
		return
	}
	sh := a.sh
	if len(sh.runBuf) > 0 {
		if sh.useArena {
			start := len(sh.textArena)
			sh.textArena = append(sh.textArena, sh.runBuf...)
			sh.spanScratch = append(sh.spanScratch, [2]int{start, len(sh.textArena)})
			a.cur.Text = ""
			sh.runScratch = append(sh.runScratch, a.cur)
		} else {
			a.cur.Text = string(sh.runBuf)
			sh.runScratch = append(sh.runScratch, a.cur)
		}
		sh.runBuf = sh.runBuf[:0]
	}
	a.hasCur = false
}

func (a *runAcc) finish() []Run {
	a.flush()
	sh := a.sh
	out := a.w.copyRuns(sh.runScratch)
	if sh.useArena && len(out) > 0 {
		for i, sp := range sh.spanScratch {
			sh.textPatches = append(sh.textPatches, runTextPatch{runs: out, idx: i, start: sp[0], end: sp[1]})
		}
	}
	return out
}

// runHolders are the elements in a Word paragraph whose runs are part of its text. Deleted and moved-away text (del, moveFrom) is not.
var runHolders = map[string]bool{"hyperlink": true, "ins": true, "moveTo": true, "smartTag": true, "sdt": true, "sdtContent": true, "fldSimple": true, "customXml": true, "dir": true, "bdo": true}

func (w *prose) piecesInto(out []piece, p *etree.Element) []piece {
	for _, tok := range p.Child {
		c, ok := tok.(*etree.Element)
		if !ok {
			continue
		}
		switch {
		case c.Tag == "r":
			for _, ttok := range c.Child {
				t, ok := ttok.(*etree.Element)
				if !ok {
					continue
				}
				switch {
				case t.Tag == "t":
					out = append(out, piece{t, c, t.Text()})
				case w.word && t.Tag == "tab":
					out = append(out, piece{t, c, "\t"})
				case w.word && (t.Tag == "cr" || t.Tag == "br" && (attr(t, "type") == "" || attr(t, "type") == "textWrapping")):
					out = append(out, piece{t, c, "\n"})
				}
			}
		case !w.word && c.Tag == "br":
			out = append(out, piece{c, c, "\n"})
		case w.word && runHolders[c.Tag]:
			out = w.piecesInto(out, c)
		}
	}
	return out
}

func (w *prose) pieces(p *etree.Element) []piece {
	return w.piecesInto(nil, p)
}

// paragraph reads p after applying its edit. Paragraphs are numbered in the order they are read, which edits do not change.
func (w *prose) paragraph(p *etree.Element) *Paragraph {
	key := w.nextKey()
	if len(w.edits) > 0 {
		if text, ok := w.edits[key]; ok {
			w.setText(p, text)
			w.doc.pkg.changed[w.part] = true
		}
	}
	out := w.allocParagraph(key)
	pcs := w.piecesInto(w.pieceBuf[:0], p)
	w.pieceBuf = pcs
	acc := w.newRunAcc()
	for _, pc := range pcs {
		if pc.text == "" {
			continue
		}
		acc.add(w.look(child(pc.run, "rPr")), pc.text)
	}
	out.Runs = acc.finish()
	clear(pcs)
	if w.doc.texts != nil {
		w.doc.texts[key] = out
	}
	return out
}

func wordFlagOn(e *etree.Element) bool {
	switch attr(e, "val") {
	case "0", "false", "off", "none":
		return false
	}
	return true
}

func (w *prose) look(pr *etree.Element) Run {
	if pr == nil {
		return Run{}
	}
	if !w.word {
		var r Run
		for _, a := range pr.Attr {
			switch a.Key {
			case "b":
				r.Bold = a.Value == "1" || a.Value == "true"
			case "i":
				r.Italic = a.Value == "1" || a.Value == "true"
			case "u":
				r.Underline = a.Value != "" && a.Value != "none"
			case "strike":
				r.Strike = a.Value != "" && a.Value != "noStrike"
			}
		}
		if clr := child(pr, "solidFill", "srgbClr"); clr != nil {
			r.Color = rgb(attr(clr, "val"))
		}
		return r
	}
	var r Run
	for _, tok := range pr.Child {
		c, ok := tok.(*etree.Element)
		if !ok {
			continue
		}
		switch c.Tag {
		case "b":
			r.Bold = wordFlagOn(c)
		case "i":
			r.Italic = wordFlagOn(c)
		case "u":
			r.Underline = wordFlagOn(c)
		case "strike":
			r.Strike = wordFlagOn(c)
		case "color":
			r.Color = rgb(attr(c, "val"))
		}
	}
	return r
}

// rgb returns v when it is a color as RRGGBB, else "".
func rgb(v string) string {
	if len(v) != 6 {
		return ""
	}
	for i := range 6 {
		c := v[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return ""
		}
	}
	return v
}

// setText changes p's text to text. Only what differs is touched, so words that stay keep their formatting, links and fields, and new ones take the look of the text before them.
func (w *prose) setText(p *etree.Element, text string) {
	text = clean(text)
	pieces := w.pieces(p)
	var old strings.Builder
	for _, pc := range pieces {
		old.WriteString(pc.text)
	}
	from, to, added := difference(old.String(), text)
	if from == to && added == "" {
		return
	}

	// The new text goes after the character before it, or before the first one when it leads.
	var host *piece
	offset, at := 0, 0
	var gone []*etree.Element
	for i := range pieces {
		pc := &pieces[i]
		start, end := at, at+len(pc.text)
		at = end
		if i == 0 && from == 0 || start < from && from <= end {
			host, offset = pc, from-start
		}
		cutFrom, cutTo := max(from, start), min(to, end)
		switch {
		case cutFrom >= cutTo:
		case pc.plain():
			pc.text = pc.text[:cutFrom-start] + pc.text[cutTo-start:]
			w.setPiece(pc)
		default:
			gone = append(gone, pc.el)
		}
	}
	if host != nil && host.plain() && !strings.ContainsAny(added, w.breaks()) {
		host.text = host.text[:offset] + added + host.text[offset:]
		w.setPiece(host)
	} else {
		w.insert(p, host, offset, added)
	}
	for _, el := range gone {
		el.Parent().RemoveChild(el)
	}
}

// breaks are the characters that are elements of their own instead of text.
func (w *prose) breaks() string {
	if w.word {
		return "\n\t"
	}
	return "\n"
}

func (w *prose) setPiece(pc *piece) {
	pc.el.SetText(pc.text)
	if w.word && strings.TrimSpace(pc.text) != pc.text {
		pc.el.CreateAttr("xml:space", "preserve")
	}
}

// insert puts text into p after the first offset bytes of host, which for a break are 0 or 1, or as p's only text when host is nil.
func (w *prose) insert(p *etree.Element, host *piece, offset int, text string) {
	name := func(tag string) string {
		if p.Space == "" {
			return tag
		}
		return p.Space + ":" + tag
	}
	newRun := func() *etree.Element {
		run := etree.NewElement(name("r"))
		var pr *etree.Element
		switch {
		case host != nil:
			pr = child(host.run, "rPr")
		case w.word:
			pr = child(p, "pPr", "rPr")
		default:
			pr = child(p, "endParaRPr")
		}
		if pr != nil {
			pr = pr.Copy()
			pr.Tag = "rPr"
			run.AddChild(pr)
		}
		return run
	}
	// The new runs go after host's run, which is cut in two when the text goes into its middle.
	parent, index := p, -1
	var rest *etree.Element
	switch {
	case host != nil && !host.plain() && offset == 0:
		parent, index = host.run.Parent(), host.run.Index()
	case host != nil:
		parent, index = host.run.Parent(), host.run.Index()+1
		if host.run != host.el {
			after := host.el.Index() + 1
			tail := newRun()
			if host.plain() && offset < len(host.text) {
				t := tail.CreateElement(name("t"))
				w.setPiece(&piece{el: t, text: host.text[offset:]})
				host.text = host.text[:offset]
				w.setPiece(host)
			}
			for len(host.run.Child) > after {
				tail.AddChild(host.run.Child[after])
			}
			if len(tail.ChildElements()) > 1 || len(tail.ChildElements()) == 1 && tail.ChildElements()[0].Tag != "rPr" {
				rest = tail
			}
		}
	case child(p, "endParaRPr") != nil:
		index = child(p, "endParaRPr").Index()
	default:
		index = len(p.Child)
	}
	add := func(e *etree.Element) {
		parent.InsertChildAt(index, e)
		index++
	}
	for text != "" {
		n := strings.IndexAny(text, w.breaks())
		if n != 0 {
			if n < 0 {
				n = len(text)
			}
			run := newRun()
			w.setPiece(&piece{el: run.CreateElement(name("t")), text: text[:n]})
			add(run)
			text = text[n:]
			continue
		}
		run := newRun()
		switch {
		case !w.word:
			br := etree.NewElement(name("br"))
			if pr := child(run, "rPr"); pr != nil {
				br.AddChild(pr)
			}
			run = br
		case text[0] == '\t':
			run.CreateElement(name("tab"))
		default:
			run.CreateElement(name("br"))
		}
		add(run)
		text = text[1:]
	}
	if rest != nil {
		add(rest)
	}
}

// clean drops the characters XML cannot hold and makes every line end "\n".
func clean(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0xFFFE || r == 0xFFFF || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
}

// difference returns the bytes from..to of old that added replaces to make it next, on rune boundaries.
func difference(old, next string) (from, to int, added string) {
	for from < len(old) && from < len(next) {
		a, n := utf8.DecodeRuneInString(old[from:])
		b, m := utf8.DecodeRuneInString(next[from:])
		if a != b || n != m {
			break
		}
		from += n
	}
	to = len(old)
	end := len(next)
	for to > from && end > from {
		a, n := utf8.DecodeLastRuneInString(old[from:to])
		b, m := utf8.DecodeLastRuneInString(next[from:end])
		if a != b || n != m {
			break
		}
		to -= n
		end -= m
	}
	return from, to, next[from:end]
}

// size reads the width and height attributes of e, in EMU.
func size(e *etree.Element, width, height string) (float64, float64) {
	w, _ := strconv.ParseFloat(attr(e, width), 64)
	h, _ := strconv.ParseFloat(attr(e, height), 64)
	return w / emuPerPoint, h / emuPerPoint
}

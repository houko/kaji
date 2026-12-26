package office

import (
	"bytes"
	"context"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xuri/excelize/v2"
	"github.com/xuri/nfp"
)

// calculationTime bounds how long a load works out formulas whose results are not in the file; the rest show as formulas.
const calculationTime = 5 * time.Second

// Sheet is a worksheet.
type Sheet struct {
	Name string
	// Rows are the texts of the used cells as Excel would show them.
	Rows [][]string
	// Columns is the number of used columns.
	Columns int
	// Err says why a sheet has no rows, such as a sheet that is a chart.
	Err error

	book         *workbook
	prefix       string // Name + "!"
	merges       []mergeRange
	widths       map[int]float64
	cellLooks    map[cellPos]Look
	keyCache     [][]string
	hasCells     bool
	cells        [][]sheetCell // indexed by 0-based row, sorted by 1-based col
	formulas     map[cellPos]string
	rowStyles    map[int]int // 1-based row -> style ID
	colStyles    []colStyleRange
	colWidths    []colWidthRange
	defaultChars float64
}

type colWidthRange struct {
	minCol, maxCol int
	width          float64
}

type colStyleRange struct {
	minCol, maxCol int
	style          int
}

type cellKind uint8

const (
	cellKindNum cellKind = iota
	cellKindShared
	cellKindBool
	cellKindStr
	cellKindInline
	cellKindDate
	cellKindError
)

const (
	cellFlagFormula uint8 = 1 << iota
	cellFlagSharedFormula
)

type sheetCell struct {
	raw   string
	col   int32 // 1-based
	style int32
	kind  cellKind
	flags uint8
}

func (c sheetCell) hasFormula() bool      { return c.flags&cellFlagFormula != 0 }
func (c sheetCell) isSharedFormula() bool { return c.flags&cellFlagSharedFormula != 0 }

type mergeRange struct {
	fromCol, fromRow int
	toCol, toRow     int
	start            string
}

type cellPos struct {
	row, col int
}

// Look is how a cell is formatted.
type Look struct {
	Bold, Italic bool
	Color, Fill  string // RRGGBB, or "" for the default
	Align        string // "" | center | right
}

type workbook struct {
	rawData        []byte
	pkg            *archive
	file           *excelize.File
	looks          map[int]Look
	dates          map[int]bool
	textFmt        map[int]bool
	looksSlice     []Look
	looksLoaded    []bool
	datesSlice     []bool
	textFmtSlice   []bool
	styleFallback  []bool
	date1904Known  bool
	isDate1904     bool
	sstLoaded      bool
	sst            []string
	styleNumFmt    []int
	styleHasCustom []bool
	sheetsByName   map[string]*Sheet
}

func (b *workbook) ensureExcelize() (*excelize.File, error) {
	if b.file != nil {
		return b.file, nil
	}
	f, err := excelize.OpenReader(bytes.NewReader(b.rawData), excelize.Options{UnzipSizeLimit: maxUnpacked, UnzipXMLSizeLimit: maxUnpacked})
	if err != nil {
		return nil, err
	}
	b.file = f
	return f, nil
}

// excelizeFile returns the underlying excelize.File, lazily opening it when needed.
func (b *workbook) excelizeFile() *excelize.File {
	f, _ := b.ensureExcelize()
	return f
}

func (d *Document) loadWorkbook(data []byte, edits Edits) error {
	if len(edits) == 0 {
		if ok, err := d.loadWorkbookFast(data); ok || err != nil {
			return err
		}
	}
	if err := checkZipSize(data); err != nil {
		return err
	}
	// Equal limits keep excelize from unpacking large sheets into temporary files, which a browser does not have.
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxUnpacked, UnzipXMLSizeLimit: maxUnpacked})
	if err != nil {
		return err
	}
	b := &workbook{
		rawData:      data,
		file:         f,
		looks:        map[int]Look{},
		dates:        map[int]bool{},
		textFmt:      map[int]bool{},
		sheetsByName: map[string]*Sheet{},
	}
	d.book = b
	if err := b.apply(edits); err != nil {
		return err
	}
	b.initStyleMeta()
	var sheetPaths map[string]string
	if len(edits) == 0 {
		sheetPaths = b.resolveSheetPaths()
	}
	ctx, cancel := context.WithTimeout(context.Background(), calculationTime)
	defer cancel()
	for _, name := range f.GetSheetList() {
		if visible, err := f.GetSheetVisible(name); err == nil && !visible {
			continue
		}
		var s *Sheet
		if xmlPath, ok := sheetPaths[name]; ok {
			if raw, ok := f.Pkg.Load(xmlPath); ok {
				if rawBytes, ok := raw.([]byte); ok {
					s = b.scanSheet(ctx, name, rawBytes)
				}
			}
		}
		if s == nil {
			s = b.sheet(ctx, name)
		}
		b.sheetsByName[name] = s
		d.Sheets = append(d.Sheets, s)
	}
	return nil
}

type wbSheetRef struct {
	name string
	rid  string
}

func (d *Document) loadWorkbookFast(data []byte) (bool, error) {
	pkg, err := openArchive(data)
	if err != nil {
		return false, err
	}
	mainPart, err := pkg.main()
	if err != nil {
		return false, nil
	}
	wbData, wbBP, err := pkg.readPooled(mainPart)
	if err != nil {
		return false, nil
	}
	sheets, isDate1904, ok := parseWorkbookXML(wbData)
	releaseZipBuf(wbBP)
	if !ok || len(sheets) == 0 {
		return false, nil
	}
	links := pkg.links(mainPart)
	b := &workbook{
		rawData:       data,
		pkg:           pkg,
		date1904Known: true,
		isDate1904:    isDate1904,
		sheetsByName:  make(map[string]*Sheet, len(sheets)),
	}
	if stylesPart := findLinkKind(links, "styles"); stylesPart != "" {
		if sData, sBP, err := pkg.readPooled(stylesPart); err == nil {
			b.parseStylesFast(sData)
			releaseZipBuf(sBP)
		}
	}
	d.book = b
	d.Sheets = make([]*Sheet, 0, len(sheets))
	ctx, cancel := context.WithTimeout(context.Background(), calculationTime)
	defer cancel()
	for _, sh := range sheets {
		var s *Sheet
		if l, ok := links[sh.rid]; ok && l.kind == "worksheet" {
			if raw, rawBP, err := pkg.readPooled(l.target); err == nil {
				s = b.scanSheet(ctx, sh.name, raw)
				releaseZipBuf(rawBP)
			}
		}
		if s == nil {
			if _, err := b.ensureExcelize(); err != nil {
				return false, err
			}
			s = b.sheet(ctx, sh.name)
		}
		b.sheetsByName[sh.name] = s
		d.Sheets = append(d.Sheets, s)
	}
	return true, nil
}

func parseWorkbookXML(data []byte) (sheets []wbSheetRef, isDate1904 bool, ok bool) {
	sc := newXMLScanner(data)
	depth := 0
	sawRoot := false
	inSheets := false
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
				if string(name) != "workbook" {
					return nil, false, false
				}
				sawRoot = true
			case 2:
				switch string(name) {
				case "workbookPr":
					if v, has := xmlAttrRaw(attrs, "date1904", false); has {
						isDate1904 = string(v) == "1" || equalFoldASCII(v, "true")
					}
				case "sheets":
					inSheets = true
				}
			case 3:
				if inSheets && string(name) == "sheet" {
					if st, has := xmlAttrRaw(attrs, "state", false); has && (string(st) == "hidden" || string(st) == "veryHidden") {
						continue
					}
					shName := xmlAttr(attrs, "name")
					rid := xmlAttrPrefixed(attrs, "id")
					if shName != "" && rid != "" {
						sheets = append(sheets, wbSheetRef{name: shName, rid: rid})
					}
				}
			}
		case xmlEnd:
			if depth == 2 {
				inSheets = false
			}
			depth--
		}
	}
	if sc.err != nil || !sawRoot {
		return nil, false, false
	}
	return sheets, isDate1904, true
}

func isBuiltInNumFmt(id int) bool {
	if id >= 0 && id <= 49 {
		return true
	}
	if id >= 50 && id <= 58 {
		return true
	}
	return false
}

func xmlBoolAttrDefaultTrue(attrs []byte, name string) bool {
	v, ok := xmlAttrRaw(attrs, name, false)
	if !ok {
		return true
	}
	return !(string(v) == "0" || equalFoldASCII(v, "false"))
}

func xmlBoolValAttr(attrs []byte) bool {
	v, ok := xmlAttrRaw(attrs, "val", false)
	if !ok {
		return true
	}
	return !(string(v) == "0" || equalFoldASCII(v, "false"))
}

func datedFormatCode(code string) bool {
	parser := nfp.NumberFormatParser()
	for _, section := range parser.Parse(code) {
		for _, item := range section.Items {
			if item.TType == nfp.TokenTypeDateTimes && strings.ContainsAny(strings.ToLower(item.TValue), "yd") {
				return true
			}
		}
	}
	return false
}

func (b *workbook) parseStylesFast(data []byte) {
	type fastFont struct {
		bold, italic bool
		color        string
	}
	type fastFill struct {
		solid    bool
		color    string
		fallback bool
	}
	type fastXf struct {
		numFmtID  int
		hasFont   bool
		fontID    int
		hasFill   bool
		fillID    int
		applyFont bool
		applyFill bool
		applyAlgn bool
		align     string
	}
	var customFmts map[int]string
	var fonts []fastFont
	var fills []fastFill
	var xfs []fastXf

	sc := newXMLScanner(data)
	// Find root <styleSheet>
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF {
			return
		}
		if kind == xmlStart {
			if string(name) != "styleSheet" {
				return
			}
			break
		}
	}
	for {
		kind, name, _, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			break
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "numFmts":
			for {
				ck, cname, cattrs, _ := sc.next()
				if ck == xmlEOF || ck == xmlEnd {
					break
				}
				if ck != xmlStart {
					continue
				}
				if string(cname) == "numFmt" {
					if id, ok := xmlAttrInt(cattrs, "numFmtId"); ok {
						if customFmts == nil {
							customFmts = make(map[int]string, 8)
						}
						customFmts[id] = xmlAttr(cattrs, "formatCode")
					}
				}
				sc.skipElement()
			}
		case "fonts":
			for {
				ck, cname, _, _ := sc.next()
				if ck == xmlEOF || ck == xmlEnd {
					break
				}
				if ck != xmlStart {
					continue
				}
				if string(cname) != "font" {
					sc.skipElement()
					continue
				}
				var fnt fastFont
				for {
					fk, fname, fattrs, _ := sc.next()
					if fk == xmlEOF || fk == xmlEnd {
						break
					}
					if fk != xmlStart {
						continue
					}
					switch string(fname) {
					case "b":
						fnt.bold = xmlBoolValAttr(fattrs)
					case "i":
						fnt.italic = xmlBoolValAttr(fattrs)
					case "color":
						if rawRGB, ok := xmlAttrRaw(fattrs, "rgb", false); ok && len(rawRGB) > 0 {
							s := string(rawRGB)
							s = strings.TrimPrefix(s, "FF")
							fnt.color = solid(s)
						}
					}
					sc.skipElement()
				}
				fonts = append(fonts, fnt)
			}
		case "fills":
			for {
				ck, cname, _, _ := sc.next()
				if ck == xmlEOF || ck == xmlEnd {
					break
				}
				if ck != xmlStart {
					continue
				}
				if string(cname) != "fill" {
					sc.skipElement()
					continue
				}
				var fl fastFill
				for {
					fk, fname, fattrs, _ := sc.next()
					if fk == xmlEOF || fk == xmlEnd {
						break
					}
					if fk != xmlStart {
						continue
					}
					if string(fname) == "patternFill" {
						pt, _ := xmlAttrRaw(fattrs, "patternType", false)
						isSolid := equalFoldASCII(pt, "solid")
						fl.solid = isSolid
						var bgColor, fgColor string
						var hasBg, hasFg, bgFallback, fgFallback bool
						for {
							pk, pname, pattrs, _ := sc.next()
							if pk == xmlEOF || pk == xmlEnd {
								break
							}
							if pk != xmlStart {
								continue
							}
							isFg := string(pname) == "fgColor"
							isBg := string(pname) == "bgColor"
							if isSolid && (isFg || isBg) {
								if auto, ok := xmlAttrRaw(pattrs, "auto", false); ok && (string(auto) == "1" || equalFoldASCII(auto, "true")) {
									// auto ignored
								} else if _, hasTheme := xmlAttrRaw(pattrs, "theme", false); hasTheme {
									if isFg {
										hasFg, fgFallback = true, true
									} else {
										hasBg, bgFallback = true, true
									}
								} else if _, hasIdx := xmlAttrRaw(pattrs, "indexed", false); hasIdx {
									if isFg {
										hasFg, fgFallback = true, true
									} else {
										hasBg, bgFallback = true, true
									}
								} else if _, hasTint := xmlAttrRaw(pattrs, "tint", false); hasTint {
									if isFg {
										hasFg, fgFallback = true, true
									} else {
										hasBg, bgFallback = true, true
									}
								} else if rawRGB, ok := xmlAttrRaw(pattrs, "rgb", false); ok && len(rawRGB) > 0 {
									c := solid(string(rawRGB))
									if isFg {
										hasFg, fgColor = true, c
									} else {
										hasBg, bgColor = true, c
									}
								}
							}
							sc.skipElement()
						}
						if hasFg {
							fl.color, fl.fallback = fgColor, fgFallback
						} else if hasBg {
							fl.color, fl.fallback = bgColor, bgFallback
						}
					} else {
						sc.skipElement()
					}
				}
				fills = append(fills, fl)
			}
		case "cellXfs":
			for {
				ck, cname, cattrs, _ := sc.next()
				if ck == xmlEOF || ck == xmlEnd {
					break
				}
				if ck != xmlStart {
					continue
				}
				if string(cname) != "xf" {
					sc.skipElement()
					continue
				}
				xf := fastXf{
					applyFont: xmlBoolAttrDefaultTrue(cattrs, "applyFont"),
					applyFill: xmlBoolAttrDefaultTrue(cattrs, "applyFill"),
					applyAlgn: xmlBoolAttrDefaultTrue(cattrs, "applyAlignment"),
				}
				xf.numFmtID, _ = xmlAttrInt(cattrs, "numFmtId")
				xf.fontID, xf.hasFont = xmlAttrInt(cattrs, "fontId")
				xf.fillID, xf.hasFill = xmlAttrInt(cattrs, "fillId")
				for {
					xk, xname, xattrs, _ := sc.next()
					if xk == xmlEOF || xk == xmlEnd {
						break
					}
					if xk != xmlStart {
						continue
					}
					if string(xname) == "alignment" {
						if h, ok := xmlAttrRaw(xattrs, "horizontal", false); ok {
							switch string(h) {
							case "center", "centerContinuous":
								xf.align = "center"
							case "right":
								xf.align = "right"
							}
						}
					}
					sc.skipElement()
				}
				xfs = append(xfs, xf)
			}
		default:
			sc.skipElement()
		}
	}
	if sc.err != nil || len(xfs) == 0 {
		return
	}
	n := len(xfs)
	b.styleNumFmt = make([]int, n)
	b.styleHasCustom = make([]bool, n)
	b.looksSlice = make([]Look, n)
	b.looksLoaded = make([]bool, n)
	b.datesSlice = make([]bool, n)
	b.textFmtSlice = make([]bool, n)
	b.styleFallback = make([]bool, n)
	for i, xf := range xfs {
		id := xf.numFmtID
		b.styleNumFmt[i] = id
		_, isCust := customFmts[id]
		if isCust {
			b.styleHasCustom[i] = true
		}
		var look Look
		needFallback := false
		if xf.applyFont && xf.hasFont && xf.fontID >= 0 && xf.fontID < len(fonts) {
			fnt := fonts[xf.fontID]
			look.Bold, look.Italic, look.Color = fnt.bold, fnt.italic, fnt.color
		}
		if xf.applyFill && xf.hasFill && xf.fillID >= 0 && xf.fillID < len(fills) {
			fl := fills[xf.fillID]
			if fl.fallback {
				needFallback = true
			} else if fl.solid {
				look.Fill = fl.color
			}
		}
		if xf.applyAlgn {
			look.Align = xf.align
		}
		if needFallback {
			b.styleFallback[i] = true
			continue
		}
		b.looksSlice[i] = look
		if !isBuiltInNumFmt(id) && isCust {
			b.datesSlice[i] = datedFormatCode(customFmts[id])
		} else {
			b.datesSlice[i] = id >= 14 && id <= 17 || id == 22 || id >= 27 && id <= 31 || id >= 50 && id <= 58
			b.textFmtSlice[i] = id == 49
		}
		b.looksLoaded[i] = true
	}
}

func (b *workbook) initStyleMeta() {
	if b.file.Styles == nil || b.file.Styles.CellXfs == nil {
		return
	}
	xfs := b.file.Styles.CellXfs.Xf
	if len(xfs) == 0 {
		return
	}
	var custom map[int]bool
	if b.file.Styles.NumFmts != nil && len(b.file.Styles.NumFmts.NumFmt) > 0 {
		custom = make(map[int]bool, len(b.file.Styles.NumFmts.NumFmt))
		for _, nf := range b.file.Styles.NumFmts.NumFmt {
			custom[nf.NumFmtID] = true
		}
	}
	b.styleNumFmt = make([]int, len(xfs))
	b.styleHasCustom = make([]bool, len(xfs))
	for i, xf := range xfs {
		if xf.NumFmtID != nil {
			id := *xf.NumFmtID
			b.styleNumFmt[i] = id
			if custom != nil && custom[id] {
				b.styleHasCustom[i] = true
			}
		}
	}
}

func (b *workbook) resolveSheetPaths() map[string]string {
	if b.file.WorkBook == nil || len(b.file.WorkBook.Sheets.Sheet) == 0 {
		return nil
	}
	rawRels, ok := b.file.Pkg.Load("xl/_rels/workbook.xml.rels")
	if !ok {
		return nil
	}
	relsBytes, ok := rawRels.([]byte)
	if !ok {
		return nil
	}
	rels := map[string]string{}
	sc := newXMLScanner(relsBytes)
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF {
			break
		}
		if kind == xmlStart && string(name) == "Relationship" {
			typ := xmlAttr(attrs, "Type")
			if path.Base(typ) != "worksheet" {
				continue
			}
			target := xmlAttr(attrs, "Target")
			if strings.HasPrefix(target, "/") {
				target = strings.TrimPrefix(path.Clean(target), "/")
			} else {
				target = path.Join("xl", target)
			}
			rels[xmlAttr(attrs, "Id")] = target
		}
	}
	if sc.err != nil {
		return nil
	}
	out := make(map[string]string, len(b.file.WorkBook.Sheets.Sheet))
	for _, sh := range b.file.WorkBook.Sheets.Sheet {
		if target, ok := rels[sh.ID]; ok {
			out[sh.Name] = target
		}
	}
	return out
}

func (b *workbook) loadSharedStrings() {
	if b.sstLoaded {
		return
	}
	b.sstLoaded = true
	var data []byte
	var bp *[]byte
	if b.pkg != nil {
		var err error
		data, bp, err = b.pkg.readPooled("xl/sharedStrings.xml")
		if err != nil {
			return
		}
		defer releaseZipBuf(bp)
	} else if b.file != nil {
		raw, ok := b.file.Pkg.Load("xl/sharedStrings.xml")
		if !ok {
			return
		}
		var okBytes bool
		data, okBytes = raw.([]byte)
		if !okBytes {
			return
		}
	} else {
		return
	}
	sc := newXMLScanner(data)
	arena := make([]byte, 0, len(data)/3)
	var spans [][2]int
	for {
		kind, name, attrs, _ := sc.next()
		if kind == xmlEOF {
			break
		}
		if kind != xmlStart {
			continue
		}
		switch string(name) {
		case "sst":
			if uc, ok := xmlAttrInt(attrs, "uniqueCount"); ok && uc > 0 && uc < 1<<20 {
				spans = make([][2]int, 0, uc)
			} else if cnt, ok := xmlAttrInt(attrs, "count"); ok && cnt > 0 && cnt < 1<<20 {
				spans = make([][2]int, 0, cnt)
			}
		case "si":
			start := len(arena)
			arena = scanSharedStringItemInto(&sc, arena)
			spans = append(spans, [2]int{start, len(arena)})
		}
	}
	if len(spans) == 0 {
		return
	}
	all := bytesToOwnedString(arena)
	b.sst = make([]string, len(spans))
	for i, sp := range spans {
		if sp[1] > sp[0] {
			b.sst[i] = all[sp[0]:sp[1]]
		}
	}
}

func scanSharedStringItemInto(sc *xmlScanner, dst []byte) []byte {
	inT := false
	depth := 1
	for depth > 0 {
		kind, name, _, text := sc.next()
		switch kind {
		case xmlEOF:
			depth = 0
		case xmlStart:
			if string(name) == "rPh" {
				sc.skipElement()
				continue
			}
			depth++
			if string(name) == "t" {
				inT = true
			}
		case xmlEnd:
			if string(name) == "t" {
				inT = false
			}
			depth--
		case xmlCharData, xmlCData:
			if !inT || len(text) == 0 {
				continue
			}
			if kind == xmlCData {
				dst = append(dst, text...)
			} else {
				dst = xmlAppendUnescaped(dst, text)
			}
		}
	}
	return dst
}

func scanSharedStringItem(sc *xmlScanner, sb *strings.Builder) string {
	var first []byte
	var firstIsCData bool
	multi := false
	sb.Reset()
	inT := false
	depth := 1
	for depth > 0 {
		kind, name, _, text := sc.next()
		switch kind {
		case xmlEOF:
			depth = 0
		case xmlStart:
			if string(name) == "rPh" {
				sc.skipElement()
				continue
			}
			depth++
			if string(name) == "t" {
				inT = true
			}
		case xmlEnd:
			if string(name) == "t" {
				inT = false
			}
			depth--
		case xmlCharData, xmlCData:
			if !inT || len(text) == 0 {
				continue
			}
			if first == nil && !multi {
				first = text
				firstIsCData = kind == xmlCData
			} else {
				if !multi {
					multi = true
					if firstIsCData {
						sb.Write(first)
					} else {
						xmlWriteUnescaped(sb, first)
					}
					first = nil
				}
				if kind == xmlCData {
					sb.Write(text)
				} else {
					xmlWriteUnescaped(sb, text)
				}
			}
		}
	}
	if multi {
		return sb.String()
	}
	if len(first) == 0 {
		return ""
	}
	if firstIsCData {
		return string(first)
	}
	return xmlUnescapeString(first)
}

func parseCellRefBytes(b []byte) (col, row int, ok bool) {
	if len(b) < 2 {
		return 0, 0, false
	}
	i := 0
	for i < len(b) {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			col = col*26 + int(c-'A'+1)
		} else if c >= 'a' && c <= 'z' {
			col = col*26 + int(c-'a'+1)
		} else {
			break
		}
		i++
	}
	if col == 0 || col > excelize.MaxColumns || i >= len(b) {
		return 0, 0, false
	}
	for ; i < len(b); i++ {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, 0, false
		}
		row = row*10 + int(c-'0')
		if row > excelize.TotalRows {
			return 0, 0, false
		}
	}
	if row == 0 {
		return 0, 0, false
	}
	return col, row, true
}

func parseCellRefString(s string) (col, row int, ok bool) {
	if len(s) < 2 {
		return 0, 0, false
	}
	i := 0
	for i < len(s) {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			col = col*26 + int(c-'A'+1)
		} else if c >= 'a' && c <= 'z' {
			col = col*26 + int(c-'a'+1)
		} else {
			break
		}
		i++
	}
	if col == 0 || col > excelize.MaxColumns || i >= len(s) {
		return 0, 0, false
	}
	for ; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, 0, false
		}
		row = row*10 + int(c-'0')
		if row > excelize.TotalRows {
			return 0, 0, false
		}
	}
	if row == 0 {
		return 0, 0, false
	}
	return col, row, true
}

type pendingFormula struct {
	r0, c0   int
	formula  string
	isShared bool
}

type cellStrPatch struct {
	r0, cellIdx int32
	start, end  int32
}

type rowStrPatch struct {
	r0, col0   int32
	start, end int32
}

type localStrPatch struct {
	idx        int32
	start, end int32
}

type sheetScanScratch struct {
	vScratch     []byte
	rowCellBuf   []sheetCell
	rowStrBuf    []string
	cellPatches  []cellStrPatch
	rowPatches   []rowStrPatch
	rowCellLocal []localStrPatch
	rowStrLocal  []localStrPatch
	pending      []pendingFormula
}

var sheetScratchPool = sync.Pool{
	New: func() any { return &sheetScanScratch{} },
}

func (b *workbook) scanSheet(ctx context.Context, name string, raw []byte) *Sheet {
	sc := newXMLScanner(raw)
	// Verify root element is <worksheet>.
	sawRoot := false
	for {
		kind, tag, _, _ := sc.next()
		if kind == xmlEOF {
			return nil
		}
		if kind == xmlStart {
			if string(tag) != "worksheet" {
				return nil
			}
			sawRoot = true
			break
		}
	}
	if !sawRoot {
		return nil
	}

	s := &Sheet{Name: name, book: b, prefix: name + "!", hasCells: true, defaultChars: excelDefaultColWidth}
	var sb strings.Builder
	var cellBuf [16]byte
	scratch := sheetScratchPool.Get().(*sheetScanScratch)
	vScratch := scratch.vScratch[:0]
	pending := scratch.pending[:0]
	rowCellBuf := scratch.rowCellBuf[:0]
	rowStrBuf := scratch.rowStrBuf[:0]
	cellPatches := scratch.cellPatches[:0]
	rowPatches := scratch.rowPatches[:0]
	rowCellLocal := scratch.rowCellLocal[:0]
	rowStrLocal := scratch.rowStrLocal[:0]
	defer func() {
		clear(rowCellBuf[:cap(rowCellBuf)])
		clear(rowStrBuf[:cap(rowStrBuf)])
		clear(pending[:cap(pending)])
		if cap(cellPatches) <= 131072 {
			scratch.cellPatches = cellPatches[:0]
		} else {
			scratch.cellPatches = nil
		}
		if cap(rowPatches) <= 131072 {
			scratch.rowPatches = rowPatches[:0]
		} else {
			scratch.rowPatches = nil
		}
		scratch.vScratch = vScratch[:0]
		scratch.pending = pending[:0]
		scratch.rowCellBuf = rowCellBuf[:0]
		scratch.rowStrBuf = rowStrBuf[:0]
		scratch.rowCellLocal = rowCellLocal[:0]
		scratch.rowStrLocal = rowStrLocal[:0]
		sheetScratchPool.Put(scratch)
	}()
	var cellSlab []sheetCell
	var strSlab []string
	var valArena []byte
	coveredMerges := 0
	mergesCapped := false
	maxRowUsed := 0

	for {
		kind, tag, attrs, _ := sc.next()
		if kind == xmlEOF || kind == xmlEnd {
			break
		}
		if kind != xmlStart {
			continue
		}
		switch string(tag) {
		case "dimension":
			if refRaw, ok := xmlAttrRaw(attrs, "ref", false); ok {
				if colon := bytes.IndexByte(refRaw, ':'); colon >= 0 {
					if tc, tr, ok2 := parseCellRefBytes(refRaw[colon+1:]); ok2 && tr > 0 && tc > 0 {
						estRows := min(tr, 65536)
						estCols := min(tc, 256)
						s.Rows = make([][]string, 0, estRows)
						s.cells = make([][]sheetCell, 0, estRows)
						estCells := min(estRows*estCols, 131072)
						cellSlab = make([]sheetCell, estCells)
						strSlab = make([]string, estCells)
						valArena = make([]byte, 0, min(len(raw)/6, 2<<20))
					}
				}
			}
			sc.skipElement()
		case "sheetFormatPr":
			if rawW, ok := xmlAttrRaw(attrs, "defaultColWidth", false); ok && len(rawW) > 0 {
				if w, err := strconv.ParseFloat(string(rawW), 64); err == nil && w > 0 {
					s.defaultChars = w
				}
			} else if baseW, ok := xmlAttrInt(attrs, "baseColWidth"); ok && baseW > 0 {
				s.defaultChars = float64(baseW)
			}
			sc.skipElement()
		case "cols":
			for {
				ck, cname, cattrs, _ := sc.next()
				if ck == xmlEOF || ck == xmlEnd {
					break
				}
				if ck != xmlStart {
					continue
				}
				if string(cname) == "col" {
					minC, ok1 := xmlAttrInt(cattrs, "min")
					maxC, ok2 := xmlAttrInt(cattrs, "max")
					if ok1 && ok2 && minC > 0 && maxC >= minC {
						if st, ok := xmlAttrInt(cattrs, "style"); ok && st > 0 {
							s.colStyles = append(s.colStyles, colStyleRange{minCol: minC, maxCol: maxC, style: st})
						}
						if wRaw, ok := xmlAttrRaw(cattrs, "width", false); ok && len(wRaw) > 0 {
							if w, err := strconv.ParseFloat(string(wRaw), 64); err == nil {
								s.colWidths = append(s.colWidths, colWidthRange{minCol: minC, maxCol: maxC, width: w})
							}
						}
					}
				}
				sc.skipElement()
			}
		case "sheetData":
			if s.Rows == nil {
				estCells := min(max(512, len(raw)/40), 131072)
				estRows := min(max(64, len(raw)/512), 65536)
				s.Rows = make([][]string, 0, estRows)
				s.cells = make([][]sheetCell, 0, estRows)
				cellSlab = make([]sheetCell, estCells)
				strSlab = make([]string, estCells)
				valArena = make([]byte, 0, min(max(1024, len(raw)/6), 2<<20))
			}
			curRow := 0
			for {
				rk, rname, rattrs, _ := sc.next()
				if rk == xmlEOF || rk == xmlEnd {
					break
				}
				if rk != xmlStart {
					continue
				}
				if string(rname) != "row" {
					sc.skipElement()
					continue
				}
				if rNum, ok := xmlAttrInt(rattrs, "r"); ok && rNum > 0 {
					if rNum > excelize.TotalRows {
						return nil
					}
					curRow = rNum
				} else {
					curRow++
				}
				if rs, ok := xmlAttrInt(rattrs, "s"); ok && rs > 0 {
					if s.rowStyles == nil {
						s.rowStyles = map[int]int{}
					}
					s.rowStyles[curRow] = rs
				}
				r0 := curRow - 1
				rowStrBuf = rowStrBuf[:0]
				rowCellBuf = rowCellBuf[:0]
				rowCellLocal = rowCellLocal[:0]
				rowStrLocal = rowStrLocal[:0]
				curCol := 0
				for {
					ck, cname, cattrs, _ := sc.next()
					if ck == xmlEOF || ck == xmlEnd {
						break
					}
					if ck != xmlStart {
						continue
					}
					if string(cname) != "c" {
						sc.skipElement()
						continue
					}
					curCol++
					col := curCol
					refRaw, tRaw, styleID := scanCellAttrs(cattrs)
					if len(refRaw) > 0 {
						if cNum, _, ok := parseCellRefBytes(refRaw); ok {
							col = cNum
							curCol = cNum
						}
					}
					ckind := cellKindNum
					if len(tRaw) > 0 {
						switch string(tRaw) {
						case "s":
							ckind = cellKindShared
						case "b":
							ckind = cellKindBool
						case "str":
							ckind = cellKindStr
						case "inlineStr":
							ckind = cellKindInline
						case "d":
							ckind = cellKindDate
						case "e":
							ckind = cellKindError
						}
					}

					var vBytes []byte
					var vIsCData bool
					var rawVal, formula string
					var hasFormula, isShared bool
					rawSpanStart, rawSpanEnd := -1, -1
					for {
						ik, iname, iattrs, _ := sc.next()
						if ik == xmlEOF || ik == xmlEnd {
							break
						}
						if ik != xmlStart {
							continue
						}
						switch string(iname) {
						case "v":
							vBytes, vIsCData = scanSimpleRaw(&sc, &vScratch)
						case "f":
							hasFormula = true
							if ft, ok := xmlAttrRaw(iattrs, "t", false); ok && string(ft) == "shared" {
								isShared = true
							}
							formula = scanSimpleText(&sc, &sb)
						case "is":
							rawSpanStart = len(valArena)
							valArena = scanSharedStringItemInto(&sc, valArena)
							rawSpanEnd = len(valArena)
							if rawSpanEnd == rawSpanStart {
								rawSpanStart, rawSpanEnd = -1, -1
							}
						default:
							sc.skipElement()
						}
					}

					switch ckind {
					case cellKindShared:
						if len(vBytes) > 0 {
							b.loadSharedStrings()
							trimmed := bytes.TrimSpace(vBytes)
							if idx, ok := parseBytesInt(trimmed); ok && idx >= 0 && idx < len(b.sst) {
								rawVal = b.sst[idx]
							}
						}
					case cellKindBool:
						if len(vBytes) > 0 {
							if (len(vBytes) == 1 && vBytes[0] == '1') || equalFoldASCII(vBytes, "true") {
								rawVal = "1"
							} else {
								rawVal = "0"
							}
						}
					case cellKindInline:
						// rawSpan already populated in valArena by <is>
					default:
						if len(vBytes) > 0 {
							rawSpanStart = len(valArena)
							if vIsCData || bytes.IndexByte(vBytes, '&') < 0 {
								valArena = append(valArena, vBytes...)
							} else {
								valArena = xmlAppendUnescaped(valArena, vBytes)
							}
							rawSpanEnd = len(valArena)
						}
					}

					hasRaw := rawVal != "" || rawSpanEnd > rawSpanStart
					if hasRaw || hasFormula || styleID != 0 {
						cellIdx := len(rowCellBuf)
						var flags uint8
						if hasFormula {
							flags |= cellFlagFormula
							if isShared {
								flags |= cellFlagSharedFormula
							}
							if formula != "" {
								if s.formulas == nil {
									s.formulas = make(map[cellPos]string, 8)
								}
								s.formulas[cellPos{row: r0, col: col}] = formula
							}
						}
						rowCellBuf = append(rowCellBuf, sheetCell{
							raw:   rawVal,
							col:   int32(col),
							style: int32(styleID),
							kind:  ckind,
							flags: flags,
						})
						if rawSpanEnd > rawSpanStart {
							rowCellLocal = append(rowCellLocal, localStrPatch{idx: int32(cellIdx), start: int32(rawSpanStart), end: int32(rawSpanEnd)})
						}
					}

					var display string
					dispSpanStart, dispSpanEnd := -1, -1
					var nfID int
					var isCustom bool
					if styleID > 0 && styleID < len(b.styleNumFmt) {
						nfID = b.styleNumFmt[styleID]
						isCustom = b.styleHasCustom[styleID]
					}
					switch ckind {
					case cellKindShared:
						if rawVal != "" {
							if !isCustom && (nfID == 0 || nfID == 49) {
								display = rawVal
							} else {
								display = b.formatCellDisplay(name, col, curRow, ckind, rawVal, styleID, &cellBuf)
							}
						}
					case cellKindInline:
						if rawSpanEnd > rawSpanStart {
							if !isCustom && (nfID == 0 || nfID == 49) {
								dispSpanStart, dispSpanEnd = rawSpanStart, rawSpanEnd
							} else {
								display = b.formatCellDisplay(name, col, curRow, ckind, string(valArena[rawSpanStart:rawSpanEnd]), styleID, &cellBuf)
							}
						}
					case cellKindStr, cellKindError:
						dispSpanStart, dispSpanEnd = rawSpanStart, rawSpanEnd
					case cellKindBool:
						if rawVal == "1" {
							display = "TRUE"
						} else if rawVal == "0" {
							display = "FALSE"
						}
					case cellKindNum:
						if rawSpanEnd > rawSpanStart {
							rawB := valArena[rawSpanStart:rawSpanEnd]
							if !isCustom && (nfID == 0 || nfID == 49) {
								if isCanonicalGeneralDecimalBytes(rawB) {
									dispSpanStart, dispSpanEnd = rawSpanStart, rawSpanEnd
								} else {
									display = formatGeneralNumber(string(rawB))
								}
							} else if !isCustom && nfID == 14 {
								if n, err := parseFloatBytes(rawB); err == nil && n >= 0 {
									if t, err := excelize.ExcelDateToTime(n, b.date1904()); err == nil {
										dispSpanStart = len(valArena)
										m := int(t.Month())
										d := t.Day()
										y := t.Year() % 100
										valArena = append(valArena,
											byte('0'+m/10), byte('0'+m%10), '-',
											byte('0'+d/10), byte('0'+d%10), '-',
											byte('0'+y/10), byte('0'+y%10),
										)
										dispSpanEnd = len(valArena)
									} else {
										display = b.formatCellDisplay(name, col, curRow, ckind, string(rawB), styleID, &cellBuf)
									}
								} else {
									display = b.formatCellDisplay(name, col, curRow, ckind, string(rawB), styleID, &cellBuf)
								}
							} else {
								display = b.formatCellDisplay(name, col, curRow, ckind, string(rawB), styleID, &cellBuf)
							}
						}
					default:
						if hasRaw {
							rv := rawVal
							if rawSpanEnd > rawSpanStart {
								rv = string(valArena[rawSpanStart:rawSpanEnd])
							}
							display = b.formatCellDisplay(name, col, curRow, ckind, rv, styleID, &cellBuf)
						}
					}

					hasDisplay := display != "" || dispSpanEnd > dispSpanStart
					if hasDisplay || hasFormula {
						if col > len(rowStrBuf) {
							if cap(rowStrBuf) >= col {
								old := len(rowStrBuf)
								rowStrBuf = rowStrBuf[:col]
								clear(rowStrBuf[old:])
							} else {
								next := make([]string, col, max(col, cap(rowStrBuf)*2))
								copy(next, rowStrBuf)
								rowStrBuf = next
							}
						}
						rowStrBuf[col-1] = display
						if dispSpanEnd > dispSpanStart {
							rowStrLocal = append(rowStrLocal, localStrPatch{idx: int32(col - 1), start: int32(dispSpanStart), end: int32(dispSpanEnd)})
						}
						if !hasDisplay && hasFormula {
							pending = append(pending, pendingFormula{
								r0:       r0,
								c0:       col - 1,
								formula:  formula,
								isShared: isShared,
							})
						}
					}
				}
				if len(rowCellBuf) > 0 {
					n := len(rowCellBuf)
					if len(cellSlab) < n {
						cellSlab = make([]sheetCell, max(2048, n))
					}
					rowCells := cellSlab[:n:n]
					cellSlab = cellSlab[n:]
					copy(rowCells, rowCellBuf)
					if r0 >= len(s.cells) {
						need := r0 + 1
						if cap(s.cells) >= need {
							s.cells = s.cells[:need]
						} else {
							next := make([][]sheetCell, need, max(need, len(s.cells)*2))
							copy(next, s.cells)
							s.cells = next
						}
					}
					s.cells[r0] = rowCells
					for _, lp := range rowCellLocal {
						cellPatches = append(cellPatches, cellStrPatch{r0: int32(r0), cellIdx: lp.idx, start: lp.start, end: lp.end})
					}
				}
				if len(rowStrBuf) > 0 {
					n := len(rowStrBuf)
					if len(strSlab) < n {
						strSlab = make([]string, max(2048, n))
					}
					rowStrs := strSlab[:n:n]
					strSlab = strSlab[n:]
					copy(rowStrs, rowStrBuf)
					if r0 >= len(s.Rows) {
						need := r0 + 1
						if cap(s.Rows) >= need {
							s.Rows = s.Rows[:need]
						} else {
							next := make([][]string, need, max(need, len(s.Rows)*2))
							copy(next, s.Rows)
							s.Rows = next
						}
					}
					s.Rows[r0] = rowStrs
					for _, lp := range rowStrLocal {
						rowPatches = append(rowPatches, rowStrPatch{r0: int32(r0), col0: lp.idx, start: lp.start, end: lp.end})
					}
					maxRowUsed = max(maxRowUsed, curRow)
					s.Columns = max(s.Columns, len(rowStrs))
				}
			}
		case "mergeCells":
			for {
				mk, mname, mattrs, _ := sc.next()
				if mk == xmlEOF || mk == xmlEnd {
					break
				}
				if mk != xmlStart {
					continue
				}
				if string(mname) == "mergeCell" && !mergesCapped {
					if refRaw, ok := xmlAttrRaw(mattrs, "ref", false); ok {
						colon := bytes.IndexByte(refRaw, ':')
						var startBytes, endBytes []byte
						if colon >= 0 {
							startBytes, endBytes = refRaw[:colon], refRaw[colon+1:]
						} else {
							startBytes, endBytes = refRaw, refRaw
						}
						fc, fr, ok1 := parseCellRefBytes(startBytes)
						tc, tr, ok2 := parseCellRefBytes(endBytes)
						if !ok1 || !ok2 {
							mergesCapped = true
						} else {
							if fc > tc {
								fc, tc = tc, fc
							}
							if fr > tr {
								fr, tr = tr, fr
							}
							coveredMerges += (tc - fc + 1) * (tr - fr + 1)
							if coveredMerges > 100_000 {
								mergesCapped = true
							} else {
								s.merges = append(s.merges, mergeRange{
									fromCol: fc,
									fromRow: fr,
									toCol:   tc,
									toRow:   tr,
									start:   string(startBytes),
								})
							}
						}
					}
				}
				sc.skipElement()
			}
		default:
			sc.skipElement()
		}
	}
	if sc.err != nil {
		return nil
	}
	if maxRowUsed < len(s.Rows) {
		s.Rows = s.Rows[:maxRowUsed]
	}
	if len(valArena) > 0 {
		arenaStr := bytesToOwnedString(valArena)
		for _, cp := range cellPatches {
			s.cells[cp.r0][cp.cellIdx].raw = arenaStr[cp.start:cp.end]
		}
		for _, rp := range rowPatches {
			s.Rows[rp.r0][rp.col0] = arenaStr[rp.start:rp.end]
		}
	}
	for _, pf := range pending {
		if _, covered := s.mergeStart(pf.c0+1, pf.r0+1); covered {
			continue
		}
		formula := pf.formula
		var cellName string
		if pf.isShared || formula == "" {
			cellName = string(appendCellName(cellBuf[:0], pf.c0+1, pf.r0+1))
			f, err := b.ensureExcelize()
			if err != nil {
				continue
			}
			form, err := f.GetCellFormula(name, cellName)
			if err != nil || form == "" {
				continue
			}
			formula = form
			if s.formulas == nil {
				s.formulas = make(map[cellPos]string, 4)
			}
			s.formulas[cellPos{row: pf.r0, col: pf.c0 + 1}] = formula
		}
		s.Rows[pf.r0][pf.c0] = "=" + formula
		if ctx.Err() != nil {
			continue
		}
		if res, ok := evalSimpleFormula(s, formula); ok {
			s.Rows[pf.r0][pf.c0] = res
			continue
		}
		if cellName == "" {
			cellName = string(appendCellName(cellBuf[:0], pf.c0+1, pf.r0+1))
		}
		f, err := b.ensureExcelize()
		if err != nil {
			continue
		}
		if result, err := f.CalcCellValue(name, cellName); err == nil {
			s.Rows[pf.r0][pf.c0] = result
		} else if strings.HasPrefix(result, "#") {
			s.Rows[pf.r0][pf.c0] = result
		}
	}
	return s
}

func scanSimpleRaw(sc *xmlScanner, scratch *[]byte) (data []byte, isCData bool) {
	var first []byte
	var firstIsCData bool
	multi := false
	*scratch = (*scratch)[:0]
	depth := 1
	for depth > 0 {
		kind, _, _, text := sc.next()
		switch kind {
		case xmlEOF:
			depth = 0
		case xmlStart:
			depth++
		case xmlEnd:
			depth--
		case xmlCharData, xmlCData:
			if depth != 1 || len(text) == 0 {
				continue
			}
			if first == nil && !multi {
				first = text
				firstIsCData = kind == xmlCData
			} else {
				if !multi {
					multi = true
					if firstIsCData {
						*scratch = append(*scratch, first...)
					} else {
						*scratch = xmlAppendUnescaped(*scratch, first)
					}
					first = nil
				}
				if kind == xmlCData {
					*scratch = append(*scratch, text...)
				} else {
					*scratch = xmlAppendUnescaped(*scratch, text)
				}
			}
		}
	}
	if multi {
		return *scratch, true
	}
	return first, firstIsCData
}

func scanSimpleText(sc *xmlScanner, sb *strings.Builder) string {
	var first []byte
	var firstIsCData bool
	multi := false
	sb.Reset()
	depth := 1
	for depth > 0 {
		kind, _, _, text := sc.next()
		switch kind {
		case xmlEOF:
			depth = 0
		case xmlStart:
			depth++
		case xmlEnd:
			depth--
		case xmlCharData, xmlCData:
			if depth != 1 || len(text) == 0 {
				continue
			}
			if first == nil && !multi {
				first = text
				firstIsCData = kind == xmlCData
			} else {
				if !multi {
					multi = true
					if firstIsCData {
						sb.Write(first)
					} else {
						xmlWriteUnescaped(sb, first)
					}
					first = nil
				}
				if kind == xmlCData {
					sb.Write(text)
				} else {
					xmlWriteUnescaped(sb, text)
				}
			}
		}
	}
	if multi {
		return sb.String()
	}
	if len(first) == 0 {
		return ""
	}
	if firstIsCData {
		return string(first)
	}
	return xmlUnescapeString(first)
}

func (b *workbook) formatCellDisplay(sheet string, col, row int, kind cellKind, raw string, styleID int, cellBuf *[16]byte) string {
	var nfID int
	var isCustom bool
	if styleID > 0 && styleID < len(b.styleNumFmt) {
		nfID = b.styleNumFmt[styleID]
		isCustom = b.styleHasCustom[styleID]
	}
	switch kind {
	case cellKindShared, cellKindInline:
		if raw == "" {
			return ""
		}
		if !isCustom && (nfID == 0 || nfID == 49) {
			return raw
		}
	case cellKindStr, cellKindError:
		return raw
	case cellKindBool:
		if raw == "" {
			return ""
		}
		if raw == "1" || strings.EqualFold(raw, "true") {
			return "TRUE"
		}
		return "FALSE"
	case cellKindNum:
		if raw == "" {
			return ""
		}
		if !isCustom {
			if nfID == 0 || nfID == 49 {
				return formatGeneralNumber(raw)
			}
			if nfID == 14 {
				if n, err := strconv.ParseFloat(raw, 64); err == nil && n >= 0 {
					if t, err := excelize.ExcelDateToTime(n, b.date1904()); err == nil {
						var buf [8]byte
						m := int(t.Month())
						d := t.Day()
						y := t.Year() % 100
						buf[0] = byte('0' + m/10)
						buf[1] = byte('0' + m%10)
						buf[2] = '-'
						buf[3] = byte('0' + d/10)
						buf[4] = byte('0' + d%10)
						buf[5] = '-'
						buf[6] = byte('0' + y/10)
						buf[7] = byte('0' + y%10)
						return string(buf[:])
					}
				}
			}
		}
	}
	// Fallback to excelize for custom/exotic number formats or ISO dates to guarantee exact parity.
	f, err := b.ensureExcelize()
	if err != nil {
		return raw
	}
	cell := string(appendCellName(cellBuf[:0], col, row))
	if v, err := f.GetCellValue(sheet, cell); err == nil {
		return v
	}
	return raw
}

func parseFloatBytes(b []byte) (float64, error) {
	// Fast path for non-negative integers (the overwhelming majority of Excel date serials).
	if len(b) > 0 && len(b) <= 15 {
		v := 0
		ok := true
		for i := 0; i < len(b); i++ {
			c := b[i]
			if c < '0' || c > '9' {
				ok = false
				break
			}
			v = v*10 + int(c-'0')
		}
		if ok {
			return float64(v), nil
		}
	}
	return strconv.ParseFloat(string(b), 64)
}

func isCanonicalGeneralDecimalBytes(s []byte) bool {
	n := len(s)
	if n == 0 || n > 15 {
		return false
	}
	i := 0
	if s[0] == '-' {
		i = 1
		if n == 1 || (n == 2 && s[1] == '0') {
			return false
		}
	}
	dot := -1
	digits := 0
	for ; i < n; i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits++
		} else if c == '.' && dot < 0 {
			dot = i
		} else {
			return false
		}
	}
	if digits == 0 {
		return false
	}
	start := 0
	if s[0] == '-' {
		start = 1
	}
	if s[start] == '.' || s[n-1] == '.' {
		return false
	}
	if s[start] == '0' && start+1 < n && s[start+1] != '.' {
		return false
	}
	if dot >= 0 && s[n-1] == '0' {
		return false
	}
	return true
}

// formatGeneralNumber matches excelize's getCellDefault formatting for General numbers.
func formatGeneralNumber(raw string) string {
	// Fast path: short canonical decimal/integer already matches strconv.FormatFloat(f, 'f', -1, 64).
	if isCanonicalGeneralDecimal(raw) {
		return raw
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return raw
	}
	if len(raw) > 15 && !isIntWithin15SigDigits(raw) {
		return strconv.FormatFloat(f, 'G', 15, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func isCanonicalGeneralDecimal(s string) bool {
	n := len(s)
	if n == 0 || n > 15 {
		return false
	}
	i := 0
	if s[0] == '-' {
		i = 1
		if n == 1 || (n == 2 && s[1] == '0') {
			return false
		}
	}
	dot := -1
	digits := 0
	for ; i < n; i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits++
		} else if c == '.' && dot < 0 {
			dot = i
		} else {
			return false
		}
	}
	if digits == 0 {
		return false
	}
	start := 0
	if s[0] == '-' {
		start = 1
	}
	// Reject leading zeros like "00" or "01", and leading/trailing dot or trailing fractional zero.
	if s[start] == '.' || s[n-1] == '.' {
		return false
	}
	if s[start] == '0' && start+1 < n && s[start+1] != '.' {
		return false
	}
	if dot >= 0 && s[n-1] == '0' {
		return false
	}
	return true
}

func isIntWithin15SigDigits(s string) bool {
	if strings.ContainsAny(s, ".Ee") {
		return false
	}
	s = strings.TrimLeft(s, "+-0")
	return len(strings.TrimRight(s, "0")) <= 15
}

// evalSimpleFormula fast-evaluates same-sheet SUM/AVERAGE/MIN/MAX/COUNT over a single
// rectangular range when every referenced cell is a plain non-formula cell, avoiding
// excelize's full worksheet DOM decode during load.
func evalSimpleFormula(s *Sheet, formula string) (string, bool) {
	open := strings.IndexByte(formula, '(')
	if open <= 0 || formula[len(formula)-1] != ')' {
		return "", false
	}
	fn := formula[:open]
	arg := formula[open+1 : len(formula)-1]
	if strings.ContainsAny(arg, ",!$") {
		return "", false
	}
	colon := strings.IndexByte(arg, ':')
	if colon <= 0 {
		return "", false
	}
	fc, fr, ok1 := parseCellRefString(arg[:colon])
	tc, tr, ok2 := parseCellRefString(arg[colon+1:])
	if !ok1 || !ok2 {
		return "", false
	}
	if fc > tc {
		fc, tc = tc, fc
	}
	if fr > tr {
		fr, tr = tr, fr
	}
	var isSum, isAvg, isMin, isMax, isCount bool
	switch {
	case strings.EqualFold(fn, "SUM"):
		isSum = true
	case strings.EqualFold(fn, "AVERAGE"):
		isAvg = true
	case strings.EqualFold(fn, "MIN"):
		isMin = true
	case strings.EqualFold(fn, "MAX"):
		isMax = true
	case strings.EqualFold(fn, "COUNT"):
		isCount = true
	default:
		return "", false
	}
	var sum, minV, maxV float64
	count := 0
	maxRow := min(tr, len(s.cells))
	for r := fr; r <= maxRow; r++ {
		row := s.cells[r-1]
		if len(row) == 0 {
			continue
		}
		idx, _ := slices.BinarySearchFunc(row, fc, func(c sheetCell, target int) int { return int(c.col) - target })
		for ; idx < len(row) && int(row[idx].col) <= tc; idx++ {
			c := row[idx]
			if c.hasFormula() || c.kind == cellKindError {
				return "", false
			}
			if c.kind != cellKindNum || c.raw == "" {
				continue
			}
			v, err := strconv.ParseFloat(c.raw, 64)
			if err != nil {
				return "", false
			}
			if count == 0 {
				minV, maxV = v, v
			} else {
				if v < minV {
					minV = v
				}
				if v > maxV {
					maxV = v
				}
			}
			sum += v
			count++
		}
	}
	var out float64
	switch {
	case isSum:
		out = sum
	case isCount:
		out = float64(count)
	case isAvg:
		if count == 0 {
			return "", false
		}
		out = sum / float64(count)
	case isMin:
		out = minV
	case isMax:
		out = maxV
	}
	return strconv.FormatFloat(out, 'f', -1, 64), true
}

func (s *Sheet) findCell(r0, col int) *sheetCell {
	if r0 < 0 || r0 >= len(s.cells) {
		return nil
	}
	row := s.cells[r0]
	if col > 0 && col <= len(row) && int(row[col-1].col) == col {
		return &row[col-1]
	}
	idx, ok := slices.BinarySearchFunc(row, col, func(c sheetCell, target int) int { return int(c.col) - target })
	if !ok {
		return nil
	}
	return &row[idx]
}

func (s *Sheet) cellStyleID(r0, col int) int {
	if c := s.findCell(r0, col); c != nil && c.style != 0 {
		return int(c.style)
	}
	if s.rowStyles != nil {
		if st := s.rowStyles[r0+1]; st != 0 {
			return st
		}
	}
	for _, cr := range s.colStyles {
		if col >= cr.minCol && col <= cr.maxCol {
			return cr.style
		}
	}
	return 0
}

// mergeStart returns the top-left cell axis of the merge covering (col, row) (1-indexed), or "" if not merged.
func (s *Sheet) mergeStart(col, row int) (start string, isCoveredNonOrigin bool) {
	for _, m := range s.merges {
		if col >= m.fromCol && col <= m.toCol && row >= m.fromRow && row <= m.toRow {
			return m.start, col != m.fromCol || row != m.fromRow
		}
	}
	return "", false
}

// appendCellName appends the Excel cell name (e.g. "AB12") for 1-indexed (col, row) to dst.
func appendCellName(dst []byte, col, row int) []byte {
	var letters [8]byte
	i := len(letters)
	for col > 0 {
		col--
		i--
		letters[i] = byte('A' + col%26)
		col /= 26
	}
	dst = append(dst, letters[i:]...)
	return strconv.AppendInt(dst, int64(row), 10)
}

// CellKey is the key of a cell in Edits; row and column count from 0. The cells of a merged one share its key.
func (s *Sheet) CellKey(row, column int) string {
	if row < 0 || column < 0 || column >= excelize.MaxColumns || row >= excelize.TotalRows {
		return ""
	}
	if row < 256 && column < 64 {
		if row < len(s.keyCache) && column < len(s.keyCache[row]) {
			if k := s.keyCache[row][column]; k != "" {
				return k
			}
		}
	}
	var key string
	if start, _ := s.mergeStart(column+1, row+1); start != "" {
		key = s.prefix + start
	} else {
		var buf [64]byte
		out := append(buf[:0], s.prefix...)
		out = appendCellName(out, column+1, row+1)
		key = string(out)
	}
	if row < 256 && column < 64 {
		if row >= len(s.keyCache) {
			next := make([][]string, row+1)
			copy(next, s.keyCache)
			s.keyCache = next
		}
		if column >= len(s.keyCache[row]) {
			next := make([]string, max(column+1, 16))
			copy(next, s.keyCache[row])
			s.keyCache[row] = next
		}
		s.keyCache[row][column] = key
	}
	return key
}

// defaultWidth is the width of a column whose own width cannot be read.
const (
	defaultWidth         = 75
	excelDefaultColWidth = 9.140625
)

// Width is the width of a column in points. A character gets a little more room than in Excel, because the app's font is wider than Calibri and a cut number misleads.
func (s *Sheet) Width(column int) float64 {
	if s.Err != nil || column < 0 {
		return defaultWidth
	}
	if w, ok := s.widths[column]; ok {
		return w
	}
	if s.hasCells {
		if column >= excelize.MaxColumns {
			return defaultWidth
		}
		colNum := column + 1
		var chars float64
		for _, cr := range s.colWidths {
			if cr.minCol <= colNum && colNum <= cr.maxCol {
				chars = cr.width
			}
		}
		if chars == 0 {
			chars = s.defaultChars
		}
		return min(max(chars*8+8, 24), 480)
	}
	name, err := excelize.ColumnNumberToName(column + 1)
	if err != nil {
		return defaultWidth
	}
	chars, err := s.book.file.GetColWidth(s.Name, name)
	w := float64(defaultWidth)
	if err == nil {
		w = min(max(chars*8+8, 24), 480)
	}
	if s.widths == nil {
		s.widths = make(map[int]float64, 16)
	}
	s.widths[column] = w
	return w
}

// Look returns the formatting of a cell.
func (s *Sheet) Look(row, column int) Look {
	if s.Err != nil || row < 0 || column < 0 {
		return Look{}
	}
	if s.hasCells {
		id := s.cellStyleID(row, column+1)
		if id == 0 {
			return s.book.readStyle(0)
		}
		return s.book.readStyle(id)
	}
	pos := cellPos{row: row, col: column}
	if l, ok := s.cellLooks[pos]; ok {
		return l
	}
	cell, err := excelize.CoordinatesToCellName(column+1, row+1)
	if err != nil {
		return Look{}
	}
	id, err := s.book.file.GetCellStyle(s.Name, cell)
	if err != nil {
		return Look{}
	}
	look := s.book.readStyle(id)
	if s.cellLooks == nil {
		s.cellLooks = make(map[cellPos]Look, 64)
	}
	s.cellLooks[pos] = look
	return look
}

// ColumnName is the letters of a column that counts from 0.
func ColumnName(column int) string {
	name, _ := excelize.ColumnNumberToName(column + 1)
	return name
}

func splitKey(key string) (sheet, cell string) {
	if i := strings.LastIndexByte(key, '!'); i >= 0 {
		return key[:i], key[i+1:]
	}
	return "", key
}

func (b *workbook) sheet(ctx context.Context, name string) *Sheet {
	s := &Sheet{Name: name, book: b, prefix: name + "!"}
	if s.Rows, s.Err = b.file.GetRows(name); s.Err != nil {
		return s
	}
	if merged, err := b.file.GetMergeCells(name, true); err == nil && len(merged) > 0 {
		s.merges = make([]mergeRange, 0, len(merged))
		covered := 0
		for _, m := range merged {
			fromColumn, fromRow, err1 := excelize.CellNameToCoordinates(m.GetStartAxis())
			toColumn, toRow, err2 := excelize.CellNameToCoordinates(m.GetEndAxis())
			// A whole merged row or column would list a million cells: cells past the limit edit through to the merged one all the same.
			if covered += (toColumn - fromColumn + 1) * (toRow - fromRow + 1); err1 != nil || err2 != nil || covered > 100_000 {
				break
			}
			s.merges = append(s.merges, mergeRange{
				fromCol: fromColumn,
				fromRow: fromRow,
				toCol:   toColumn,
				toRow:   toRow,
				start:   m.GetStartAxis(),
			})
		}
	}
	var cellBuf [16]byte
	for r, row := range s.Rows {
		s.Columns = max(s.Columns, len(row))
		for c, text := range row {
			if text != "" {
				continue
			}
			// A cell without a text may hold a formula whose result the file lacks, as files written by programs other than Excel do.
			if _, covered := s.mergeStart(c+1, r+1); covered {
				continue
			}
			cell := string(appendCellName(cellBuf[:0], c+1, r+1))
			formula, err := b.file.GetCellFormula(name, cell)
			if err != nil || formula == "" {
				continue
			}
			row[c] = "=" + formula
			if ctx.Err() != nil {
				continue
			}
			if result, err := b.file.CalcCellValue(name, cell); err == nil {
				row[c] = result
			} else if strings.HasPrefix(result, "#") {
				row[c] = result
			}
		}
	}
	return s
}

// readStyle keeps the look of style id, and whether its numbers are dates.
func (b *workbook) readStyle(id int) Look {
	if id >= 0 && id < len(b.looksLoaded) && b.looksLoaded[id] {
		return b.looksSlice[id]
	}
	if b.looks != nil {
		if look, ok := b.looks[id]; ok {
			return look
		}
	}
	if b.looks == nil {
		b.looks = map[int]Look{}
		b.dates = map[int]bool{}
		b.textFmt = map[int]bool{}
	}
	b.looks[id] = Look{}
	f, err := b.ensureExcelize()
	if err != nil {
		return Look{}
	}
	style, err := f.GetStyle(id)
	if err != nil || style == nil {
		return Look{}
	}
	var look Look
	if style.Font != nil {
		look.Bold, look.Italic, look.Color = style.Font.Bold, style.Font.Italic, solid(style.Font.Color)
	}
	if style.Fill.Type == "pattern" && style.Fill.Pattern == 1 && len(style.Fill.Color) > 0 {
		look.Fill = solid(style.Fill.Color[0])
	}
	if style.Alignment != nil {
		switch style.Alignment.Horizontal {
		case "center", "centerContinuous":
			look.Align = "center"
		case "right":
			look.Align = "right"
		}
	}
	isDated := dated(style)
	isText := style.NumFmt == 49
	b.looks[id] = look
	b.dates[id] = isDated
	b.textFmt[id] = isText
	if id >= 0 && id < len(b.looksLoaded) {
		b.looksSlice[id] = look
		b.datesSlice[id] = isDated
		b.textFmtSlice[id] = isText
		b.looksLoaded[id] = true
	}
	return look
}

func (b *workbook) isDateStyle(id int) bool {
	if id >= 0 && id < len(b.looksLoaded) && b.looksLoaded[id] {
		return b.datesSlice[id]
	}
	b.readStyle(id)
	if id >= 0 && id < len(b.looksLoaded) && b.looksLoaded[id] {
		return b.datesSlice[id]
	}
	return b.dates[id]
}

func (b *workbook) isTextStyle(id int) bool {
	if id >= 0 && id < len(b.looksLoaded) && b.looksLoaded[id] {
		return b.textFmtSlice[id]
	}
	b.readStyle(id)
	if id >= 0 && id < len(b.looksLoaded) && b.looksLoaded[id] {
		return b.textFmtSlice[id]
	}
	return b.textFmt[id]
}

// solid returns a color of a style as RRGGBB.
func solid(color string) string {
	color = strings.TrimPrefix(color, "#")
	if len(color) == 8 {
		color = color[2:]
	}
	return rgb(color)
}

// dated reports whether style shows a number as a date.
func dated(style *excelize.Style) bool {
	if style.CustomNumFmt == nil {
		return style.NumFmt >= 14 && style.NumFmt <= 17 || style.NumFmt == 22 || style.NumFmt >= 27 && style.NumFmt <= 31 || style.NumFmt >= 50 && style.NumFmt <= 58
	}
	parser := nfp.NumberFormatParser()
	for _, section := range parser.Parse(*style.CustomNumFmt) {
		for _, item := range section.Items {
			if item.TType == nfp.TokenTypeDateTimes && strings.ContainsAny(strings.ToLower(item.TValue), "yd") {
				return true
			}
		}
	}
	return false
}

// Layouts of a date as a cell's editor shows and takes it.
const (
	dateLayout     = "2006-01-02"
	dateTimeLayout = "2006-01-02 15:04:05"
)

// input returns what to type into the cell of key to get what it holds.
func (b *workbook) input(key string) string {
	sheet, cell := splitKey(key)
	if s := b.sheetsByName[sheet]; s != nil && s.hasCells {
		col, row, ok := parseCellRefString(cell)
		if !ok {
			return ""
		}
		c := s.findCell(row-1, col)
		if c == nil {
			return ""
		}
		if c.hasFormula() {
			pos := cellPos{row: row - 1, col: col}
			f := s.formulas[pos]
			if c.isSharedFormula() || f == "" {
				if ef, err := b.ensureExcelize(); err == nil {
					if resolved, err := ef.GetCellFormula(sheet, cell); err == nil && resolved != "" {
						f = resolved
						if s.formulas == nil {
							s.formulas = make(map[cellPos]string, 4)
						}
						s.formulas[pos] = resolved
						c.flags &^= cellFlagSharedFormula
					}
				}
			}
			if f != "" {
				return "=" + f
			}
		}
		if c.raw == "" {
			return ""
		}
		switch c.kind {
		case cellKindBool:
			if c.raw == "1" || strings.EqualFold(c.raw, "true") {
				return "TRUE"
			}
			return "FALSE"
		case cellKindShared, cellKindInline:
			styleID := s.cellStyleID(row-1, col)
			if !b.isPlainText(styleID, c.raw) || strings.HasPrefix(c.raw, "=") || strings.HasPrefix(c.raw, "'") {
				return "'" + c.raw
			}
			return c.raw
		}
		if n, err := strconv.ParseFloat(c.raw, 64); err == nil {
			styleID := s.cellStyleID(row-1, col)
			if b.isDateStyle(styleID) {
				if t, err := excelize.ExcelDateToTime(n, b.date1904()); err == nil {
					if t = t.Round(time.Second); n == math.Trunc(n) {
						return formatISODate(t)
					}
					return t.Format(dateTimeLayout)
				}
			}
		}
		return c.raw
	}
	ef, err := b.ensureExcelize()
	if err != nil {
		return ""
	}
	if formula, err := ef.GetCellFormula(sheet, cell); err == nil && formula != "" {
		return "=" + formula
	}
	raw, err := ef.GetCellValue(sheet, cell, excelize.Options{RawCellValue: true})
	if err != nil || raw == "" {
		return ""
	}
	kind, _ := ef.GetCellType(sheet, cell)
	switch kind {
	case excelize.CellTypeBool:
		if raw == "1" || strings.EqualFold(raw, "true") {
			return "TRUE"
		}
		return "FALSE"
	case excelize.CellTypeInlineString, excelize.CellTypeSharedString:
		// A text that would be read as something else is typed as Excel has it, with an apostrophe before it.
		if _, isText := b.value(sheet, cell, raw).(string); !isText || strings.HasPrefix(raw, "=") || strings.HasPrefix(raw, "'") {
			return "'" + raw
		}
		return raw
	}
	if n, err := strconv.ParseFloat(raw, 64); err == nil {
		id, _ := ef.GetCellStyle(sheet, cell)
		if b.isDateStyle(id) {
			if t, err := excelize.ExcelDateToTime(n, b.date1904()); err == nil {
				if t = t.Round(time.Second); n == math.Trunc(n) {
					return t.Format(dateLayout)
				}
				return t.Format(dateTimeLayout)
			}
		}
	}
	return raw
}

func (b *workbook) date1904() bool {
	if !b.date1904Known {
		if f, err := b.ensureExcelize(); err == nil {
			props, err := f.GetWorkbookProps()
			b.isDate1904 = err == nil && props.Date1904 != nil && *props.Date1904
		}
		b.date1904Known = true
	}
	return b.isDate1904
}

var dateLayouts = [...]string{dateLayout, dateTimeLayout, "2006-01-02 15:04"}

// value reads what was typed into a cell as Excel does: a number, a percentage, TRUE or FALSE, a date as 2026-01-31, else text. Numbers that would lose digits, such as 007 or a card number, stay text.
func (b *workbook) value(sheet, cell, text string) any {
	if id, err := b.file.GetCellStyle(sheet, cell); err == nil {
		return b.valueWithStyle(id, text)
	}
	return parseCellValue(text)
}

func formatISODate(t time.Time) string {
	y := t.Year()
	if y < 0 || y > 9999 {
		return t.Format(dateLayout)
	}
	m := int(t.Month())
	d := t.Day()
	var buf [10]byte
	buf[0] = byte('0' + y/1000)
	buf[1] = byte('0' + (y/100)%10)
	buf[2] = byte('0' + (y/10)%10)
	buf[3] = byte('0' + y%10)
	buf[4] = '-'
	buf[5] = byte('0' + m/10)
	buf[6] = byte('0' + m%10)
	buf[7] = '-'
	buf[8] = byte('0' + d/10)
	buf[9] = byte('0' + d%10)
	return string(buf[:])
}

func (b *workbook) isPlainText(styleID int, text string) bool {
	if b.isTextStyle(styleID) {
		return true
	}
	switch text {
	case "TRUE", "true", "FALSE", "false":
		return false
	}
	if len(text) >= 10 && text[4] == '-' && text[7] == '-' {
		for _, layout := range dateLayouts {
			if len(text) == len(layout) {
				if t, err := time.Parse(layout, text); err == nil && t.Year() >= 1900 {
					return false
				}
			}
		}
	}
	digits, percent := strings.CutSuffix(text, "%")
	if digits == "" {
		return true
	}
	unsigned := digits
	if unsigned[0] == '+' || unsigned[0] == '-' {
		unsigned = unsigned[1:]
	}
	if unsigned == "" || unsigned[0] == '+' || unsigned[0] == '-' {
		return true
	}
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		if !((c >= '0' && c <= '9') || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
			return true
		}
	}
	if len(unsigned) > 1 && unsigned[0] == '0' && unsigned[1] != '.' {
		return true
	}
	if significantDigits(unsigned) > 15 {
		return true
	}
	if _, err := strconv.ParseFloat(digits, 64); err != nil {
		return true
	}
	if percent {
		if _, err := strconv.ParseFloat(digits+"e-2", 64); err != nil {
			return true
		}
	}
	return false
}

func (b *workbook) valueWithStyle(styleID int, text string) any {
	if b.isTextStyle(styleID) {
		return text
	}
	return parseCellValue(text)
}

func parseCellValue(text string) any {
	switch text {
	case "TRUE", "true":
		return true
	case "FALSE", "false":
		return false
	}
	if len(text) >= 10 && text[4] == '-' && text[7] == '-' {
		for _, layout := range dateLayouts {
			if len(text) == len(layout) {
				if t, err := time.Parse(layout, text); err == nil && t.Year() >= 1900 {
					return t
				}
			}
		}
	}
	digits, percent := strings.CutSuffix(text, "%")
	if digits == "" {
		return text
	}
	unsigned := digits
	if unsigned[0] == '+' || unsigned[0] == '-' {
		unsigned = unsigned[1:]
	}
	if unsigned == "" || unsigned[0] == '+' || unsigned[0] == '-' {
		return text
	}
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		if !((c >= '0' && c <= '9') || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
			return text
		}
	}
	if len(unsigned) > 1 && unsigned[0] == '0' && unsigned[1] != '.' {
		return text
	}
	// Count significant digits (after stripping one '.', leading and trailing '0's) without allocating.
	if significantDigits(unsigned) > 15 {
		return text
	}
	n, err := strconv.ParseFloat(digits, 64)
	if err != nil {
		return text
	}
	if percent {
		// Parsed again rather than divided, which would make 7% 0.07000000000000001.
		if n, err = strconv.ParseFloat(digits+"e-2", 64); err != nil {
			return text
		}
	}
	return n
}

func significantDigits(unsigned string) int {
	// Matches len(strings.Trim(strings.Replace(unsigned, ".", "", 1), "0")) without allocating.
	start, end := 0, len(unsigned)
	dotSkipped := false
	for start < end {
		c := unsigned[start]
		if c == '0' {
			start++
		} else if c == '.' && !dotSkipped {
			dotSkipped = true
			start++
		} else {
			break
		}
	}
	for end > start {
		c := unsigned[end-1]
		if c == '0' {
			end--
		} else if c == '.' && !dotSkipped {
			dotSkipped = true
			end--
		} else {
			break
		}
	}
	count := end - start
	if !dotSkipped && strings.IndexByte(unsigned[start:end], '.') >= 0 {
		count--
	}
	return count
}

// apply types the edits into their cells.
func (b *workbook) apply(edits Edits) error {
	if len(edits) == 0 {
		return nil
	}
	// excelize empties every other cell of a shared formula when the cell that defines it changes, so the formulas of a sheet are kept to put those back.
	formulas := map[string]map[string]string{}
	for key := range edits {
		sheet, cell := splitKey(key)
		if formulas[sheet] != nil {
			continue
		}
		if f, err := b.file.GetCellFormula(sheet, cell); err == nil && f != "" {
			formulas[sheet] = b.formulas(sheet)
		}
	}
	for key, text := range edits {
		sheet, cell := splitKey(key)
		if err := b.set(sheet, cell, clean(text)); err != nil {
			return err
		}
	}
	for sheet, before := range formulas {
		for cell, formula := range before {
			if _, edited := edits[sheet+"!"+cell]; edited {
				continue
			}
			if now, err := b.file.GetCellFormula(sheet, cell); err != nil || now != "" {
				continue
			}
			if err := b.file.SetCellFormula(sheet, cell, formula); err != nil {
				return err
			}
		}
	}
	return b.forgetResults()
}

func (b *workbook) set(sheet, cell, text string) error {
	switch {
	case text == "":
		return b.file.SetCellValue(sheet, cell, nil)
	case len(text) > 1 && text[0] == '=':
		return b.file.SetCellFormula(sheet, cell, text[1:])
	case text[0] == '\'':
		return b.file.SetCellStr(sheet, cell, text[1:])
	}
	return b.file.SetCellValue(sheet, cell, b.value(sheet, cell, text))
}

// formulas returns every formula of a sheet by cell.
func (b *workbook) formulas(sheet string) map[string]string {
	out := map[string]string{}
	rows, err := b.file.GetRows(sheet, excelize.Options{RawCellValue: true})
	if err != nil {
		return out
	}
	var cellBuf [16]byte
	for r, row := range rows {
		for c := range row {
			cell := string(appendCellName(cellBuf[:0], c+1, r+1))
			if f, err := b.file.GetCellFormula(sheet, cell); err == nil && f != "" {
				out[cell] = f
			}
		}
	}
	return out
}

// forgetResults drops the results of formulas saved in the file, which an edit may have made wrong, and has the program that opens the file next work them out. The workbook's other calculation settings stay.
func (b *workbook) forgetResults() error {
	props, err := b.file.GetCalcProps()
	if err != nil {
		return err
	}
	if err := b.file.UpdateLinkedValue(); err != nil {
		return err
	}
	full := true
	props.FullCalcOnLoad = &full
	return b.file.SetCalcProps(&props)
}

func (b *workbook) bytes() ([]byte, error) {
	f, err := b.ensureExcelize()
	if err != nil {
		return nil, err
	}
	out, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

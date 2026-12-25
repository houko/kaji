package office

import (
	"bytes"
	"context"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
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

	book       *workbook
	prefix     string // Name + "!"
	merges     []mergeRange
	widths     map[int]float64
	cellLooks  map[cellPos]Look
	keyCache     [][]string
	hasCells     bool
	cells        [][]sheetCell // indexed by 0-based row, sorted by 1-based col
	rowStyles    map[int]int   // 1-based row -> style ID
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

type sheetCell struct {
	col             int // 1-based
	style           int
	kind            cellKind
	hasFormula      bool
	isSharedFormula bool
	raw             string
	formula         string
}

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
	file           *excelize.File
	looks          map[int]Look
	dates          map[int]bool
	textFmt        map[int]bool
	date1904Known  bool
	isDate1904     bool
	sstLoaded      bool
	sst            []string
	styleNumFmt    []int
	styleHasCustom []bool
	sheetsByName   map[string]*Sheet
}

func (d *Document) loadWorkbook(data []byte, edits Edits) error {
	// Equal limits keep excelize from unpacking large sheets into temporary files, which a browser does not have.
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxUnpacked, UnzipXMLSizeLimit: maxUnpacked})
	if err != nil {
		return err
	}
	b := &workbook{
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
	raw, ok := b.file.Pkg.Load("xl/sharedStrings.xml")
	if !ok {
		return
	}
	data, ok := raw.([]byte)
	if !ok {
		return
	}
	sc := newXMLScanner(data)
	var sb strings.Builder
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
				b.sst = make([]string, 0, uc)
			} else if cnt, ok := xmlAttrInt(attrs, "count"); ok && cnt > 0 && cnt < 1<<20 {
				b.sst = make([]string, 0, cnt)
			}
		case "si":
			b.sst = append(b.sst, scanSharedStringItem(&sc, &sb))
		}
	}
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
	var vScratch []byte
	var pending []pendingFormula
	var cellBuf [16]byte
	var rowCellBuf []sheetCell
	var rowStrBuf []string
	var cellSlab []sheetCell
	var strSlab []string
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
					if refRaw, ok := xmlAttrRaw(cattrs, "r", false); ok && len(refRaw) > 0 {
						if cNum, _, ok := parseCellRefBytes(refRaw); ok {
							col = cNum
							curCol = cNum
						}
					}
					styleID, _ := xmlAttrInt(cattrs, "s")
					ckind := cellKindNum
					if tRaw, ok := xmlAttrRaw(cattrs, "t", false); ok && len(tRaw) > 0 {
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
							rawVal = scanSharedStringItem(&sc, &sb)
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
						// rawVal already populated by <is>
					default:
						if len(vBytes) > 0 {
							if vIsCData || bytes.IndexByte(vBytes, '&') < 0 {
								rawVal = string(vBytes)
							} else {
								rawVal = xmlUnescapeString(vBytes)
							}
						}
					}

					if rawVal != "" || hasFormula || styleID != 0 {
						rowCellBuf = append(rowCellBuf, sheetCell{
							col:             col,
							style:           styleID,
							kind:            ckind,
							hasFormula:      hasFormula,
							isSharedFormula: isShared,
							raw:             rawVal,
							formula:         formula,
						})
					}

					display := b.formatCellDisplay(name, col, curRow, ckind, rawVal, styleID, &cellBuf)
					if display != "" || hasFormula {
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
						if display == "" && hasFormula {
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
						cellSlab = make([]sheetCell, max(512, n))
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
				}
				if len(rowStrBuf) > 0 {
					n := len(rowStrBuf)
					if len(strSlab) < n {
						strSlab = make([]string, max(512, n))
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
	for _, pf := range pending {
		if _, covered := s.mergeStart(pf.c0+1, pf.r0+1); covered {
			continue
		}
		formula := pf.formula
		var cellName string
		if pf.isShared || formula == "" {
			cellName = string(appendCellName(cellBuf[:0], pf.c0+1, pf.r0+1))
			f, err := b.file.GetCellFormula(name, cellName)
			if err != nil || f == "" {
				continue
			}
			formula = f
			if c := s.findCell(pf.r0, pf.c0+1); c != nil {
				c.formula = formula
			}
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
		if result, err := b.file.CalcCellValue(name, cellName); err == nil {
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
	cell := string(appendCellName(cellBuf[:0], col, row))
	if v, err := b.file.GetCellValue(sheet, cell); err == nil {
		return v
	}
	return raw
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
		idx, _ := slices.BinarySearchFunc(row, fc, func(c sheetCell, target int) int { return c.col - target })
		for ; idx < len(row) && row[idx].col <= tc; idx++ {
			c := row[idx]
			if c.hasFormula || c.kind == cellKindError {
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
	idx, ok := slices.BinarySearchFunc(row, col, func(c sheetCell, target int) int { return c.col - target })
	if !ok {
		return nil
	}
	return &row[idx]
}

func (s *Sheet) cellStyleID(r0, col int) int {
	if c := s.findCell(r0, col); c != nil && c.style != 0 {
		return c.style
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
	if look, ok := b.looks[id]; ok {
		return look
	}
	b.looks[id] = Look{}
	style, err := b.file.GetStyle(id)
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
	b.looks[id] = look
	b.dates[id] = dated(style)
	b.textFmt[id] = style.NumFmt == 49
	return look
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
		if c.hasFormula {
			f := c.formula
			if c.isSharedFormula || f == "" {
				if resolved, err := b.file.GetCellFormula(sheet, cell); err == nil && resolved != "" {
					f = resolved
					c.formula = resolved
					c.isSharedFormula = false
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
			b.readStyle(styleID)
			if b.dates[styleID] {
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
	if formula, err := b.file.GetCellFormula(sheet, cell); err == nil && formula != "" {
		return "=" + formula
	}
	raw, err := b.file.GetCellValue(sheet, cell, excelize.Options{RawCellValue: true})
	if err != nil || raw == "" {
		return ""
	}
	kind, _ := b.file.GetCellType(sheet, cell)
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
		id, _ := b.file.GetCellStyle(sheet, cell)
		b.readStyle(id)
		if b.dates[id] {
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
		props, err := b.file.GetWorkbookProps()
		b.isDate1904 = err == nil && props.Date1904 != nil && *props.Date1904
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
	b.readStyle(styleID)
	if b.textFmt[styleID] {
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
	b.readStyle(styleID)
	if b.textFmt[styleID] {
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
	out, err := b.file.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

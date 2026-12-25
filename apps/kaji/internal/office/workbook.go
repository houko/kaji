package office

import (
	"bytes"
	"context"
	"math"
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

	book      *workbook
	prefix    string // Name + "!"
	merges    []mergeRange
	widths    map[int]float64
	cellLooks map[cellPos]Look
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
	file          *excelize.File
	looks         map[int]Look
	dates         map[int]bool
	textFmt       map[int]bool
	date1904Known bool
	isDate1904    bool
}

func (d *Document) loadWorkbook(data []byte, edits Edits) error {
	// Equal limits keep excelize from unpacking large sheets into temporary files, which a browser does not have.
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: maxUnpacked, UnzipXMLSizeLimit: maxUnpacked})
	if err != nil {
		return err
	}
	b := &workbook{file: f, looks: map[int]Look{}, dates: map[int]bool{}, textFmt: map[int]bool{}}
	d.book = b
	if err := b.apply(edits); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), calculationTime)
	defer cancel()
	for _, name := range f.GetSheetList() {
		if visible, err := f.GetSheetVisible(name); err == nil && !visible {
			continue
		}
		d.Sheets = append(d.Sheets, b.sheet(ctx, name))
	}
	return nil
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
	if start, _ := s.mergeStart(column+1, row+1); start != "" {
		return s.prefix + start
	}
	var buf [64]byte
	out := append(buf[:0], s.prefix...)
	out = appendCellName(out, column+1, row+1)
	return string(out)
}

// defaultWidth is the width of a column whose own width cannot be read.
const defaultWidth = 75

// Width is the width of a column in points. A character gets a little more room than in Excel, because the app's font is wider than Calibri and a cut number misleads.
func (s *Sheet) Width(column int) float64 {
	if s.Err != nil || column < 0 {
		return defaultWidth
	}
	if w, ok := s.widths[column]; ok {
		return w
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
		b.readStyle(id)
		if b.textFmt[id] {
			return text
		}
	}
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

// Package delimited reads CSV and TSV text as the table it holds.
package delimited

import (
	"sort"
	"strings"
)

// Table is the content of a CSV or TSV file. Its records can differ in length.
type Table struct {
	// Header is the first record.
	Header []string
	// Rows are the records after it.
	Rows [][]string
	// Columns is the number of fields of the longest record.
	Columns int

	text  string
	comma byte
	// starts holds where the reader stood in text before each record, the header first.
	starts []int
	// startLines holds the 1-indexed line number corresponding to each starts[i].
	startLines []int
	// totalLines is 1 + the number of '\n' bytes in text.
	totalLines int
}

// Cell returns the text at row and column, empty past the end of a short record.
func (t *Table) Cell(row, column int) string {
	if row < 0 || row >= len(t.Rows) || column < 0 || column >= len(t.Rows[row]) {
		return ""
	}
	return t.Rows[row][column]
}

type unescapePatch struct {
	row, col int
	off, len int
}

// Parse reads text, whose fields are separated by tabs when tabs is set and by the separator that fits best otherwise. It takes what it can from a text that breaks the rules of the format.
func Parse(text string, tabs bool) *Table {
	clean := strings.TrimPrefix(text, "\ufeff")
	comma := byte('\t')
	if !tabs {
		comma = separator(clean)
	}
	t := &Table{
		text:  clean,
		comma: comma,
	}
	if len(clean) == 0 {
		t.totalLines = 1
		return t
	}

	nlCount := strings.Count(clean, "\n")
	t.totalLines = nlCount + 1
	estRows := max(nlCount, 1)

	t.starts = make([]int, 0, estRows+1)
	t.startLines = make([]int, 0, estRows+1)

	var (
		cells   []string
		arena   []byte
		patches []unescapePatch
		pos     = 0
		lineNum = 1
	)

	// Stack-backed scratch holds the current record's fields before copying into a slab when needed.
	var rowStack [32]string
	rowBuf := rowStack[:0]

	for pos < len(clean) {
		recStart := pos
		recStartLine := lineNum

		// Skip empty lines, matching encoding/csv's readRecord.
		var line string
		var hasLF, eof bool
		for {
			line, pos, hasLF, eof = nextLine(clean, pos)
			if eof {
				break
			}
			lineNum++
			if len(line) == 0 {
				continue
			}
			break
		}
		if eof {
			break
		}

		// Determine destination slice for this record's fields.
		rowIdx := -1
		if t.Header != nil {
			rowIdx = len(t.Rows)
		}

		// Parse fields of this record directly into the active cell slab when possible.
		var record []string
		if cells != nil && cap(cells)-len(cells) >= max(t.Columns, 1) {
			slabStart := len(cells)
			cells, arena, patches, pos, lineNum = parseRecordFields(
				clean, pos, line, hasLF, lineNum, comma, rowIdx, cells, arena, patches,
			)
			record = cells[slabStart:len(cells):len(cells)]
		} else {
			rowBuf = rowBuf[:0]
			rowBuf, arena, patches, pos, lineNum = parseRecordFields(
				clean, pos, line, hasLF, lineNum, comma, rowIdx, rowBuf, arena, patches,
			)
			n := len(rowBuf)
			if t.Header == nil {
				// First record: now we know column count, allocate main cell slab and Rows.
				estCells := max((estRows+1)*max(n, 1), n)
				cells = make([]string, n, estCells)
				copy(cells, rowBuf)
				record = cells[:n:n]
				t.Rows = make([][]string, 0, estRows)
			} else {
				// Current slab didn't have enough room; allocate a fresh chunked slab.
				slabCap := max(len(cells)/2, max(n*64, 256))
				cells = make([]string, n, slabCap)
				copy(cells, rowBuf)
				record = cells[:n:n]
			}
		}

		t.starts = append(t.starts, recStart)
		t.startLines = append(t.startLines, recStartLine)
		if len(record) > t.Columns {
			t.Columns = len(record)
		}
		if t.Header == nil {
			t.Header = record
		} else {
			t.Rows = append(t.Rows, record)
		}
	}

	if len(t.starts) == 0 {
		t.starts = nil
		t.startLines = nil
	}
	if len(patches) > 0 {
		escaped := string(arena)
		for _, p := range patches {
			s := escaped[p.off : p.off+p.len]
			if p.row < 0 {
				t.Header[p.col] = s
			} else {
				t.Rows[p.row][p.col] = s
			}
		}
	}
	return t
}

// nextLine reads one line from text starting at pos, matching encoding/csv's readLine normalization:
// strips trailing \r\n (returning hasLF=true) or \n (hasLF=true), and drops a single trailing \r at EOF (hasLF=false).
func nextLine(text string, pos int) (line string, nextPos int, hasLF bool, eof bool) {
	if pos >= len(text) {
		return "", pos, false, true
	}
	if nl := strings.IndexByte(text[pos:], '\n'); nl >= 0 {
		end := pos + nl
		if end > pos && text[end-1] == '\r' {
			end--
		}
		return text[pos:end], pos + nl + 1, true, false
	}
	line = text[pos:]
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	return line, len(text), false, false
}

// parseRecordFields appends all fields of the current record into dst, matching encoding/csv with LazyQuotes=true and FieldsPerRecord=-1.
func parseRecordFields(
	text string, pos int, line string, hasLF bool, lineNum int, comma byte,
	rowIdx int, dst []string, arena []byte, patches []unescapePatch,
) ([]string, []byte, []unescapePatch, int, int) {
	colIdx := 0
	for {
		if len(line) == 0 || line[0] != '"' {
			// Unquoted field: zero-copy slice of text.
			i := strings.IndexByte(line, comma)
			if i >= 0 {
				dst = append(dst, line[:i])
				line = line[i+1:]
				colIdx++
				continue
			}
			dst = append(dst, line)
			return dst, arena, patches, pos, lineNum
		}

		// Quoted field: skip opening quote.
		line = line[1:]
		// Fast path: single-line quoted field without escaped/lazy quotes.
		if q := strings.IndexByte(line, '"'); q >= 0 {
			after := q + 1
			if after == len(line) {
				dst = append(dst, line[:q])
				return dst, arena, patches, pos, lineNum
			}
			if line[after] == comma {
				dst = append(dst, line[:q])
				line = line[after+1:]
				colIdx++
				continue
			}
		}

		// Slow path: escaped quotes, lazy bare quotes, or multiline quoted field.
		if arena == nil {
			arena = make([]byte, 0, max(len(text)/16, 256))
		}
		if patches == nil {
			patches = make([]unescapePatch, 0, 256)
		}
		off := len(arena)
		for {
			q := strings.IndexByte(line, '"')
			if q >= 0 {
				arena = append(arena, line[:q]...)
				line = line[q+1:]
				if len(line) == 0 {
					// Closing quote at end of line.
					patches = append(patches, unescapePatch{row: rowIdx, col: colIdx, off: off, len: len(arena) - off})
					dst = append(dst, "")
					return dst, arena, patches, pos, lineNum
				}
				switch line[0] {
				case '"':
					arena = append(arena, '"')
					line = line[1:]
				case comma:
					patches = append(patches, unescapePatch{row: rowIdx, col: colIdx, off: off, len: len(arena) - off})
					dst = append(dst, "")
					line = line[1:]
					colIdx++
					goto nextField
				default:
					// LazyQuotes: bare quote inside quoted field.
					arena = append(arena, '"')
				}
			} else if len(line) > 0 || hasLF {
				arena = append(arena, line...)
				if hasLF {
					arena = append(arena, '\n')
				}
				var eof bool
				line, pos, hasLF, eof = nextLine(text, pos)
				if eof {
					patches = append(patches, unescapePatch{row: rowIdx, col: colIdx, off: off, len: len(arena) - off})
					dst = append(dst, "")
					return dst, arena, patches, pos, lineNum
				}
				lineNum++
			} else {
				// Abrupt EOF with LazyQuotes=true.
				patches = append(patches, unescapePatch{row: rowIdx, col: colIdx, off: off, len: len(arena) - off})
				dst = append(dst, "")
				return dst, arena, patches, pos, lineNum
			}
		}
	nextField:
	}
}

// Find returns the cell that holds a place in the text Parse got: line from 1 and column in bytes from 0. A row of -1 is the header.
func (t *Table) Find(line, column int) (row, col int, ok bool) {
	if len(t.starts) == 0 || line < 1 || line > t.totalLines {
		return 0, 0, false
	}
	// Locate the record starting at or before line in O(log N), then advance within that record to find exact lineStart.
	record := max(sort.SearchInts(t.startLines, line+1)-1, 0)
	at := t.starts[record]
	for range line - t.startLines[record] {
		n := strings.IndexByte(t.text[at:], '\n')
		if n < 0 {
			return 0, 0, false
		}
		at += n + 1
	}
	at = min(at+column, len(t.text))
	if record+1 < len(t.starts) && at >= t.starts[record+1] {
		record = max(sort.SearchInts(t.starts, at+1)-1, 0)
	}
	relLine := line - t.startLines[record] + 1
	col, ok = findColumnInRecord(t.text[t.starts[record]:], t.comma, relLine, column+1)
	if !ok {
		return 0, 0, false
	}
	return record - 1, col, true
}

// findColumnInRecord mirrors csv.Reader.Read + FieldPos on a single record without allocating.
// targetLine and targetCol are 1-indexed relative to text.
func findColumnInRecord(text string, comma byte, targetLine, targetCol int) (int, bool) {
	pos := 0
	numLine := 0
	var line string
	var hasLF, eof bool
	for {
		line, pos, hasLF, eof = nextLine(text, pos)
		if eof {
			return 0, false
		}
		numLine++
		if len(line) == 0 {
			continue
		}
		break
	}

	posLine := numLine
	posCol := 1
	col := 0
	for i := 0; ; i++ {
		if posLine > targetLine || (posLine == targetLine && posCol > targetCol) {
			break
		}
		col = i
		if len(line) == 0 || line[0] != '"' {
			sep := strings.IndexByte(line, comma)
			if sep >= 0 {
				line = line[sep+1:]
				posCol += sep + 1
				continue
			}
			break
		}
		// Quoted field: advance past opening quote and scan to closing quote.
		line = line[1:]
		posCol++
		for {
			q := strings.IndexByte(line, '"')
			if q >= 0 {
				line = line[q+1:]
				posCol += q + 1
				if len(line) == 0 {
					return col, true
				}
				switch line[0] {
				case '"':
					line = line[1:]
					posCol++
				case comma:
					line = line[1:]
					posCol++
					goto nextCol
				default:
					// LazyQuotes bare quote.
				}
			} else if len(line) > 0 || hasLF {
				posCol += len(line)
				if hasLF {
					posCol++
				}
				line, pos, hasLF, eof = nextLine(text, pos)
				if eof {
					return col, true
				}
				numLine++
				if len(line) > 0 || hasLF {
					posLine++
					posCol = 1
				}
			} else {
				return col, true
			}
		}
	nextCol:
	}
	return col, true
}

const (
	sampleBytes   = 64 << 10
	sampleRecords = 20
)

var candidateSeparators = [4]byte{',', ';', '\t', '|'}

// separator is the one of , ; tab and | that splits the most of the first records into the same number of fields. Where the comma is the decimal mark, programs separate fields with semicolons, so the name of the format says little.
func separator(text string) byte {
	sample := text[:min(len(text), sampleBytes)]
	best, most := byte(','), 0
	for _, comma := range candidateSeparators {
		var counts [64]int
		var overflow map[int]int
		same, pos := 0, 0
		for range sampleRecords {
			var n int
			var ok bool
			n, pos, ok = countRecordFields(sample, pos, comma)
			if !ok {
				break
			}
			if n > 1 {
				var c int
				if n < len(counts) {
					counts[n]++
					c = counts[n]
				} else {
					if overflow == nil {
						overflow = make(map[int]int)
					}
					overflow[n]++
					c = overflow[n]
				}
				if c > same {
					same = c
				}
			}
		}
		if same > most {
			best, most = comma, same
		}
	}
	return best
}

// countRecordFields counts fields in the next record starting at pos without allocating.
func countRecordFields(text string, pos int, comma byte) (fields int, nextPos int, ok bool) {
	var line string
	var hasLF, eof bool
	for {
		line, pos, hasLF, eof = nextLine(text, pos)
		if eof {
			return 0, pos, false
		}
		if len(line) == 0 {
			continue
		}
		break
	}
	fields = 1
	for {
		if len(line) == 0 || line[0] != '"' {
			sep := strings.IndexByte(line, comma)
			if sep >= 0 {
				line = line[sep+1:]
				fields++
				continue
			}
			return fields, pos, true
		}
		line = line[1:]
		for {
			q := strings.IndexByte(line, '"')
			if q >= 0 {
				line = line[q+1:]
				if len(line) == 0 {
					return fields, pos, true
				}
				switch line[0] {
				case '"':
					line = line[1:]
				case comma:
					line = line[1:]
					fields++
					goto nextField
				default:
					// LazyQuotes bare quote.
				}
			} else if len(line) > 0 || hasLF {
				line, pos, hasLF, eof = nextLine(text, pos)
				if eof {
					return fields, pos, true
				}
			} else {
				return fields, pos, true
			}
		}
	nextField:
	}
}

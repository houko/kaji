// Package delimited reads CSV and TSV text as the table it holds.
package delimited

import (
	"encoding/csv"
	"errors"
	"io"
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
	comma rune
	// starts holds where the reader stood in text before each record, the header first.
	starts []int
}

// Cell returns the text at row and column, empty past the end of a short record.
func (t *Table) Cell(row, column int) string {
	if row < 0 || row >= len(t.Rows) || column < 0 || column >= len(t.Rows[row]) {
		return ""
	}
	return t.Rows[row][column]
}

// Parse reads text, whose fields are separated by tabs when tabs is set and by the separator that fits best otherwise. It takes what it can from a text that breaks the rules of the format.
func Parse(text string, tabs bool) *Table {
	t := &Table{text: strings.TrimPrefix(text, "\ufeff"), comma: '\t'}
	if !tabs {
		t.comma = separator(t.text)
	}
	r := reader(t.text, t.comma)
	for {
		start := int(r.InputOffset())
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue
		}
		t.starts = append(t.starts, start)
		t.Columns = max(t.Columns, len(record))
		if t.Header == nil {
			t.Header = record
		} else {
			t.Rows = append(t.Rows, record)
		}
	}
	return t
}

// Find returns the cell that holds a place in the text Parse got: line from 1 and column in bytes from 0. A row of -1 is the header.
func (t *Table) Find(line, column int) (row, col int, ok bool) {
	if len(t.starts) == 0 || line < 1 {
		return 0, 0, false
	}
	at := 0
	for range line - 1 {
		n := strings.IndexByte(t.text[at:], '\n')
		if n < 0 {
			return 0, 0, false
		}
		at += n + 1
	}
	at = min(at+column, len(t.text))
	// The place is in the last record that starts at or before it.
	record := max(sort.SearchInts(t.starts, at+1)-1, 0)
	start := t.starts[record]
	r := reader(t.text[start:], t.comma)
	fields, err := r.Read()
	if err != nil {
		return 0, 0, false
	}
	line -= strings.Count(t.text[:start], "\n")
	for i := range fields {
		if l, c := r.FieldPos(i); l > line || l == line && c > column+1 {
			break
		}
		col = i
	}
	return record - 1, col, true
}

func reader(text string, comma rune) *csv.Reader {
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
	return r
}

const (
	sampleBytes   = 64 << 10
	sampleRecords = 20
)

// separator is the one of , ; tab and | that splits the most of the first records into the same number of fields. Where the comma is the decimal mark, programs separate fields with semicolons, so the name of the format says little.
func separator(text string) rune {
	text = text[:min(len(text), sampleBytes)]
	best, most := ',', 0
	for _, comma := range []rune{',', ';', '\t', '|'} {
		r, counts, same := reader(text, comma), map[int]int{}, 0
		for range sampleRecords {
			record, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			if len(record) > 1 {
				counts[len(record)]++
				same = max(same, counts[len(record)])
			}
		}
		if same > most {
			best, most = comma, same
		}
	}
	return best
}

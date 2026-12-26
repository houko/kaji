package workspace

import (
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"github.com/nsgo-dev/nsgo/base/datatable"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/delimited"
	"github.com/yldm-ai/kaji/apps/kaji/internal/office"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	// tableSample is how many rows decide the width and the alignment of a column.
	tableSample = 200
	// tableColumnChars is the widest a column opens, in characters. A longer cell shows its whole text as a tooltip.
	tableColumnChars = 40
)

// editorTable shows the active CSV or TSV file as a table with its first record as the titles. The text itself is under Source.
func editorTable(cx *core.Scope, app *state.AppState) core.Node {
	path := core.NewMemo(cx, app.OpenFilePath.Get)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		file := path.Get()
		table := core.NewMemoFunc(cx, func() *delimited.Table {
			return delimited.Parse(app.OpenFileContent.Get(), strings.EqualFold(filepath.Ext(file), ".tsv"))
		}, nil)
		return core.Show{
			When: func() bool { return table.Get().Columns > 0 },
			Then: func(cx *core.Scope) core.Node { return tableGrid(cx, app, file, table.Get) },
			Else: func(cx *core.Scope) core.Node {
				return officeNotice(cx, "editor-table-empty", locales.EditorTableEmpty(cx))
			},
		}
	})
}

func tableGrid(cx *core.Scope, app *state.AppState, file string, table func() *delimited.Table) core.Node {
	colors, grid := ui.ColorsOf(cx), &datatable.Ref{}
	styles := gridStyles(cx)
	// A search match in the file selects its cell.
	reveal := func() {
		r := app.EditorReveal.GetUntracked()
		if r.Path != file {
			return
		}
		column := lineOffset(app.OpenFileContent.GetUntracked(), r.Line, r.Column)
		if row, col, ok := core.Untracked(cx, table).Find(r.Line, column); ok {
			app.EditorReveal.Set(state.EditorReveal{})
			grid.Select(datatable.Selection{Row: row, Column: col})
		}
	}
	cx.Effect(func() {
		app.EditorReveal.Get()
		table()
		cx.Untrack(func() { cx.Post(reveal) })
	})
	cols := core.NewMemoFunc(cx, func() []datatable.Column { return tableColumns(table()) }, nil).Get
	return datatable.DataTable{
		TestID:          "editor-table-preview",
		Ref:             grid,
		Label:           filepath.Base(file),
		Columns:         cols,
		RowCount:        func() int { return len(table().Rows) },
		Text:            func(row, column int) string { return table().Cell(row, column) },
		RowHeight:       officeRowHeight,
		FontSize:        12.5,
		CellSelect:      func() bool { return true },
		CellRangeSelect: true,
		NoMoveColumns:   true,
		CellTooltip: func(row, column int) string {
			if text := core.Untracked(cx, table).Cell(row, column); strings.Contains(text, "\n") || CellDisplayWidth(text) > tableColumnChars {
				return text
			}
			return ""
		},
		StylesFunc: func() datatable.Styles {
			s, pad := styles(), core.Style{Padding: core.Symmetric(0, 8)}
			s.HeaderCell = s.HeaderCell.Merge(pad).Merge(core.Style{Color: colors.Text(), FontWeight: ui.Medium})
			s.Cell = s.Cell.Merge(pad)
			selected := core.Style{Background: colors.Raised()}
			s.HeaderCellSelected, s.CellColumnSelected, s.CellSelected = selected, selected, s.CellSelected.Merge(selected)
			s.CellTooltip = core.Style{Background: colors.Surface(), Color: colors.Text(), Borders: core.All(1), BorderColor: colors.Line(), CornerRadius: 6, Padding: core.Symmetric(5, 8), MaxWidth: core.Pt(420)}
			return s
		},
		Style:     core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
	}
}

// CellDisplayWidth returns runewidth.StringWidth(s) with a fast path for printable ASCII strings.
func CellDisplayWidth(s string) int {
	for i := 0; i < len(s); i++ {
		if b := s[i]; b < 0x20 || b >= 0x7f {
			return runewidth.StringWidth(s)
		}
	}
	return len(s)
}

// tableColumns are the columns of table, as wide as their first rows need. Columns of numbers stand at the right. A column without a title gets its letter.
func tableColumns(table *delimited.Table) []datatable.Column {
	out := make([]datatable.Column, table.Columns)
	sampleRows := min(len(table.Rows), tableSample)
	for i := range out {
		c := datatable.Column{Key: office.ColumnName(i), MinWidth: 32, FitPadding: 20}
		if i < len(table.Header) {
			c.Title = strings.TrimSpace(table.Header[i])
		}
		chars, numbers, words := CellDisplayWidth(c.Title), 0, 0
		for row := range sampleRows {
			text := table.Cell(row, i)
			if text == "" {
				continue
			}
			if chars < tableColumnChars {
				chars = max(chars, CellDisplayWidth(text))
			}
			if words == 0 {
				if numberAlign(text) == "" {
					words++
				} else {
					numbers++
				}
			}
		}
		if numbers > 0 && words == 0 {
			c.Align = datatable.AlignEndColumn
		}
		c.Width = core.Points(min(max(chars, 5), tableColumnChars))*7.5 + 20
		out[i] = c
	}
	return out
}

// lineOffset turns a column of a line of text, in UTF-16 units, into bytes of that line, a byte order mark not counted.
func lineOffset(text string, line, column int) int {
	for range line - 1 {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return 0
		}
		text = text[nl+1:]
	}
	bytes := 0
	for i, r := range text {
		if column <= 0 || r == '\n' {
			break
		}
		column -= utf16.RuneLen(r)
		if r != '\ufeff' || i > 0 {
			bytes += utf8.RuneLen(r)
		}
	}
	return bytes
}

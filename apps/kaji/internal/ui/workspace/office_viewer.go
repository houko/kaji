package workspace

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo/base/datatable"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/office"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// officePause is how long typing rests before the document is worked out again with the edits.
const officePause = 400 * time.Millisecond

// officeRowHeight is the height of a sheet's rows with the line below each.
const officeRowHeight = 26

// OfficeOpen reports whether the active tab is an Office document, whose content is not text to search or replace in.
func OfficeOpen(app *state.AppState) bool {
	t, ok := app.ActiveOpenFileTab()
	return ok && t.Office()
}

// editorOffice shows the Office document of the active tab. It stays mounted while the tab's bytes are the same, so saving keeps the place in the document.
func editorOffice(cx *core.Scope, app *state.AppState, editable bool) core.Node {
	type source struct {
		path    string
		bytes   *byte // where the tab's bytes are, which a reload replaces
		problem string
	}
	file := core.NewMemo(cx, func() source {
		t, _ := app.ActiveOpenFileTab()
		s := source{path: t.Path, problem: t.DataError}
		if len(t.Data) > 0 {
			s.bytes = &t.Data[0]
		} else if s.problem == "" && !t.OfflineAt.IsZero() {
			s.problem = locales.OfficeOffline(cx)
		}
		return s
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		src := file.Get()
		switch {
		case src.problem != "":
			return officeNotice(cx, "office-error", src.problem)
		case src.bytes == nil:
			return officeNotice(cx, "office-loading", locales.OfficeLoading(cx))
		}
		t := core.Untracked(cx, func() state.OpenFileTab { t, _ := app.ActiveOpenFileTab(); return t })
		return newOfficeView(cx, app, t, editable).node(cx)
	})
}

func officeNotice(cx *core.Scope, testID, text string) core.Node {
	return core.View{
		TestID:   testID,
		Role:     core.RoleStatus,
		Style:    core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)},
		Children: []core.Node{theme.Text(text, 13, ui.Regular, ui.ColorsOf(cx).Muted)},
	}
}

// officeView is one open document. The edits live in its tab (state.OpenFileTab.Content); the view shows them at once and works out what follows from them, such as formulas, when typing rests.
type officeView struct {
	app *state.AppState
	// editable is false where a document can only be read.
	editable    bool
	path        string
	data        []byte
	colors      ui.Colors
	edits       *core.Memo[string]
	parsedEdits *core.Memo[office.Edits]
	// base is the document without edits, which tells what a cell or paragraph held; its structure is that of every later one, as edits only change text.
	base    *core.Signal[*office.Document]
	shown   *core.Signal[officeShown]
	failure *core.Signal[string]
	busy    bool
}

// officeShown is a document with the edits it was loaded with.
type officeShown struct {
	doc    *office.Document
	edits  string
	parsed office.Edits
}

func newOfficeView(cx *core.Scope, app *state.AppState, t state.OpenFileTab, editable bool) *officeView {
	v := &officeView{app: app, editable: editable, path: t.Path, data: t.Data, colors: ui.ColorsOf(cx)}
	v.edits = core.NewMemo(cx, func() string {
		for _, t := range app.OpenFiles.Get() {
			if t.Path == v.path {
				return t.Content
			}
		}
		return ""
	})
	v.parsedEdits = core.NewMemoFunc(cx, func() office.Edits {
		e, _ := office.ParseEdits(v.edits.Get())
		return e
	}, nil)
	v.base = core.NewSignal[*office.Document](cx, nil)
	v.shown = core.NewSignalFunc(cx, officeShown{}, func(a, b officeShown) bool { return a.doc == b.doc && a.edits == b.edits })
	v.failure = core.NewSignal(cx, "")
	v.load(cx, "", func(doc *office.Document, _ office.Edits, err error) {
		if err != nil {
			v.failure.Set(officeProblem(cx, err))
			return
		}
		v.shown.Set(officeShown{doc: doc})
		v.base.Set(doc)
	})
	var stop func() bool
	cx.Effect(func() {
		want, ready := v.edits.Get(), v.base.Get() != nil
		cx.Untrack(func() {
			if stop != nil {
				stop()
				stop = nil
			}
			if ready && want != v.shown.GetUntracked().edits {
				cx.Run(func() { stop = cx.AfterFunc(officePause, func() { v.refresh(cx) }) })
			}
		})
	})
	return v
}

func officeProblem(cx *core.Scope, err error) string {
	if errors.Is(err, office.ErrProtected) {
		return locales.OfficeProtected(cx)
	}
	return locales.OfficeOpenFailed(cx, err.Error())
}

func (v *officeView) load(cx *core.Scope, edits string, done func(*office.Document, office.Edits, error)) {
	go func() {
		parsed, err := office.ParseEdits(edits)
		var doc *office.Document
		if err == nil {
			doc, err = office.Load(v.path, v.data, parsed)
		}
		cx.Post(func() { done(doc, parsed, err) })
	}()
}

// refresh loads the document with the edits there are now, one load at a time.
func (v *officeView) refresh(cx *core.Scope) {
	want := core.Untracked(cx, v.edits.Get)
	if v.busy || want == v.shown.GetUntracked().edits {
		return
	}
	v.busy = true
	v.load(cx, want, func(doc *office.Document, parsed office.Edits, err error) {
		v.busy = false
		if err != nil {
			v.app.NotifyError(officeProblem(cx, err))
			return
		}
		v.shown.Set(officeShown{doc: doc, edits: want, parsed: parsed})
		v.refresh(cx)
	})
}

func (v *officeView) current() office.Edits {
	return v.parsedEdits.Get()
}

// text is what the editor of key holds (tracked).
func (v *officeView) text(key string) string {
	if t, ok := v.current()[key]; ok {
		return t
	}
	return v.base.Get().Text(key)
}

// pending returns the text typed for key that the shown document does not have yet.
func (v *officeView) pending(key string) (string, bool) {
	shown := v.shown.Get()
	now := v.edits.Get()
	if now == shown.edits {
		return "", false
	}
	text, edited := v.current()[key]
	old, was := shown.parsed[key]
	if edited == was && text == old {
		return "", false
	}
	if !edited {
		text = v.base.Get().Text(key)
	}
	return text, true
}

func (v *officeView) edit(cx *core.Scope, key, text string) {
	core.Untracked(cx, func() bool {
		if key != "" && text != v.text(key) {
			v.app.SetOfficeEdits(v.path, v.current().With(key, text, v.base.Get().Text(key)).String())
		}
		return true
	})
}

func (v *officeView) node(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if problem := v.failure.Get(); problem != "" {
			return officeNotice(cx, "office-error", problem)
		}
		doc := v.base.Get()
		if doc == nil {
			return officeNotice(cx, "office-loading", locales.OfficeLoading(cx))
		}
		if doc.Kind == office.KindWorkbook {
			return v.workbook(cx, doc)
		}
		return v.pages(cx, doc)
	})
}

// workbook is the grid of one sheet below the field that edits its selected cell, and above the tabs of the sheets.
func (v *officeView) workbook(cx *core.Scope, base *office.Document) core.Node {
	at := core.NewSignal(cx, 0)
	var tabs []ui.Option[int]
	for i, s := range base.Sheets {
		tabs = append(tabs, ui.Option[int]{Value: i, Label: s.Name, TestID: "office-sheet-" + s.Name})
	}
	return core.View{
		TestID: "office-workbook",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				i := at.Get()
				if i >= len(base.Sheets) || base.Sheets[i].Err != nil {
					return officeNotice(cx, "office-error", locales.OfficeSheetFailed(cx))
				}
				return v.sheet(cx, base, i)
			}),
			core.Show{When: func() bool { return len(tabs) > 1 }, Then: func(cx *core.Scope) core.Node {
				return core.Scroll{
					Horizontal: true,
					Style:      core.Style{FlexShrink: core.NoShrink, Padding: core.Symmetric(4, 10), Borders: core.Edges{Top: 1}},
					Children:   []core.Node{motion.Tabs[int]{TestID: "office-sheets", LabelFunc: func() string { return locales.OfficeSheets(cx) }, Options: tabs, Value: at.Get, OnChange: at.Set, Size: ui.SizeSmall}},
				}
			}},
		},
	}
}

func (v *officeView) sheet(cx *core.Scope, base *office.Document, index int) core.Node {
	colors, first := v.colors, base.Sheets[index]
	selected := core.NewSignal(cx, datatable.Selection{})
	field := &core.Ref{}
	key := core.NewMemo(cx, func() string {
		if s := selected.Get(); s.Row >= 0 && s.Column >= 0 {
			return first.CellKey(s.Row, s.Column)
		}
		return ""
	})
	now := func() *office.Sheet { return v.shown.Get().doc.Sheets[index] }
	// Some empty rows and columns follow the used ones, for adding to the sheet.
	rows := core.NewMemo(cx, func() int { return min(max(len(now().Rows)+20, 50), 1<<20) })
	count := core.NewMemo(cx, func() int { return min(max(now().Columns+3, 12), 1<<14) })
	cell := func(row, column int) string {
		if text, ok := v.pending(first.CellKey(row, column)); ok {
			return text
		}
		if s := now(); row < len(s.Rows) && column < len(s.Rows[row]) {
			return s.Rows[row][column]
		}
		return ""
	}
	name := func() string { k := key.Get(); return k[strings.LastIndexByte(k, '!')+1:] }
	var focus func(row, column int)
	var value core.Node = core.Text{TestID: "office-cell-text", ContentFunc: func() string { return v.text(key.Get()) }, Selectable: core.SelectableOn, Style: core.Style{FontSize: 14, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Padding: core.Symmetric(5, 0)}, StyleFunc: theme.Colored(colors.Text)}
	if v.editable {
		value = motion.Input{
			TestID:          "office-cell-input",
			Ref:             field,
			Value:           func() string { return v.text(key.Get()) },
			OnChange:        func(text string) { v.edit(cx, key.GetUntracked(), text) },
			Disabled:        func() bool { return key.Get() == "" },
			NoAutoCorrect:   true,
			AutoCapitalize:  core.AutoCapitalizeNone,
			PlaceholderFunc: func() string { return locales.OfficeCellPlaceholder(cx) },
			LabelFunc:       func() string { return locales.OfficeCell(cx, name()) },
			OnSubmit: func(string) {
				if s := selected.GetUntracked(); s.Row >= 0 {
					selected.Set(datatable.Selection{Row: min(s.Row+1, core.Untracked(cx, rows.Get)-1), Column: s.Column})
				}
			},
			SubmitBehavior: core.SubmitBehaviorSubmit,
			Style:          core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(28)},
		}
		focus = func(int, int) { field.Focus() }
	}
	return core.View{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(5, 10), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
				Children: []core.Node{
					core.Text{TestID: "office-cell-name", ContentFunc: name, Style: core.Style{FontSize: 12, FontFamily: ui.Mono, MinWidth: core.Pt(44)}, StyleFunc: theme.Colored(colors.Muted)},
					value,
				},
			},
			datatable.DataTable{
				TestID: "office-grid",
				Label:  first.Name,
				Columns: func() []datatable.Column {
					out := make([]datatable.Column, count.Get())
					for i := range out {
						out[i] = datatable.Column{Key: office.ColumnName(i), Width: core.Points(first.Width(i)), MinWidth: 24, FitPadding: 16}
					}
					return out
				},
				RowCount:   rows.Get,
				Text:       cell,
				RenderCell: func(cx *core.Scope, c func() datatable.Cell) core.Node { return v.cell(cx, first, c) },
				RowHeight:  officeRowHeight, FontSize: 12.5,
				CellSelect:        func() bool { return true },
				NoRowSelect:       true,
				NoColumnSelect:    true,
				NoMoveColumns:     true,
				Selection:         selected.Get,
				OnSelectionChange: selected.Set,
				OnDoublePress:     focus,
				StylesFunc:        gridStyles(cx),
				Style:             core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				StyleFunc:         func() core.Style { return core.Style{Color: colors.Text()} },
			},
		},
	}
}

// gridStyles is the look of a sheet or table of a file.
func gridStyles(cx *core.Scope) func() datatable.Styles {
	return ui.Themed(cx, func() datatable.Styles {
		c := ui.ColorsOf(cx).Now()
		line := core.Style{Borders: core.Edges{Right: 1}, BorderColor: c.Line}
		title := line.Merge(core.Style{Padding: core.Symmetric(0, 6), Color: c.Muted, JustifyContent: core.JustifyCenter})
		return datatable.Styles{
			Header:          core.Style{Background: c.Inset, Borders: core.Edges{Bottom: 1}, BorderColor: c.Border},
			HeaderCell:      title,
			ResizeHandle:    core.Style{Background: c.Border},
			Row:             core.Style{Borders: core.Edges{Bottom: 1}, BorderColor: c.Line},
			Cell:            line,
			CellSelected:    core.Style{OutlineWidth: 2, OutlineOffset: -2, OutlineColor: c.Accent},
			RowHeader:       line.Merge(core.Style{Color: c.Muted, Background: c.Inset}),
			RowHeaderCorner: core.Style{Background: c.Inset},
			FixedEdge:       core.Style{Background: c.Border},
		}
	})
}

// cell draws a cell in the font style, colors and alignment the sheet gives it.
func (v *officeView) cell(cx *core.Scope, s *office.Sheet, c func() datatable.Cell) core.Node {
	look := core.NewMemo(cx, func() office.Look { at := c(); return s.Look(at.Row, at.Column) })
	return core.View{
		Style: core.Style{Height: core.Pt(officeRowHeight - 1), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 6), MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			if fill, ok := hexColor(look.Get().Fill); ok {
				return core.Style{Background: fill}
			}
			return core.Style{}
		},
		Children: []core.Node{core.Text{
			ContentFunc: func() string { return c().Text },
			MaxLines:    1,
			Style:       core.Style{FontSize: 12.5},
			StyleFunc: func() core.Style {
				l := look.Get()
				style := core.Style{Color: v.ink(cx, l.Color, l.Fill)}
				if l.Bold {
					style.FontWeight = ui.Bold
				}
				if l.Italic {
					style.FontStyle = core.FontStyleItalic
				}
				switch align := cmp.Or(l.Align, numberAlign(c().Text)); align {
				case "center":
					style.TextAlign = core.TextAlignCenter
				case "right":
					style.TextAlign = core.TextAlignRight
				}
				return style
			},
		}},
	}
}

// numberAlign is the alignment of a cell that has none of its own: numbers stand at the right.
func numberAlign(text string) string {
	digits := false
	for _, r := range text {
		switch {
		case unicode.IsDigit(r):
			digits = true
		case strings.ContainsRune("+-.,%()/: Ee", r), unicode.Is(unicode.Sc, r):
		default:
			return ""
		}
	}
	if digits {
		return "right"
	}
	return ""
}

func parseHexRGB(hex string) (uint32, bool) {
	if len(hex) != 6 {
		return 0, false
	}
	var v uint32
	for i := range 6 {
		c := hex[i]
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			d = uint32(c - 'A' + 10)
		default:
			return 0, false
		}
		v = v<<4 | d
	}
	return v, true
}

func hexColor(hex string) (core.Color, bool) {
	n, ok := parseHexRGB(hex)
	return core.RGB(n), ok
}

func rgbBrightness(n uint32) float64 {
	return (0.299*float64(n>>16&0xff) + 0.587*float64(n>>8&0xff) + 0.114*float64(n&0xff)) / 255
}

// ink is the color of text that a document gives the color hex on the color fill, or on the app's background when fill is "". Documents are made for white paper, so a color that could not be read here gives way to one that can.
func (v *officeView) ink(cx *core.Scope, hex, fill string) core.Color {
	paper := 1.0
	if fill != "" {
		if fn, ok := parseHexRGB(fill); ok {
			paper = rgbBrightness(fn)
		} else {
			paper = 0
		}
	} else if cx.Dark() {
		paper = 0.1
	}
	if n, ok := parseHexRGB(hex); ok {
		if d := rgbBrightness(n) - paper; d > 0.3 || d < -0.3 {
			return core.RGB(n)
		}
	}
	switch {
	case fill == "":
		return v.colors.Text()
	case paper > 0.5:
		return core.RGB(0x111111)
	}
	return core.RGB(0xffffff)
}

// pages is a Word document or a presentation as one column of its paragraphs, tables and pictures.
func (v *officeView) pages(cx *core.Scope, base *office.Document) core.Node {
	p := &officePages{officeView: v, base: base, editing: core.NewSignal(cx, ""), pictures: map[string][]byte{}}
	return core.List{
		TestID:        "office-pages",
		Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Padding: core.Symmetric(16, 24)},
		Count:         func() int { return len(base.Blocks) },
		EstimatedSize: 28,
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			return core.View{
				Style: core.Style{MaxWidth: core.Pt(860), Width: core.Pct(100)},
				Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
					if i := row.Index(); i < len(base.Blocks) {
						return p.block(cx, base.Blocks[i])
					}
					return nil
				})},
			}
		},
	}
}

type officePages struct {
	*officeView
	base     *office.Document
	editing  *core.Signal[string] // key of the paragraph being edited
	pictures map[string][]byte
}

func (p *officePages) block(cx *core.Scope, b office.Block) core.Node {
	heading := func(testID string, icon func() *core.SVG, text string) core.Node {
		return core.View{
			TestID:    testID,
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Margin: core.Edges{Top: 18, Bottom: 6}, Padding: core.Edges{Top: 8}, Borders: core.Edges{Top: 1}},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: p.colors.Border()}} },
			Children:  []core.Node{theme.Icon(icon, 13, p.colors.Muted), theme.Text(text, 11.5, ui.Medium, p.colors.Muted)},
		}
	}
	switch {
	case b.Paragraph != nil:
		return p.paragraph(cx, b.Paragraph)
	case b.Table != nil:
		return p.table(cx, b.Table)
	case b.Picture != nil:
		return p.picture(b.Picture)
	case b.Slide > 0:
		return heading("office-slide-"+strconv.Itoa(b.Slide), lucide.Presentation, locales.OfficeSlide(cx, strconv.Itoa(b.Slide)))
	case b.Notes:
		return heading("", lucide.StickyNote, locales.OfficeNotes(cx))
	}
	text := locales.OfficeObject(cx)
	switch b.Other {
	case "chart":
		text = locales.OfficeChart(cx)
	case "picture":
		text = locales.OfficePicture(cx)
	case "slide":
		text = locales.OfficeSlideFailed(cx)
	}
	return core.View{
		Style:     core.Style{Padding: core.All(14), Margin: core.Symmetric(6, 0), BorderWidth: 1, CornerRadius: 6, AlignItems: core.AlignCenter},
		StyleFunc: func() core.Style { return core.Style{BorderColor: p.colors.Border()} },
		Children:  []core.Node{theme.Text(text, 12, ui.Regular, p.colors.Muted)},
	}
}

func (p *officePages) paragraph(cx *core.Scope, para *office.Paragraph) core.Node {
	style := core.Style{FontSize: 14, LineHeight: 21}
	if para.Heading > 0 {
		size := []core.Points{24, 20, 17, 15, 14, 14}[min(para.Heading, 6)-1]
		style = core.Style{FontSize: size, LineHeight: size * 1.35, FontWeight: ui.Bold}
	}
	switch para.Align {
	case "center":
		style.TextAlign = core.TextAlignCenter
	case "right":
		style.TextAlign = core.TextAlignRight
	}
	grow := core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	text := core.Text{
		Style:     style,
		StyleFunc: theme.Colored(p.colors.Text),
		SpansFunc: func() []core.Span { return p.spans(cx, para) },
	}
	var content core.Node = core.View{TestID: "office-text-" + para.Key, Style: grow.Merge(core.Style{Padding: core.Symmetric(3, 4), MinHeight: core.Pt(style.LineHeight / 2)}), Children: []core.Node{text}}
	if p.editable {
		content = p.editableText(cx, para, text, style, grow)
	}
	row := core.Style{Direction: core.Row, Gap: 6, Padding: core.Edges{Left: core.Points(18 * para.Level)}}
	if para.Heading > 0 {
		row.Margin = core.Edges{Top: 8, Bottom: 2}
	}
	children := []core.Node{content}
	if para.Marker != "" {
		marker := core.Style{FontSize: style.FontSize, LineHeight: style.LineHeight, MinWidth: core.Pt(16), Margin: core.Edges{Top: 3}, TextAlign: core.TextAlignRight}
		children = slices.Insert(children, 0, core.Node(core.Text{Content: para.Marker, Style: marker, StyleFunc: theme.Colored(p.colors.Muted)}))
	}
	return core.View{Style: row, Children: children}
}

// editableText is a paragraph that a press opens for writing.
func (p *officePages) editableText(cx *core.Scope, para *office.Paragraph, text core.Node, style, grow core.Style) core.Node {
	return core.Show{
		When: func() bool { return p.editing.Get() == para.Key },
		Then: func(cx *core.Scope) core.Node {
			return motion.Input{
				TestID:    "office-text-input",
				Multiline: true,
				AutoFocus: true,
				Value:     func() string { return p.text(para.Key) },
				OnChange:  func(text string) { p.edit(cx, para.Key, text) },
				OnBlur: func() {
					if p.editing.GetUntracked() == para.Key {
						p.editing.Set("")
					}
				},
				LabelFunc: func() string { return locales.OfficeEditText(cx) },
				Style:     style.Merge(grow).Merge(core.Style{MinHeight: core.Pt(style.LineHeight + 12)}),
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return motion.Button{
				TestID: "office-text-" + para.Key,
				LabelFunc: func() string {
					return cmp.Or(strings.TrimSpace(p.text(para.Key)), locales.OfficeEditText(cx))
				},
				OnPress:  func(core.PressEvent) { p.editing.Set(para.Key) },
				Style:    grow.Merge(core.Style{Padding: core.Symmetric(3, 4), CornerRadius: 4, MinHeight: core.Pt(style.LineHeight / 2), Cursor: core.CursorText}),
				Children: []core.Node{text},
			}
		},
	}
}

func (p *officePages) spans(cx *core.Scope, para *office.Paragraph) []core.Span {
	if text, ok := p.pending(para.Key); ok {
		return []core.Span{{Content: text}}
	}
	var out []core.Span
	for _, r := range p.shown.Get().doc.Runs(para.Key) {
		style := core.Style{}
		if r.Bold {
			style.FontWeight = ui.Bold
		}
		if r.Italic {
			style.FontStyle = core.FontStyleItalic
		}
		switch {
		case r.Underline:
			style.TextDecoration = core.TextDecorationUnderline
		case r.Strike:
			style.TextDecoration = core.TextDecorationLineThrough
		}
		if r.Color != "" {
			style.Color = p.ink(cx, r.Color, "")
		}
		out = append(out, core.Span{Content: r.Text, Style: style})
	}
	return out
}

func (p *officePages) table(cx *core.Scope, t *office.Table) core.Node {
	line := func() core.Style { return core.Style{BorderColor: p.colors.Border()} }
	var rows []core.Node
	for _, r := range t.Rows {
		var cells []core.Node
		for _, c := range r {
			var blocks []core.Node
			for _, b := range c.Blocks {
				blocks = append(blocks, p.block(cx, b))
			}
			cells = append(cells, core.View{
				Style:     core.Style{FlexGrow: float32(c.Span), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.All(4), Borders: core.Edges{Right: 1, Bottom: 1}},
				StyleFunc: line,
				Children:  blocks,
			})
		}
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row}, Children: cells})
	}
	return core.View{TestID: "office-table", Style: core.Style{Margin: core.Symmetric(8, 0), Borders: core.Edges{Left: 1, Top: 1}}, StyleFunc: line, Children: rows}
}

func (p *officePages) picture(pic *office.Picture) core.Node {
	data, ok := p.pictures[pic.Part]
	if !ok {
		data, _ = p.base.Media(pic.Part)
		p.pictures[pic.Part] = data
	}
	style := core.Style{Width: core.Pct(100), MaxWidth: core.Pt(480), Height: core.Pt(270), Margin: core.Symmetric(6, 0)}
	if pic.Width > 0 && pic.Height > 0 {
		width := min(pic.Width, 812)
		style.MaxWidth, style.Height = core.Pt(core.Points(width)), core.Pt(core.Points(pic.Height*width/pic.Width))
	}
	return core.Image{TestID: "office-picture", Source: core.ImageSource{Data: data}, ResizeMode: core.Contain, Style: style}
}

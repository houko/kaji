//go:build !js

package workspace

import (
	"context"
	"errors"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	viewer "github.com/oneo-dev/nsgo-office"
	"github.com/oneo-dev/nsgo-office/docx"
	"github.com/oneo-dev/nsgo-office/pdf"
	"github.com/oneo-dev/nsgo-office/pptx"
	"github.com/oneo-dev/nsgo-office/xlsx"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// documentViews reports whether this build draws the pages of PDF and Office documents.
const documentViews = true

// documentSource opens a document's file. It runs off the UI's goroutine, and ctx ends when the document is no longer needed.
type documentSource func(ctx context.Context) (io.ReadCloser, error)

const (
	documentGap  = core.Points(12)
	documentZoom = 1.25
)

// documentView shows the pages of the document at file, whose name gives its format, with the controls that the format has something for. onPhone leaves out what the phone layout has no room for. retry stands below the reason when the document does not open, nil for none.
func documentView(cx *core.Scope, app *state.AppState, file string, open documentSource, onPhone bool, retry core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	fill := core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
	doc, pages := documentPages(cx, app, file, viewer.Reader(open))
	outlined := core.NewSignal(cx, false)
	children := []core.Node{}
	if finder, ok := doc.(viewer.Finder); ok {
		children = append(children, documentFind(cx, app, doc, finder, onPhone))
	}
	children = append(children,
		documentBar(cx, doc, outlined, onPhone),
		core.View{
			Style:     fill.Merge(core.Style{Direction: core.Row}),
			StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
			Children:  []core.Node{pages, documentHeadings(cx, doc, outlined), documentStatus(cx, doc, file, retry)},
		},
	)
	if book, ok := doc.(*xlsx.State); ok {
		children = append(children, documentSheets(cx, book))
	}
	return core.View{TestID: "document-view", Style: fill, Children: children}
}

// documentPages is the viewer of the format of file.
func documentPages(cx *core.Scope, app *state.AppState, file string, src *viewer.Source) (viewer.State, core.Node) {
	label := path.Base(file)
	fill := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
	page := core.Style{Background: core.RGB(0xffffff), Shadows: []core.BoxShadow{{Offset: core.Point{Y: 1}, Blur: 4, Color: core.RGBA(0, .2)}}}
	// A document names other files relative to its own, and can name anything: only web links and files of the workspace open.
	follow := func(target string) {
		reviewdata.OpenLink(app, chatview.ClassifyDocumentLink(target, file, core.Untracked(cx, func() string { return reviewdata.WorkspaceRoot(app) })))
	}
	switch strings.ToLower(path.Ext(file)) {
	case ".docx":
		s := docx.NewState(cx)
		return s, docx.View{TestID: "document-pages", Source: src, State: s, Label: label, Gap: documentGap, Padding: documentGap, PageStyle: page, OnLink: follow, Style: fill}
	case ".pptx":
		s := pptx.NewState(cx)
		return s, pptx.View{TestID: "document-pages", Source: src, State: s, Label: label, Gap: documentGap, Padding: documentGap, PageStyle: page, OnLink: follow, Style: fill}
	case ".xlsx":
		s := xlsx.NewState(cx)
		return s, xlsx.View{TestID: "document-pages", Source: src, State: s, Label: label, OnLink: follow, Style: fill}
	}
	s := pdf.NewState(cx)
	return s, pdf.View{TestID: "document-pages", Source: src, State: s, Label: label, Gap: documentGap, Padding: documentGap, PageStyle: page, OnLink: follow, Style: fill}
}

// documentBar tells the page and holds the outline's switch and the zoom. A phone zooms with two fingers and has no room for an outline beside the pages.
func documentBar(cx *core.Scope, doc viewer.State, outlined *core.Signal[bool], onPhone bool) core.Node {
	colors := ui.ColorsOf(cx)
	_, workbook := doc.(*xlsx.State)
	ready := func() bool { return doc.Status() == viewer.Ready }
	var children []core.Node
	if outliner, ok := doc.(viewer.Outliner); ok && !onPhone {
		children = append(children, motion.IconButton{
			TestID:    "document-outline-toggle",
			Icon:      lucide.ListTree,
			Size:      24,
			Selected:  outlined.Get,
			Disabled:  func() bool { return len(outliner.Outline()) == 0 },
			LabelFunc: func() string { return locales.DocumentOutline(cx) },
			OnPress:   func() { outlined.Update(func(on bool) bool { return !on }) },
		})
	}
	if !workbook {
		count := theme.Textf(func() string { return strconv.Itoa(doc.Current()+1) + " / " + strconv.Itoa(doc.Count()) }, 12, ui.Medium, colors.Muted)
		count.TestID = "document-page"
		children = append(children, count)
	}
	children = append(children, core.Show{When: func() bool { return doc.PageErr(doc.Current()) != nil }, Then: func(cx *core.Scope) core.Node {
		failed := theme.Textf(func() string {
			if workbook {
				return locales.OfficeSheetFailed(cx)
			}
			return locales.DocumentPageFailed(cx)
		}, 12, ui.Regular, colors.Danger)
		failed.TestID = "document-page-error"
		return failed
	}}, core.View{Style: core.Style{FlexGrow: 1}})
	if !onPhone {
		zoom := func(id string, icon func() *core.SVG, label func(*core.Scope) string, by float32) core.Node {
			return motion.IconButton{TestID: id, Icon: icon, Size: 24, LabelFunc: func() string { return label(cx) }, Disabled: func() bool {
				least, most := doc.ZoomLimits()
				return by < 1 && doc.Zoom() <= least || by > 1 && doc.Zoom() >= most
			}, OnPress: func() { doc.SetZoom(core.Untracked(cx, doc.Zoom) * by) }}
		}
		children = append(children,
			zoom("document-zoom-out", lucide.ZoomOut, func(cx *core.Scope) string { return locales.ModelZoomOut(cx) }, 1/documentZoom),
			zoom("document-zoom-in", lucide.ZoomIn, func(cx *core.Scope) string { return locales.ModelZoomIn(cx) }, documentZoom),
		)
		if fitter, ok := doc.(viewer.Fitter); ok {
			children = append(children, motion.IconButton{
				TestID:    "document-fit-width",
				Icon:      lucide.MoveHorizontal,
				Size:      24,
				Selected:  func() bool { return fitter.Fit() == viewer.FitWidth },
				LabelFunc: func() string { return locales.DocumentFitWidth(cx) },
				OnPress:   func() { fitter.SetFit(viewer.FitWidth) },
			})
		}
	}
	return core.Show{When: func() bool { return ready() && !(onPhone && workbook) }, Then: func(*core.Scope) core.Node {
		return core.View{
			TestID:    "document-bar",
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 10), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
			Children:  children,
		}
	}}
}

// documentFind is the pane's find bar over the pages. The viewer searches, the bar drives it.
func documentFind(cx *core.Scope, app *state.AppState, doc viewer.State, finder viewer.Finder, onPhone bool) core.Node {
	colors := ui.ColorsOf(cx)
	open := func() bool { return app.PaneFindOpen.Get() && doc.Status() == viewer.Ready }
	cx.Effect(func() {
		query := ""
		if open() {
			query = FindQuery(app)
		}
		cx.Untrack(func() { finder.Find(query) })
	})
	at := func() string {
		if FindQuery(app) == "" {
			return ""
		}
		m := finder.Matches()
		return MatchAt(m.Index+1, m.Count)
	}
	none := func() bool { return finder.Matches().Count == 0 }
	hide := func() { app.PaneFindOpen.Set(false) }
	return core.Show{When: open, Then: func(cx *core.Scope) core.Node {
		placeholder := func() string { return locales.EditorFindPlaceholder(cx) }
		if onPhone {
			return phone.Find{ID: "editor-find", Value: app.PaneFindQuery.Get, OnChange: app.PaneFindQuery.Set, Placeholder: placeholder, At: at, None: none, Prev: finder.FindPrevious, Next: finder.FindNext, Close: hide}
		}
		bar, field := &core.Ref{}, &core.Ref{}
		cx.OnKeyWith("shift+enter", core.KeyOptions{When: core.KeyAlways, FocusWithin: field}, finder.FindPrevious)
		cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: bar}, hide)
		cx.Post(func() {
			field.Focus()
			field.SelectAll()
		})
		count := theme.Textf(at, 11.5, ui.Medium, colors.Muted)
		count.TestID = "editor-find-count"
		return core.View{
			TestID: "editor-find-bar",
			Ref:    bar,
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 10), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				theme.Icon(lucide.Search, 13, colors.Muted),
				motion.Input{
					TestID:          "editor-find-input",
					Ref:             field,
					Value:           app.PaneFindQuery.Get,
					OnChange:        app.PaneFindQuery.Set,
					OnSubmit:        func(string) { finder.FindNext() },
					SubmitBehavior:  core.SubmitBehaviorSubmit,
					PlaceholderFunc: placeholder,
					LabelFunc:       placeholder,
					Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(120), Height: core.Pt(26)},
				},
				count,
				motion.IconButton{TestID: "editor-find-prev", Icon: lucide.ChevronUp, Size: 22, Disabled: none, LabelFunc: func() string { return locales.TerminalFindPrevious(cx) }, OnPress: finder.FindPrevious},
				motion.IconButton{TestID: "editor-find-next", Icon: lucide.ChevronDown, Size: 22, Disabled: none, LabelFunc: func() string { return locales.TerminalFindNext(cx) }, OnPress: finder.FindNext},
				motion.IconButton{Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: hide},
			},
		}
	}}
}

// documentHeadings lists where the document's outline leads, beside its pages.
func documentHeadings(cx *core.Scope, doc viewer.State, open *core.Signal[bool]) core.Node {
	outliner, ok := doc.(viewer.Outliner)
	if !ok {
		return nil
	}
	colors := ui.ColorsOf(cx)
	items := core.NewMemoFunc(cx, outliner.Outline, slices.Equal)
	return core.Show{When: func() bool { return open.Get() && len(items.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.List{
			TestID: "document-outline",
			Style:  core.Style{Width: core.Pt(outlineWidth), FlexShrink: core.NoShrink, MinHeight: core.Pt(0), Padding: core.All(6), Borders: core.Edges{Left: 1}},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Background(), BorderColors: core.EdgeColors{Left: colors.Line()}}
			},
			Count:         func() int { return len(items.Get()) },
			EstimatedSize: 28,
			Row: func(_ *core.Scope, row core.ListRow) core.Node {
				item := func() viewer.OutlineItem {
					if all := items.Get(); row.Index() < len(all) {
						return all[row.Index()]
					}
					return viewer.OutlineItem{Page: -1}
				}
				return motion.Button{
					LabelFunc: func() string { return item().Title },
					Disabled:  func() bool { return item().Page < 0 },
					OnPress:   func(core.PressEvent) { outliner.ShowOutline(row.Index()) },
					Style:     core.Style{CornerRadius: 5},
					StyleFunc: func() core.Style {
						return core.Style{Padding: core.Edges{Top: 5, Right: 8, Bottom: 5, Left: 8 + 12*core.Points(min(item().Level, 6))}}
					},
					Children: []core.Node{core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 2, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Text)}},
				}
			},
		}
	}}
}

// documentSheets are the tabs of a workbook with several sheets.
func documentSheets(cx *core.Scope, book *xlsx.State) core.Node {
	names := core.NewMemoFunc(cx, book.Sheets, slices.Equal)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		var tabs []ui.Option[int]
		for i, name := range names.Get() {
			tabs = append(tabs, ui.Option[int]{Value: i, Label: name, TestID: "document-sheet-" + name})
		}
		if len(tabs) < 2 {
			return nil
		}
		return core.Scroll{
			Horizontal: true,
			Style:      core.Style{FlexShrink: core.NoShrink, Padding: core.Symmetric(4, 10), Borders: core.Edges{Top: 1}},
			Children:   []core.Node{motion.Tabs[int]{TestID: "document-sheets", LabelFunc: func() string { return locales.OfficeSheets(cx) }, Options: tabs, Value: book.Current, OnChange: book.GoTo, Size: ui.SizeSmall}},
		}
	})
}

// documentStatus covers the viewer while it has no pages to show: it loads, asks for the password or says why the document does not open.
func documentStatus(cx *core.Scope, doc viewer.State, file string, retry core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	cover := func(children ...core.Node) core.Node {
		return core.View{
			Style:     core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10, Padding: core.All(24)},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Background()} },
			Children:  children,
		}
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch doc.Status() {
		case viewer.Loading:
			return cover(ui.Spinner{})
		case viewer.Failed:
			err := doc.Err()
			more := []core.Node{}
			// Another try helps only when the file did not arrive.
			if retry != nil && !errors.Is(err, viewer.ErrInvalid) && !errors.Is(err, viewer.ErrTooLarge) && !errors.Is(err, viewer.ErrUnsupported) {
				more = append(more, retry)
			}
			return cover(mediaNotice(cx, lucide.FileText, func() string { return documentProblem(cx, err) }, more...))
		case viewer.Locked:
			unlocker, ok := doc.(viewer.Unlocker)
			if !ok {
				return nil
			}
			wrong := errors.Is(doc.Err(), viewer.ErrWrongPassword)
			password := core.NewSignal(cx, "")
			message := func() string {
				if wrong {
					return locales.DocumentWrongPassword(cx)
				}
				return locales.DocumentNeedsPassword(cx)
			}
			return cover(
				theme.Icon(lucide.FileLock, 24, colors.Muted),
				core.Text{TestID: "document-locked", ContentFunc: message, LiveRegion: core.LiveRegionPolite, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Muted)},
				motion.Input{
					TestID:         "document-password",
					Masked:         true,
					AutoFocus:      true,
					Value:          password.Get,
					OnChange:       password.Set,
					OnSubmit:       unlocker.Unlock,
					SubmitBehavior: core.SubmitBehaviorSubmit,
					LabelFunc:      func() string { return locales.RemoteDesktopUnlockPassword(cx) },
					Style:          core.Style{Width: core.Pt(240)},
				},
				motion.Action{
					TestID:   "document-unlock",
					TextFunc: func() string { return locales.RemoteDesktopUnlock(cx) },
					Variant:  ui.ButtonPrimary,
					Size:     ui.SizeSmall,
					Disabled: func() bool { return password.Get() == "" },
					OnPress:  func() { unlocker.Unlock(password.GetUntracked()) },
				},
			)
		}
		return nil
	})
}

func documentProblem(cx *core.Scope, err error) string {
	switch {
	case errors.Is(err, viewer.ErrTooLarge):
		return locales.DocumentTooLarge(cx)
	case errors.Is(err, viewer.ErrEncrypted):
		return locales.OfficeProtected(cx)
	case errors.Is(err, viewer.ErrInvalid):
		return locales.DocumentDamaged(cx)
	}
	return locales.MediaFailed(cx)
}

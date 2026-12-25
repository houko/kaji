package modals

import (
	"maps"
	"path"
	"strconv"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// openContentMatch closes the search and opens the file of m at its line, with the first match selected.
func openContentMatch(app *state.AppState, m protocol.FileContentMatch) {
	length := 0
	if len(m.Ranges) > 0 {
		length = len(utf16.Encode([]rune(m.Text[m.Ranges[0][0]:m.Ranges[0][1]])))
	}
	app.ContentSearch.Open.Set(false)
	app.ActiveNav.Set(state.NavWorkspace)
	app.OpenFileAt(m.Path, m.Line, m.Column, length)
}

// contentSearchCounts counts the matching lines of each file.
func contentSearchCounts(cx *core.Scope, cs *state.ContentSearchState) *core.Memo[map[string]int] {
	return core.NewMemoFunc(cx, func() map[string]int {
		counts := map[string]int{}
		for _, m := range cs.Result.Get().Matches {
			counts[m.Path]++
		}
		return counts
	}, maps.Equal)
}

// contentSearchEmpty is what stands where no line matches (tracked).
func contentSearchEmpty(cx *core.Scope, app *state.AppState) string {
	switch {
	case app.SelectedWorkspace() == nil:
		return locales.ContentSearchNoWorkspace(cx)
	case app.ContentSearch.Query.Get() == "":
		return locales.ContentSearchHint(cx)
	}
	return locales.ContentSearchNoResults(cx)
}

// contentSearchStatus is how the search stands: progress, the regular expression fallback, which warns, or how many lines matched in how many files (tracked).
func contentSearchStatus(cx *core.Scope, cs *state.ContentSearchState, files int) (text string, warns bool) {
	res := cs.Result.Get()
	switch {
	case cs.Query.Get() == "" || cs.Error.Get() != "":
		return "", false
	case cs.Searching.Get():
		return locales.ContentSearchSearching(cx), false
	case res.RegexError != "":
		return locales.ContentSearchInvalidRegex(cx), true
	case len(res.Matches) == 0:
		return "", false
	case res.Truncated:
		return locales.ContentSearchSummaryTruncated(cx, len(res.Matches), files), false
	}
	return locales.ContentSearchSummary(cx, len(res.Matches), files), false
}

// contentSearchDialog searches the text of every file in the selected workspace (T3 Code ProjectContentSearchDialog): case, whole-word and regular expression toggles beside the query, matching lines grouped under their files with the matches highlighted, Up and Down to move and Return to open the file at the line.
func contentSearchDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return contentSearchSheet(cx, app)
	}
	cs := app.ContentSearch
	colors := ui.ColorsOf(cx)
	result := cs.Result.Get
	match := func(id string) (protocol.FileContentMatch, bool) {
		i, err := strconv.Atoi(id)
		if ms := result().Matches; err == nil && i >= 0 && i < len(ms) {
			return ms[i], true
		}
		return protocol.FileContentMatch{}, false
	}
	open := func(id string) {
		var m protocol.FileContentMatch
		ok := false
		cx.Untrack(func() { m, ok = match(id) })
		if ok {
			openContentMatch(app, m)
		}
	}

	items := func() []base.CommandItem {
		ms := result().Matches
		out := make([]base.CommandItem, len(ms))
		for i, m := range ms {
			out[i] = base.CommandItem{ID: strconv.Itoa(i), Label: m.Text, Group: m.Path}
		}
		return out
	}
	fileCounts := contentSearchCounts(cx, cs)

	toggle := func(id string, icon func() *core.SVG, label string, on func(state.ContentSearchOptions) bool, flip func(*state.ContentSearchOptions)) core.Node {
		return motion.ToggleButton{
			TestID:   "content-search-" + id,
			Icon:     icon,
			Label:    label,
			On:       func() bool { return on(cs.Options.Get()) },
			OnChange: func(bool) { cs.UpdateOptions(flip) },
		}
	}
	toggles := core.View{
		Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.NoShrink},
		Children: []core.Node{
			toggle("case", lucide.CaseSensitive, locales.ContentSearchMatchCase(cx),
				func(o state.ContentSearchOptions) bool { return o.CaseSensitive },
				func(o *state.ContentSearchOptions) { o.CaseSensitive = !o.CaseSensitive }),
			toggle("word", lucide.WholeWord, locales.ContentSearchWholeWord(cx),
				func(o state.ContentSearchOptions) bool { return o.WholeWord },
				func(o *state.ContentSearchOptions) { o.WholeWord = !o.WholeWord }),
			toggle("regex", lucide.Regex, locales.ContentSearchRegex(cx),
				func(o state.ContentSearchOptions) bool { return o.Regex },
				func(o *state.ContentSearchOptions) { o.Regex = !o.Regex }),
		},
	}

	message := func(text func() string) core.Node {
		return core.View{
			Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.All(16), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			Children: []core.Node{
				core.Text{ContentFunc: text, LiveRegion: core.LiveRegionPolite, Style: ui.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter}), StyleFunc: theme.Colored(colors.Muted)},
			},
		}
	}
	empty := message(func() string { return contentSearchEmpty(cx, app) })

	// The status line under the results.
	status := func() (string, bool) { return contentSearchStatus(cx, cs, len(fileCounts.Get())) }
	footer := core.Show{
		When: func() bool { text, _ := status(); return text != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "content-search-status",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 18), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { text, _ := status(); return text },
						LiveRegion:  core.LiveRegionPolite,
						MaxLines:    1,
						Style:       ui.TypeCaption,
						StyleFunc: func() core.Style {
							if _, warn := status(); warn {
								return core.Style{Color: colors.Danger()}
							}
							return core.Style{Color: colors.Muted()}
						},
					},
				},
			}
		},
	}

	renderGroup := func(g base.CommandGroup) core.Node {
		dir := path.Dir(g.Heading)
		children := []core.Node{
			theme.Icon(lucide.FileCode, 13, colors.Muted),
			core.Text{Content: path.Base(g.Heading), MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontWeight: core.FontWeightSemibold, FlexShrink: core.NoShrink}), StyleFunc: theme.Colored(colors.Text)},
		}
		if dir != "." {
			children = append(children, core.Text{Content: dir, MaxLines: 1, EllipsizeMode: core.EllipsizeHead, Style: ui.TypeCaption.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), StyleFunc: theme.Colored(colors.Muted)})
		}
		children = append(children,
			core.View{Style: core.Style{FlexGrow: 1}},
			motion.Badge{TextFunc: func() string { return strconv.Itoa(fileCounts.Get()[g.Heading]) }},
		)
		return core.View{
			TestID:   "content-search-file-" + g.Heading,
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
			Children: children,
		}
	}

	markStyle := func() core.Style {
		return core.Style{Background: ui.Alpha(colors.Accent(), 0.28), CornerRadius: 3, Color: colors.Text()}
	}
	renderItem := func(e base.CommandEntry) core.Node {
		m, ok := match(e.ID)
		if !ok {
			return nil
		}
		return core.View{
			TestID: "content-search-match-" + m.Path + "-" + strconv.Itoa(m.Line),
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			Children: []core.Node{
				core.Text{Content: strconv.Itoa(m.Line), MaxLines: 1, Style: ui.TypeCode.Merge(core.Style{Width: core.Pt(40), FlexShrink: core.NoShrink, TextAlign: core.TextAlignRight}), StyleFunc: theme.Colored(colors.Faint)},
				core.Text{Spans: highlightedLineWithMark(m, markStyle), MaxLines: 1, Style: ui.TypeCode.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), StyleFunc: theme.Colored(colors.Text)},
			},
		}
	}

	// A base.Command inside ui.Dialog rather than ui.Command: ui.Command always sets Pending, so its Loading replaces the rows with LoadingText (nsgo ui/command.go:112), while each keystroke here searches again and the previous query's matches stay listed until the new ones arrive.
	command := base.Command{
		TestID:        "content-search-palette",
		Items:         items,
		NoFilter:      true,
		Query:         func() *string { q := cs.Query.Get(); return &q },
		OnQueryChange: cs.SetQuery,
		Placeholder:   locales.ContentSearchPlaceholder(cx),
		SearchLabel:   locales.ContentSearchTitle(cx),
		Label:         locales.ContentSearchTitle(cx),
		AutoFocus:     true,
		Loading:       cs.Searching.Get,
		Error:         cs.Error.Get,
		RenderError:   func(text string) core.Node { return message(func() string { return text }) },
		Empty:         empty,
		Footer:        footer,
		OnSelect:      open,
		OnCancel:      func() { cs.Open.Set(false) },
		RenderItem:    renderItem,
		RenderGroup:   renderGroup,
		NoSeparator:   true,
		Style:         core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Height: core.Pt(480)},
		SearchBarStyle: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(14, 18), FlexShrink: core.NoShrink, Borders: core.Edges{Bottom: 1},
		},
		SearchBarStyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		SearchPrefix:       theme.Icon(lucide.TextSearch, 18, colors.Muted),
		SearchSuffix:       toggles,
		SearchField: func(in core.Input) core.Node {
			in.TestID = "content-search-input"
			in.Style = in.Style.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FontSize: 15, Padding: core.All(0), BorderWidth: 0, Background: core.Transparent})
			in.StyleFunc = func() core.Style {
				return core.Style{Color: colors.Text(), PlaceholderColor: colors.Faint(), CaretColor: colors.Accent(), SelectionColor: cx.Palette().Selection}
			}
			return in
		},
		ListStyle: core.Style{FlexGrow: 1, Padding: core.Edges{Top: 6, Right: 8, Bottom: 8, Left: 8}},
		ItemStyle: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 10), CornerRadius: ui.RadiusControl},
		ItemStyleFunc: func() core.Style {
			return core.Style{Focus: &core.Style{Background: ui.Alpha(colors.Text(), 0.1)}}
		},
		GroupStyle: core.Style{Padding: core.Edges{Top: 10, Right: 10, Bottom: 4, Left: 10}},
	}

	style := core.Style{}
	if !ui.Touch(cx) {
		style = core.Style{Width: core.Pt(760)}
	}
	return motion.Dialog{
		TestID:       "content-search-dialog",
		Open:         cs.Open.Get,
		OnOpenChange: func(open bool, _ base.Reason) { cs.Open.Set(open) },
		Bare:         true,
		Style:        style,
		LabelFunc:    func() string { return locales.ContentSearchTitle(cx) },
		Children:     []core.Node{command},
	}
}

// highlightedLine splits a match's text into spans, its matched ranges marked and its indentation left out (T3 Code HighlightedSearchLine).
func highlightedLine(cx *core.Scope, m protocol.FileContentMatch) []core.Span {
	if len(m.Ranges) == 0 {
		return highlightedLineWithMark(m, nil)
	}
	colors := ui.ColorsOf(cx)
	return highlightedLineWithMark(m, func() core.Style {
		return core.Style{Background: ui.Alpha(colors.Accent(), 0.28), CornerRadius: 3, Color: colors.Text()}
	})
}

func highlightedLineWithMark(m protocol.FileContentMatch, mark func() core.Style) []core.Span {
	text := m.Text
	at := 0
	for at < len(text) && (text[at] == ' ' || text[at] == '\t') {
		at++
	}
	if len(m.Ranges) == 0 {
		if at >= len(text) {
			return nil
		}
		return []core.Span{{Content: text[at:]}}
	}
	at = min(at, m.Ranges[0][0])
	// Count exact output spans so we never over-allocate large core.Span values.
	nSpans := 0
	cur := at
	for _, r := range m.Ranges {
		if r[0] < cur || r[1] > len(text) {
			continue
		}
		if r[0] > cur {
			nSpans++
		}
		nSpans++
		cur = r[1]
	}
	if cur < len(text) {
		nSpans++
	}
	if nSpans == 0 {
		return nil
	}
	spans := make([]core.Span, 0, nSpans)
	for _, r := range m.Ranges {
		if r[0] < at || r[1] > len(text) {
			continue
		}
		if r[0] > at {
			spans = append(spans, core.Span{Content: text[at:r[0]]})
		}
		spans = append(spans, core.Span{Content: text[r[0]:r[1]], StyleFunc: mark})
		at = r[1]
	}
	if at < len(text) {
		spans = append(spans, core.Span{Content: text[at:]})
	}
	return spans
}

package forms

import (
	"maps"
	"unicode/utf16"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OpenContentMatch closes the search and opens the file of m at its line, with the first match selected.
func OpenContentMatch(app *state.AppState, m protocol.FileContentMatch) {
	length := 0
	if len(m.Ranges) > 0 {
		length = len(utf16.Encode([]rune(m.Text[m.Ranges[0][0]:m.Ranges[0][1]])))
	}
	app.ContentSearch.Open.Set(false)
	app.ActiveNav.Set(state.NavWorkspace)
	app.OpenFileAt(m.Path, m.Line, m.Column, length)
}

// ContentSearchCounts counts the matching lines of each file.
func ContentSearchCounts(cx *core.Scope, cs *state.ContentSearchState) *core.Memo[map[string]int] {
	return core.NewMemoFunc(cx, func() map[string]int {
		counts := map[string]int{}
		for _, m := range cs.Result.Get().Matches {
			counts[m.Path]++
		}
		return counts
	}, maps.Equal)
}

// ContentSearchEmpty is what stands where no line matches (tracked).
func ContentSearchEmpty(cx *core.Scope, app *state.AppState) string {
	switch {
	case app.SelectedWorkspace() == nil:
		return locales.ContentSearchNoWorkspace(cx)
	case app.ContentSearch.Query.Get() == "":
		return locales.ContentSearchHint(cx)
	}
	return locales.ContentSearchNoResults(cx)
}

// ContentSearchStatus is how the search stands: progress, the regular expression fallback, which warns, or how many lines matched in how many files (tracked).
func ContentSearchStatus(cx *core.Scope, cs *state.ContentSearchState, files int) (text string, warns bool) {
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

// HighlightedLine splits a match's text into spans, its matched ranges marked and its indentation left out (T3 Code HighlightedSearchLine).
func HighlightedLine(cx *core.Scope, m protocol.FileContentMatch) []core.Span {
	if len(m.Ranges) == 0 {
		return HighlightedLineWithMark(m, nil)
	}
	colors := ui.ColorsOf(cx)
	return HighlightedLineWithMark(m, func() core.Style {
		return core.Style{Background: ui.Alpha(colors.Accent(), 0.28), CornerRadius: 3, Color: colors.Text()}
	})
}

func HighlightedLineWithMark(m protocol.FileContentMatch, mark func() core.Style) []core.Span {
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

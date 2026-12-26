package sheets

import (
	"path"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ContentSearchSheet searches the text of the workspace's files on a phone: the lines that match under the name of their file.
func ContentSearchSheet(cx *core.Scope, app *state.AppState) core.Node {
	cs := app.ContentSearch
	type file struct {
		path    string
		matches []protocol.FileContentMatch
	}
	return phone.Sheet{TestID: "content-search-dialog", Open: cs.Open.Get, OnClose: func() { cs.Open.Set(false) }, Title: func() string { return locales.ContentSearchTitle(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		counts := formdata.ContentSearchCounts(cx, cs)
		files := core.NewMemoFunc(cx, func() []file {
			var out []file
			at := map[string]int{}
			for _, m := range cs.Result.Get().Matches {
				i, ok := at[m.Path]
				if !ok {
					i = len(out)
					at[m.Path] = i
					out = append(out, file{path: m.Path})
				}
				out[i].matches = append(out[i].matches, m)
			}
			return out
		}, nil).Get
		status := func() (string, bool) { return formdata.ContentSearchStatus(cx, cs, len(counts.Get())) }
		option := func(id string, icon phone.Icon, label func(*core.Scope) string, on func(*state.ContentSearchOptions) *bool) core.Node {
			set := func() bool { o := cs.Options.Get(); return *on(&o) }
			return contentSearchOption(cx, "content-search-"+id, icon, func() string { return label(cx) }, set, func() {
				cs.UpdateOptions(func(o *state.ContentSearchOptions) { *on(o) = !*on(o) })
			})
		}
		return searchBody(cx, "content-search-palette",
			phone.FilterField(cx, "content-search-input", cs.Query.Get, cs.SetQuery, func() string { return locales.ContentSearchPlaceholder(cx) }, func() { cs.SetQuery("") }),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 4}}, Children: []core.Node{
				core.View{TestID: "content-search-status", Style: phone.Grow, Children: []core.Node{
					core.Text{ContentFunc: func() string { text, _ := status(); return text }, LiveRegion: core.LiveRegionPolite, MaxLines: 2, Style: phone.TypeMeta, StyleFunc: func() core.Style {
						if _, warns := status(); warns {
							return core.Style{Color: colors.Danger()}
						}
						return core.Style{Color: colors.Muted()}
					}},
				}},
				option("case", lucide.CaseSensitive, locales.ContentSearchMatchCase, func(o *state.ContentSearchOptions) *bool { return &o.CaseSensitive }),
				option("word", lucide.WholeWord, locales.ContentSearchWholeWord, func(o *state.ContentSearchOptions) *bool { return &o.WholeWord }),
				option("regex", lucide.Regex, locales.ContentSearchRegex, func(o *state.ContentSearchOptions) *bool { return &o.Regex }),
			}},
			core.Show{When: func() bool { return len(files()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return searchLine(cx, cs.Searching.Get, func() string {
					if err := cs.Error.Get(); err != "" {
						return err
					}
					return formdata.ContentSearchEmpty(cx, app)
				})
			}},
			core.Each(files, func(f file) string { return f.path }, func(cx *core.Scope, f func() file, _ func() int) core.Node {
				return core.View{Children: []core.Node{
					contentSearchFile(cx, f().path, func() string { return strconv.Itoa(len(f().matches)) }),
					core.Each(func() []protocol.FileContentMatch { return f().matches }, func(m protocol.FileContentMatch) string { return strconv.Itoa(m.Line) + ":" + strconv.Itoa(m.Column) }, func(cx *core.Scope, item func() protocol.FileContentMatch, _ func() int) core.Node {
						return contentMatchRow(cx, app, item)
					}),
				}}
			}),
		)
	})}}
}

// contentSearchOption is a switch of the search, filled while it is on.
func contentSearchOption(cx *core.Scope, id string, icon phone.Icon, label func() string, on func() bool, flip func()) core.Node {
	colors := phone.ColorsOf(cx)
	return base.Button{TestID: id, LabelFunc: label, Selected: on, OnPress: func(core.PressEvent) { cx.PlayHaptic(core.HapticSelection); flip() },
		Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}.Merge(phone.Rounded(phone.RadiusButton)),
		StyleFunc: func() core.Style {
			s := phone.Pressed(cx)()
			if on() {
				s.Background = colors.ChipFill()
			}
			return s
		},
		Children: []core.Node{theme.Icon(icon, 22, func() core.Color {
			if on() {
				return colors.AccentText()
			}
			return colors.Muted()
		})}}
}

// contentSearchFile names the file the lines under it are in. A long folder loses its beginning.
func contentSearchFile(cx *core.Scope, file string, count func() string) core.Node {
	colors := phone.ColorsOf(cx)
	kids := []core.Node{core.Text{Role: core.RoleHeader, Content: path.Base(file), MaxLines: 1, Style: phone.TypeSection.Merge(core.Style{FlexShrink: core.Shrink(1)}), StyleFunc: theme.Colored(colors.Text)}}
	if dir := path.Dir(file); dir != "." {
		kids = append(kids, core.Text{Content: dir, MaxLines: 1, EllipsizeMode: core.EllipsizeHead, Style: phone.TypeMeta.Merge(phone.Grow), StyleFunc: theme.Colored(colors.Faint)})
	}
	kids = append(kids, phone.Label(count, phone.TypeMeta, colors.Faint, 1))
	return core.View{TestID: "content-search-file-" + file, Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 8, MinHeight: core.Pt(40), Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 6}}, Children: kids}
}

// contentMatchRow is a line that matches, which opens its file there.
func contentMatchRow(cx *core.Scope, app *state.AppState, item func() protocol.FileContentMatch) core.Node {
	colors := phone.ColorsOf(cx)
	m := item()
	return base.Button{TestID: "content-search-match-" + m.Path + "-" + strconv.Itoa(m.Line), LabelFunc: func() string { return strconv.Itoa(item().Line) + ", " + item().Text }, OnPress: func(core.PressEvent) { formdata.OpenContentMatch(app, core.Untracked(cx, item)) },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(4, phone.Inset)},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(-2)}
		},
		Children: []core.Node{
			core.Text{ContentFunc: func() string { return strconv.Itoa(item().Line) }, MaxLines: 1, Style: phone.TypeMonoLine.Merge(core.Style{MinWidth: core.Pt(28), FlexShrink: core.NoShrink, TextAlign: core.TextAlignEnd}), StyleFunc: theme.Colored(colors.Faint)},
			core.Dynamic(func(cx *core.Scope) core.Node {
				return core.Text{Spans: formdata.HighlightedLine(cx, item()), MaxLines: 1, Style: phone.TypeMonoName.Merge(phone.Grow), StyleFunc: theme.Colored(colors.Text)}
			}),
		}}
}

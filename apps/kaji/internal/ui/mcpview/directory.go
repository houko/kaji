package mcpview

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// finder is a search of the directory of MCP servers. It outlives the form that a result opens, so that cancelling there leads back to the results.
type finder struct {
	app     *state.AppState
	query   *core.Signal[string]
	entries *core.Signal[[]protocol.McpDirectoryEntry]
	next    *core.Signal[string]
	busy    *core.Signal[bool]
	// message says why there are no results; searched is the text they belong to.
	message  *core.Signal[string]
	searched string
	// latest tells the answer that is still wanted from older ones.
	latest int
}

func newFinder(cx *core.Scope, app *state.AppState) *finder {
	return &finder{app: app, query: core.NewSignal(cx, ""), entries: core.NewSignalFunc(cx, []protocol.McpDirectoryEntry(nil), nil), next: core.NewSignal(cx, ""), busy: core.NewSignal(cx, false), message: core.NewSignal(cx, "")}
}

func (f *finder) reset() {
	f.latest++
	f.query.Set("")
	f.entries.Set(nil)
	f.next.Set("")
	f.busy.Set(false)
	f.message.Set("")
}

func (f *finder) search() {
	q := strings.TrimSpace(f.query.GetUntracked())
	f.entries.Set(nil)
	f.next.Set("")
	if utf8.RuneCountInString(q) < protocol.MinMcpDirectoryQuery {
		f.latest++
		f.busy.Set(false)
		f.message.Set(locales.McpFindShort(f.app.Scope, strconv.Itoa(protocol.MinMcpDirectoryQuery)))
		return
	}
	f.searched = q
	f.ask("")
}

func (f *finder) more() { f.ask(f.next.GetUntracked()) }

func (f *finder) ask(cursor string) {
	f.latest++
	asked := f.latest
	f.message.Set("")
	f.busy.Set(true)
	f.app.SearchMcpDirectory(f.searched, cursor, func(res protocol.McpDirectorySearchResponse, err error) {
		if asked != f.latest {
			return
		}
		f.busy.Set(false)
		if err != nil {
			f.message.Set(err.Error())
			return
		}
		prev := f.entries.GetUntracked()
		all := make([]protocol.McpDirectoryEntry, len(prev), len(prev)+len(res.Entries))
		copy(all, prev)
		seen := make(map[string]struct{}, len(prev)+len(res.Entries))
		for i := range all {
			seen[all[i].Name] = struct{}{}
		}
		for _, e := range res.Entries {
			if _, exists := seen[e.Name]; !exists {
				seen[e.Name] = struct{}{}
				all = append(all, e)
			}
		}
		f.entries.Set(all)
		f.next.Set(res.NextCursor)
		if len(all) == 0 {
			f.message.Set(locales.McpFindNone(f.app.Scope))
		}
	})
}

// render shows the search and its results. use opens the form for a result.
func (f *finder) render(cx *core.Scope, testID string, closeFinder func(), use func(protocol.McpDirectoryEntry, protocol.McpDirectoryOption)) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Group{
		core.View{
			TestID: testID + "-finder",
			Style:  core.Style{Padding: core.Symmetric(10, 12), Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)}, Children: []core.Node{motion.Input{
							TestID:          testID + "-query",
							Value:           f.query.Get,
							OnChange:        f.query.Set,
							OnSubmit:        func(string) { f.search() },
							AutoFocus:       true,
							NoAutoCorrect:   true,
							AutoCapitalize:  core.AutoCapitalizeNone,
							PlaceholderFunc: func() string { return locales.McpFindPlaceholder(cx) },
							LabelFunc:       func() string { return locales.McpFindPlaceholder(cx) },
						}}},
						motion.Action{
							TestID:   testID + "-search",
							TextFunc: func() string { return locales.SidebarSearch(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return f.busy.Get() || strings.TrimSpace(f.query.Get()) == "" },
							OnPress:  f.search,
						},
						motion.IconButton{
							TestID:    testID + "-close",
							Icon:      lucide.X,
							Size:      24,
							LabelFunc: func() string { return locales.ActionClose(cx) },
							OnPress:   closeFinder,
						},
					},
				},
				theme.Textf(func() string { return locales.McpFindSource(cx) }, 12, ui.Regular, colors.Muted),
			},
		},
		core.Each(f.entries.Get, func(e protocol.McpDirectoryEntry) string { return e.Name },
			func(cx *core.Scope, item func() protocol.McpDirectoryEntry, _ func() int) core.Node {
				return result(cx, testID+"-found-"+item().Name, item(), use)
			}),
		core.Show{
			When: func() bool { return f.message.Get() != "" },
			Then: func(*core.Scope) core.Node {
				return motion.FormRow{TestID: testID + "-message", Icon: lucide.Info, TitleFunc: f.message.Get}
			},
		},
		core.Show{
			When: f.busy.Get,
			Then: func(*core.Scope) core.Node {
				return core.View{TestID: testID + "-searching", Style: core.Style{AlignItems: core.AlignCenter, Padding: core.Symmetric(12, 12)}, Children: []core.Node{ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Muted}}}
			},
		},
		core.Show{
			When: func() bool { return f.next.Get() != "" && !f.busy.Get() },
			Then: func(cx *core.Scope) core.Node {
				return motion.FormRow{TestID: testID + "-more", Icon: lucide.ChevronDown, TitleFunc: func() string { return locales.ShellShowMore(cx) }, OnPress: f.more}
			},
		},
	}
}

// entryTitle is what an entry calls itself, or its name without the publisher.
func entryTitle(e protocol.McpDirectoryEntry) string {
	if e.Title != "" {
		return e.Title
	}
	return e.Name[strings.LastIndexByte(e.Name, '/')+1:]
}

// website is a button that opens the web page of an entry and shows its address.
func website(cx *core.Scope, testID, address string) core.Node {
	return motion.Action{
		TestID:  testID,
		Text:    strings.TrimPrefix(address, "https://"),
		Variant: ui.ButtonGhost,
		Size:    ui.SizeSmall,
		OnPress: func() { cx.OpenURL(address, nil) },
	}
}

// result is one server of the directory: who published it, what it says of itself, and each way to use it with the whole command or address.
func result(cx *core.Scope, testID string, e protocol.McpDirectoryEntry, use func(protocol.McpDirectoryEntry, protocol.McpDirectoryOption)) core.Node {
	colors := ui.ColorsOf(cx)
	wrap := func(t core.Text) core.Text {
		t.Style.FlexShrink = core.Shrink(1)
		return t
	}
	head := []core.Node{wrap(theme.Text(entryTitle(e), 13, ui.Semibold, colors.Text)), theme.Text(e.Version, 12, ui.Regular, colors.Muted)}
	if e.Deprecated {
		head = append(head, motion.Badge{TestID: testID + "-deprecated", TextFunc: func() string { return locales.McpFindDeprecated(cx) }, Variant: ui.BadgeNeutral})
	}
	rows := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: head}}
	name := theme.Text(e.Name, 12, ui.Regular, colors.Muted)
	name.Style.FontFamily = ui.Mono
	rows = append(rows, name)
	if e.Description != "" {
		rows = append(rows, theme.Text(e.Description, 12, ui.Regular, colors.Text))
	}
	for i, o := range e.Options {
		target := wrap(theme.Text(state.McpTarget(o.Config), 12, ui.Regular, colors.Text))
		target.Style.FontFamily, target.Style.FlexGrow, target.Style.FlexBasis = ui.Mono, 1, core.Pt(0)
		rows = append(rows, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{target, motion.Action{
				TestID:   testID + "-use-" + strconv.Itoa(i),
				TextFunc: func() string { return locales.McpFindUse(cx) },
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress:  func() { use(e, o) },
			}},
		})
	}
	if len(e.Options) == 0 {
		rows = append(rows, theme.Textf(func() string { return locales.McpFindUnsupported(cx) }, 12, ui.Regular, colors.Muted))
	}
	if e.Website != "" {
		rows = append(rows, core.View{Style: core.Style{AlignItems: core.AlignStart}, Children: []core.Node{website(cx, testID+"-website", e.Website)}})
	}
	return core.View{TestID: testID, Style: core.Style{Padding: core.Symmetric(10, 12), Gap: 4}, Children: rows}
}

// inputField asks for one value of a server of the directory. A secret starts empty, whatever the entry says.
func inputField(cx *core.Scope, testID string, in protocol.McpDirectoryInput, value func() string, set func(string), submit func()) core.Node {
	colors := ui.ColorsOf(cx)
	label := func() string {
		if in.Required {
			return in.Name
		}
		return locales.McpInputOptional(cx, in.Name)
	}
	children := []core.Node{theme.Textf(label, 12, ui.Medium, colors.Muted)}
	if in.Description != "" {
		children = append(children, theme.Text(in.Description, 12, ui.Regular, colors.Muted))
	}
	choicesPlaceholder := ""
	if !in.Secret && len(in.Choices) > 0 {
		choicesPlaceholder = strings.Join(in.Choices, " | ")
	}
	return core.View{Style: core.Style{Gap: 4}, Children: append(children, motion.Input{
		TestID:         testID + "-input-" + in.Name,
		Value:          value,
		OnChange:       set,
		OnSubmit:       func(string) { submit() },
		Masked:         in.Secret,
		NoAutoCorrect:  true,
		AutoCapitalize: core.AutoCapitalizeNone,
		Style:          core.Style{FontFamily: ui.Mono},
		PlaceholderFunc: func() string {
			switch {
			case in.Secret:
				return locales.McpInputSecret(cx)
			case choicesPlaceholder != "":
				return choicesPlaceholder
			}
			return in.Hint
		},
		LabelFunc: label,
	})}
}

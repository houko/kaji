package modals

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatSearchKindLabel names what a chat search match matched.
func chatSearchKindLabel(cx *core.Scope, kind string) string {
	switch kind {
	case protocol.SearchKindTitle:
		return locales.SearchChatsKindTitle(cx)
	case protocol.SearchKindTool:
		return locales.SearchChatsKindTool(cx)
	case protocol.SearchKindFile:
		return locales.SearchChatsKindFile(cx)
	}
	return locales.SearchChatsKindMessage(cx)
}

// chatSearchHints shows, under the chat search input, completions for the field being typed and the query parts the parser could not use.
func chatSearchHints(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	suggestions, warnings := formdata.ChatSearchParts(cx, app)
	return core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(suggestions.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "chat-search-suggestions",
						Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
						Children: []core.Node{
							core.Each(suggestions.Get,
								func(s formdata.ChatSearchSuggestion) string { return s.Label },
								func(cx *core.Scope, item func() formdata.ChatSearchSuggestion, _ func() int) core.Node {
									s := item()
									return motion.Action{
										TestID:  "chat-search-suggest-" + s.Label,
										Text:    s.Label,
										Variant: ui.ButtonOutline,
										Size:    ui.SizeSmall,
										OnPress: func() { app.SearchChats(s.Query) },
									}
								}),
						},
					}
				},
			},
			core.Each(warnings.Get,
				func(w protocol.SearchWarning) string { return string(w.Code) + ":" + w.Token },
				func(cx *core.Scope, item func() protocol.SearchWarning, _ func() int) core.Node {
					w := item()
					return core.View{
						TestID: "chat-search-warning-" + w.Token,
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							theme.Icon(lucide.TriangleAlert, 12, colors.Warn),
							core.Text{
								Content:    formdata.ChatSearchWarning(cx, w),
								LiveRegion: core.LiveRegionPolite,
								MaxLines:   2,
								Style:      ui.TypeCaption,
								StyleFunc:  theme.Colored(colors.Muted),
							},
						},
					}
				}),
		},
	}
}

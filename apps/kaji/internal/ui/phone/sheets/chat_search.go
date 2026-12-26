package sheets

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ChatSearchSheet finds a conversation on a phone. The fields a query can have only show once one is being typed.
func ChatSearchSheet(cx *core.Scope, app *state.AppState) core.Node {
	return phone.Sheet{TestID: "chat-search-dialog", Open: app.ChatSearchOpen.Get, OnClose: func() { app.ChatSearchOpen.Set(false) }, Title: func() string { return locales.SearchChatsTitle(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		places := core.NewMemoFunc(cx, func() map[string]string {
			projects := app.Projects.Get()
			projNames := make(map[string]string, len(projects))
			for _, p := range projects {
				projNames[p.ID] = p.Name
			}
			workspaces := app.Workspaces.Get()
			out := make(map[string]string, len(workspaces))
			for _, w := range workspaces {
				out[w.ID] = cmp.Or(projNames[w.ProjectID], w.Title)
			}
			return out
		}, nil)
		return searchBody(cx, "",
			phone.FilterField(cx, "chat-search-input", app.ChatSearchQuery.Get, app.SearchChats, func() string { return locales.SidebarSearch(cx) }, func() { app.SearchChats("") }),
			chatSearchHintsPhone(cx, app),
			core.Show{When: func() bool { return len(app.ChatSearchResults.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return searchLine(cx, app.ChatSearching.Get, func() string {
					if strings.TrimSpace(app.ChatSearchQuery.Get()) == "" {
						return locales.SearchChatsEmpty(cx)
					}
					return locales.SearchChatsNoMatches(cx)
				})
			}},
			core.Each(app.ChatSearchResults.Get, func(m protocol.ChatSearchMatch) string {
				return fmt.Sprintf("%s:%d:%s:%s", m.SessionID, m.Sequence, m.MatchKind, m.Path)
			}, func(cx *core.Scope, item func() protocol.ChatSearchMatch, _ func() int) core.Node {
				return chatMatchRow(cx, app, places.Get, item)
			}),
		)
	})}}
}

// chatMatchRow is a match: its conversation, the project that belongs to, and the line that matched unless that is the conversation's title.
func chatMatchRow(cx *core.Scope, app *state.AppState, places func() map[string]string, item func() protocol.ChatSearchMatch) core.Node {
	colors := phone.ColorsOf(cx)
	m := item()
	place := func() string { return places()[item().WorkspaceID] }
	line := func() string {
		if item().MatchKind == protocol.SearchKindTitle {
			return ""
		}
		return strings.Join(strings.Fields(item().Snippet), " ")
	}
	shown := func(text func() string, tint func() core.Color, lines int) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(text, phone.TypeBody, tint, lines) }}
	}
	return searchRow{TestID: "chat-search-result-" + m.SessionID + "-" + strconv.FormatInt(m.Sequence, 10),
		Mark:   theme.ProviderMark{Provider: m.Provider, Extends: app.ProviderExtends(m.Provider), Size: 20},
		Title:  func() string { return item().SessionTitle },
		Aside:  func() string { return formdata.SearchDate(cx, item().Timestamp) },
		Lines:  []core.Node{shown(place, colors.Faint, 1), shown(line, colors.Muted, 2)},
		Detail: func() string { return strings.Trim(place()+", "+line(), ", ") },
		OnPress: func() {
			formdata.OpenChatMatch(app, core.Untracked(cx, item))
		}}
}

// chatSearchHintsPhone completes the field being typed, and says which parts of the query are not used.
func chatSearchHintsPhone(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	suggestions, warnings := formdata.ChatSearchParts(cx, app)
	return core.Group{
		core.Show{When: func() bool { return len(suggestions.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "chat-search-suggestions", Style: core.Style{Padding: core.Symmetric(4, phone.Inset)}, Children: []core.Node{phone.Buttons(
				core.Each(suggestions.Get, func(s formdata.ChatSearchSuggestion) string { return s.Label }, func(cx *core.Scope, item func() formdata.ChatSearchSuggestion, _ func() int) core.Node {
					return phone.Button{TestID: "chat-search-suggest-" + item().Label, Text: func() string { return item().Label }, OnPress: func() { app.SearchChats(core.Untracked(cx, item).Query) }}
				}),
			)}}
		}},
		core.Each(warnings.Get, func(w protocol.SearchWarning) string { return string(w.Code) + ":" + w.Token }, func(cx *core.Scope, item func() protocol.SearchWarning, _ func() int) core.Node {
			line := phone.Label(func() string { return formdata.ChatSearchWarning(cx, item()) }, phone.TypeMeta, colors.Waiting, 2)
			line.LiveRegion = core.LiveRegionPolite
			return core.View{TestID: "chat-search-warning-" + item().Token, Style: core.Style{Padding: core.Symmetric(4, phone.Inset)}, Children: []core.Node{line}}
		}),
	}
}

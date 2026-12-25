package modals

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatSearchSuggestion completes the token being typed in the chat search query.
type chatSearchSuggestion struct {
	label string
	query string
}

// maxChatSearchSuggestions bounds the completion chips under the chat search input.
const maxChatSearchSuggestions = 8

// chatSearchToken extracts the field and partial value from a query ending in a non-negated "field:..." token.
func chatSearchToken(query string) (before, field, partial string, ok bool) {
	if query == "" || unicode.IsSpace(rune(query[len(query)-1])) {
		return "", "", "", false
	}
	start := strings.LastIndexFunc(query, unicode.IsSpace) + 1
	before, token := query[:start], query[start:]
	field, partial, ok = strings.Cut(token, ":")
	if !ok || field == "" || strings.HasPrefix(token, "-") {
		return "", "", "", false
	}
	return before, strings.ToLower(field), partial, true
}

// chatSearchSuggestions completes the last token of query: a field prefix followed by ':' (pro:) offers the fields it starts (provider:, project:), and a known field (status:ru) offers its values. Bare words get no suggestions, so typing plain text stays quiet.
func chatSearchSuggestions(query string, providers, labels []string) []chatSearchSuggestion {
	before, field, partial, ok := chatSearchToken(query)
	if !ok {
		return nil
	}
	if !slices.Contains(protocol.SearchFields, field) {
		if partial != "" {
			return nil
		}
		var out []chatSearchSuggestion
		for _, f := range protocol.SearchFields {
			if strings.HasPrefix(f, field) {
				out = append(out, chatSearchSuggestion{label: f + ":", query: before + f + ":"})
			}
		}
		return out
	}
	var values []string
	switch field {
	case "provider":
		values = providers
	case "label":
		values = labels
	default:
		values = protocol.SearchFieldValues(field)
	}
	lp := strings.ToLower(strings.Trim(partial, `"`))
	var matched [maxChatSearchSuggestions]string
	var quoted [maxChatSearchSuggestions]bool
	count := 0
	totalBytes := 0
	prefixLen := len(before) + len(field) + 1
	for _, v := range values {
		if !hasPrefixFoldLower(v, lp) || equalFoldLower(v, lp) {
			continue
		}
		hasSpace := false
		for i := 0; i < len(v); i++ {
			if v[i] >= 0x80 {
				hasSpace = strings.ContainsFunc(v, unicode.IsSpace)
				break
			}
			if v[i] == ' ' || v[i] == '\t' || v[i] == '\n' || v[i] == '\r' {
				hasSpace = true
				break
			}
		}
		matched[count] = v
		quoted[count] = hasSpace
		totalBytes += prefixLen + len(v) + 1
		if hasSpace {
			totalBytes += 2
		}
		count++
		if count == maxChatSearchSuggestions {
			break
		}
	}
	if count == 0 {
		return nil
	}
	var sb strings.Builder
	sb.Grow(totalBytes)
	for i := range count {
		sb.WriteString(before)
		sb.WriteString(field)
		sb.WriteByte(':')
		if quoted[i] {
			sb.WriteByte('"')
			sb.WriteString(matched[i])
			sb.WriteByte('"')
		} else {
			sb.WriteString(matched[i])
		}
		sb.WriteByte(' ')
	}
	packed := sb.String()
	out := make([]chatSearchSuggestion, count)
	off := 0
	for i := range count {
		n := prefixLen + len(matched[i]) + 1
		if quoted[i] {
			n += 2
		}
		qStr := packed[off : off+n]
		out[i] = chatSearchSuggestion{
			label: qStr[len(before) : n-1],
			query: qStr,
		}
		off += n
	}
	return out
}

// chatSearchWarning words one parser warning in the app's language.
func chatSearchWarning(cx *core.Scope, w protocol.SearchWarning) string {
	switch w.Code {
	case protocol.SearchWarnUnknownField:
		return locales.SearchChatsWarnUnknownField(cx, w.Token)
	case protocol.SearchWarnCommitUnindexed:
		return locales.SearchChatsWarnCommit(cx)
	}
	return locales.SearchChatsWarnInvalid(cx, w.Token)
}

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

// chatSearchParts are what the query being typed says about itself: completions for its last token, and the parts the parser could not use. The query is parsed locally with the daemon's parser, so warnings appear as the user types and in the app's language.
func chatSearchParts(cx *core.Scope, app *state.AppState) (suggestions *core.Memo[[]chatSearchSuggestion], warnings *core.Memo[[]protocol.SearchWarning]) {
	suggestions = core.NewMemoFunc(cx, func() []chatSearchSuggestion {
		q := app.ChatSearchQuery.Get()
		_, field, _, ok := chatSearchToken(q)
		if !ok {
			return nil
		}
		var providers []string
		if field == "provider" {
			all := app.Providers.Get()
			providers = make([]string, 0, len(all))
			for _, p := range all {
				if p.Enabled {
					providers = append(providers, p.Provider)
				}
			}
		}
		var labels []string
		if field == "label" {
			all := app.Labels.Get()
			labels = make([]string, 0, len(all))
			for _, l := range all {
				labels = append(labels, l.Name)
			}
		}
		return chatSearchSuggestions(q, providers, labels)
	}, slices.Equal)
	warnings = core.NewMemoFunc(cx, func() []protocol.SearchWarning {
		_, warns := protocol.ParseSearchQuery(app.ChatSearchQuery.Get(), time.Now())
		return warns
	}, slices.Equal)
	return suggestions, warnings
}

// openChatMatch shows the conversation a match was found in.
func openChatMatch(app *state.AppState, m protocol.ChatSearchMatch) {
	app.ChatSearchOpen.Set(false)
	if m.WorkspaceID != "" {
		app.SelectWorkspace(m.WorkspaceID)
	}
	app.SelectSession(m.SessionID)
	app.ActivePane.Set(state.PaneChat)
}

// chatSearchHints shows, under the chat search input, completions for the field being typed and the query parts the parser could not use.
func chatSearchHints(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	suggestions, warnings := chatSearchParts(cx, app)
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
								func(s chatSearchSuggestion) string { return s.label },
								func(cx *core.Scope, item func() chatSearchSuggestion, _ func() int) core.Node {
									s := item()
									return motion.Action{
										TestID:  "chat-search-suggest-" + s.label,
										Text:    s.label,
										Variant: ui.ButtonOutline,
										Size:    ui.SizeSmall,
										OnPress: func() { app.SearchChats(s.query) },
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
								Content:    chatSearchWarning(cx, w),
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

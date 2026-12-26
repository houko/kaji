package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatKinds are the services in which people write to a bot.
var chatKinds = []ui.Option[string]{
	{Value: string(protocol.BotConnectorTelegram), Label: "Telegram"},
	{Value: string(protocol.BotConnectorDiscord), Label: "Discord"},
}

func isChatKind(kind string) bool { return protocol.BotConnectorKind(kind).ChatService() }

// ConnectorToken is what is sent with a new connector: only a chat service needs a token.
func ConnectorToken(kind, token string) string {
	if !isChatKind(kind) {
		return ""
	}
	return strings.TrimSpace(token)
}

func TokenMissing(kind, token string) bool {
	return isChatKind(kind) && strings.TrimSpace(token) == ""
}

func ConnectorTargetHint(cx *core.Scope, kind string) string {
	if isChatKind(kind) {
		return locales.BotsChatTarget(cx)
	}
	return locales.BotsConnectorTargetPlaceholder(cx)
}

func ChatToken(kind, token *core.Signal[string], style core.Style) core.Node {
	return core.Show{
		When: func() bool { return isChatKind(kind.Get()) },
		Then: func(cx *core.Scope) core.Node {
			label := func() string {
				if kind.Get() == string(protocol.BotConnectorDiscord) {
					return locales.BotsDiscordToken(cx)
				}
				return locales.BotsTelegramToken(cx)
			}
			return core.View{Style: style, Children: []core.Node{
				motion.Input{TestID: "bot-connector-token", Value: token.Get, OnChange: token.Set, Masked: true, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, PlaceholderFunc: label, LabelFunc: label},
			}}
		},
	}
}

// ChatConnectorState leads to the bot in a chat service, says why it receives nothing, and offers to let the people in that it did not answer.
func ChatConnectorState(cx *core.Scope, app *state.AppState, item func() protocol.BotConnector, button func(id string, text func() string, press func()) core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Group{
		core.Show{
			When: func() bool { return item().Enabled && item().OpenURL != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
					button("bot-connector-open-"+item().ID, func() string { return locales.BotsChatOpen(cx, ConnectorName(item().Kind)) }, func() { cx.OpenURL(item().OpenURL, nil) }),
				}}
			},
		},
		core.Show{
			When: func() bool { return item().Enabled && item().Problem != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID: "bot-connector-problem-" + item().ID,
					ContentFunc: func() string {
						if item().Problem == protocol.BotConnectorProblemToken {
							return locales.BotsChatTokenRefused(cx, ConnectorName(item().Kind))
						}
						return locales.BotsChatTaken(cx)
					},
					Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Danger),
				}
			},
		},
		core.EachFunc(func() []protocol.BotConnectorCaller { return item().Refused }, func(c protocol.BotConnectorCaller) string { return c.ID }, func(a, b protocol.BotConnectorCaller) bool { return a == b },
			func(cx *core.Scope, caller func() protocol.BotConnectorCaller, _ func() int) core.Node {
				id := caller().ID
				return core.View{
					TestID: "bot-connector-refused-" + id,
					Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								name := caller().Name
								if u := caller().Username; u != "" {
									name += " (@" + u + ")"
								}
								return locales.BotsConnectorRefused(cx, name)
							},
							Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted),
						},
						button("bot-connector-allow-"+id, func() string { return locales.BotsConnectorAllow(cx) }, func() {
							c, who := item(), caller()
							app.Bots.AddAccessRule(protocol.BotAccessRule{BotID: c.BotID, Source: c.Kind, Principal: who.ID, DisplayName: who.Name})
						}),
					},
				}
			}),
	}
}

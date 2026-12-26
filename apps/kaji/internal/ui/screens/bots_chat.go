package screens

import (
	"slices"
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
	{Value: string(protocol.BotConnectorFeishu), Label: "Feishu"},
	{Value: string(protocol.BotConnectorLark), Label: "Lark"},
	{Value: string(protocol.BotConnectorDingTalk), Label: "DingTalk"},
}

// chatKindsOf leaves out the services that the daemon does not know yet.
func chatKindsOf(cx *core.Scope, app *state.AppState) []ui.Option[string] {
	return core.Untracked(cx, func() []ui.Option[string] {
		return slices.DeleteFunc(slices.Clone(chatKinds), func(k ui.Option[string]) bool { return !app.Bots.HasChatService(protocol.BotConnectorKind(k.Value)) })
	})
}

// ChatLogin is what one types to connect a chat service: the ID of an app where the service has apps, and the token or the app's secret.
type ChatLogin struct{ app, token *core.Signal[string] }

func NewChatLogin(cx *core.Scope) ChatLogin {
	return ChatLogin{core.NewSignal(cx, ""), core.NewSignal(cx, "")}
}

// Missing reports whether a connector of this kind needs more than was typed.
func (l ChatLogin) Missing(kind string) bool {
	return isChatKind(kind) && strings.TrimSpace(l.token.Get()) == "" || needsApp(kind) && strings.TrimSpace(l.app.Get()) == ""
}

// Fill gives a new connector what it needs of it.
func (l ChatLogin) Fill(c protocol.BotConnector) protocol.BotConnector {
	if c.Kind.ChatService() {
		c.SigningSecret = strings.TrimSpace(l.token.GetUntracked())
	}
	if c.Kind.NeedsApp() {
		c.AppID = strings.TrimSpace(l.app.GetUntracked())
	}
	return c
}

func (l ChatLogin) Clear() {
	l.app.Set("")
	l.token.Set("")
}

func needsApp(kind string) bool { return protocol.BotConnectorKind(kind).NeedsApp() }

func isChatKind(kind string) bool { return protocol.BotConnectorKind(kind).ChatService() }

func ConnectorTargetHint(cx *core.Scope, kind string) string {
	if isChatKind(kind) {
		return locales.BotsChatTarget(cx)
	}
	return locales.BotsConnectorTargetPlaceholder(cx)
}

func ChatLoginFields(kind *core.Signal[string], login ChatLogin, style core.Style) core.Node {
	return core.Group{
		core.Show{
			When: func() bool { return needsApp(kind.Get()) },
			Then: func(cx *core.Scope) core.Node {
				label := func() string {
					if kind.Get() == string(protocol.BotConnectorDingTalk) {
						return "Client ID"
					}
					return "App ID"
				}
				return core.View{Style: style, Children: []core.Node{
					motion.Input{TestID: "bot-connector-app", Value: login.app.Get, OnChange: login.app.Set, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, PlaceholderFunc: label, LabelFunc: label},
				}}
			},
		},
		core.Show{
			When: func() bool { return isChatKind(kind.Get()) },
			Then: func(cx *core.Scope) core.Node {
				label := func() string {
					switch protocol.BotConnectorKind(kind.Get()) {
					case protocol.BotConnectorDiscord:
						return locales.BotsDiscordToken(cx)
					case protocol.BotConnectorFeishu, protocol.BotConnectorLark:
						return "App Secret"
					case protocol.BotConnectorDingTalk:
						return "Client Secret"
					}
					return locales.BotsTelegramToken(cx)
				}
				return core.View{Style: style, Children: []core.Node{
					motion.Input{TestID: "bot-connector-token", Value: login.token.Get, OnChange: login.token.Set, Masked: true, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, PlaceholderFunc: label, LabelFunc: label},
				}}
			},
		},
	}
}

// ChatAppNeeds says what must be switched on in the app, without which it connects and then receives nothing.
func ChatAppNeeds(cx *core.Scope, kind *core.Signal[string], style func() core.Style) core.Node {
	return core.Show{
		When: func() bool { return needsApp(kind.Get()) },
		Then: func(cx *core.Scope) core.Node {
			return core.Text{
				TestID: "bot-connector-app-needs",
				ContentFunc: func() string {
					if kind.Get() == string(protocol.BotConnectorDingTalk) {
						return locales.BotsDingtalkNeeds(cx)
					}
					return locales.BotsFeishuNeeds(cx)
				},
				Style: core.Style{FontSize: 12.5}, StyleFunc: style,
			}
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
							if item().Kind.NeedsApp() {
								return locales.BotsChatAppRefused(cx, ConnectorName(item().Kind))
							}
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

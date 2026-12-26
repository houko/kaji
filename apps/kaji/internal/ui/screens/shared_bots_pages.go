package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// connectorKinds are the services a bot can be asked from or use.
var connectorKinds = []ui.Option[string]{
	{Value: string(protocol.BotConnectorSlack), Label: "Slack"},
	{Value: string(protocol.BotConnectorGitHub), Label: "GitHub"},
	{Value: string(protocol.BotConnectorLinear), Label: "Linear"},
	{Value: string(protocol.BotConnectorGoogle), Label: "Google"},
	{Value: string(protocol.BotConnectorWebhook), Label: "Webhook"},
	{Value: string(protocol.BotConnectorMCP), Label: "MCP"},
}

// ConnectorKindsOf adds the services only newer daemons connect to.
func ConnectorKindsOf(cx *core.Scope, app *state.AppState) []ui.Option[string] {
	if core.Untracked(cx, app.Bots.HasChatServices) {
		return append(chatKinds[:len(chatKinds):len(chatKinds)], connectorKinds...)
	}
	return connectorKinds
}

// AccessSourcesOf are the services in which people have a name that Who can ask can hold.
func AccessSourcesOf(cx *core.Scope, app *state.AppState) []ui.Option[string] {
	if core.Untracked(cx, app.Bots.HasChatServices) {
		return append(chatKinds[:len(chatKinds):len(chatKinds)], connectorKinds[:3]...)
	}
	return connectorKinds[:3]
}

func ConnectorName(kind protocol.BotConnectorKind) string {
	for _, k := range append(chatKinds[:len(chatKinds):len(chatKinds)], connectorKinds...) {
		if k.Value == string(kind) {
			return k.Label
		}
	}
	return string(kind)
}

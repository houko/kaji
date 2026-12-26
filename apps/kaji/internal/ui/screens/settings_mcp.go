package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/mcpview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsMcp is Settings → MCP servers: the servers every session of the host gets.
func settingsMcp(cx *core.Scope, app *state.AppState) core.Node {
	return mcpview.Section(cx, app, mcpview.Options{
		TestID: "settings-mcp",
		Title:  sectionTitle(cx, locales.McpTitle),
		Scope:  protocol.SecretScopeDaemon,
		Footer: func() string { return locales.McpSubtitle(cx) },
	})
}

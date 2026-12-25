package screens

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Hook names the plugin detail explains; they match pkg/daemon/plugins/hooks.go, which the client does not import.
const (
	hookSessionTurnBefore    = "session.turn.before"
	hookSessionTurnAfter     = "session.turn.after"
	hookToolPermissionBefore = "tool.permission.before"
)

// pluginHooksSection lists the lifecycle hooks a plugin answers in the order they run, each with its priority, and says what the hooks that can change a session's work are allowed to do.
func pluginHooksSection(cx *core.Scope, pluginID string, hooks []protocol.PluginHook) core.Node {
	colors := ui.ColorsOf(cx)
	rows := []core.Node{theme.Textf(func() string { return locales.PluginsHooks(cx) }, 12, ui.Medium, colors.Muted)}
	for _, h := range hooks {
		hook := h
		line := []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.Text{Content: hook.Name, Style: core.Style{FontFamily: ui.Mono, FontSize: 12}},
					motion.Badge{TextFunc: func() string { return locales.PluginsHookPriority(cx, strconv.Itoa(hook.Priority)) }},
				},
			},
		}
		if explain := pluginHookEffect(cx, hook.Name); explain != nil {
			line = append(line, core.Text{ContentFunc: explain, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Muted)})
		}
		rows = append(rows, core.View{TestID: "plugin-hook-" + pluginID + "-" + hook.Name, Style: core.Style{Gap: 2}, Children: line})
	}
	return core.View{TestID: "plugin-hooks-" + pluginID, Style: core.Style{Padding: core.All(12), Gap: 8}, Children: rows}
}

// pluginHookEffect describes what a hook lets the plugin change in a session's work, or nil for hooks that only observe or prepare launches.
func pluginHookEffect(cx *core.Scope, name string) func() string {
	switch name {
	case hookSessionTurnBefore:
		return func() string { return locales.PluginsHookTurnBefore(cx) }
	case hookToolPermissionBefore:
		return func() string { return locales.PluginsHookPermissionBefore(cx) }
	case hookSessionTurnAfter:
		return func() string { return locales.PluginsHookTurnAfter(cx) }
	}
	return nil
}

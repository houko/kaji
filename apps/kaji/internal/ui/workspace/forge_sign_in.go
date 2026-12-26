package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// forgeSignInHint says why change requests are out of reach before the user tries one: the forge's CLI is missing on the host or has no account for it. refresh reads the checkout again, as signing in changes no file.
func forgeSignInHint(cx *core.Scope, app *state.AppState, refresh func(), style core.Style) core.Node {
	forge := func() protocol.ForgeInfo {
		if f := app.CurrentForge(); f != nil {
			return *f
		}
		return protocol.ForgeInfo{CLIInstalled: true}
	}
	def := func() protocol.ForgeDefinition { return protocol.LookupForgeDefinition(forge().ID) }
	return core.Show{When: func() bool { return def().CLI != "" && (!forge().CLIInstalled || forge().NeedsSignIn()) }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		// The user is back from the terminal.
		cx.Untrack(refresh)
		return core.View{
			TestID: "forge-sign-in-hint",
			Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.NoShrink}.Merge(style),
			Children: []core.Node{
				theme.Icon(lucide.TriangleAlert, 14, colors.Muted),
				core.Text{ContentFunc: func() string {
					if !forge().CLIInstalled {
						return locales.ForgeCliNotInstalled(cx, def().CLI)
					}
					return locales.ForgeNotSignedIn(cx, def().CLI, forge().Host)
				}, Style: core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1), FlexGrow: 1, FlexBasis: core.Pt(180)}, StyleFunc: theme.Colored(colors.Muted)},
				core.Show{When: func() bool { return forge().NeedsSignIn() && app.HasPane(state.PaneTerminal) }, Then: func(cx *core.Scope) core.Node {
					return motion.Action{
						TestID:   "forge-sign-in-btn",
						TextFunc: func() string { return locales.ForgeSignInTerminal(cx) },
						Icon:     lucide.SquareTerminal,
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress: func() {
							f := core.Untracked(cx, forge)
							app.RunInTerminal(protocol.LookupForgeDefinition(f.ID).SignInCommandFor(f.Host))
						},
					}
				}},
			},
		}
	}}
}

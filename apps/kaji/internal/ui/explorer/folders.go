package explorer

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// entryOnly is a menu item for what is in the workspace, which one of its further folders is not: such a folder can only be taken out of it.
func entryOnly(e protocol.FileEntry, item core.Node) core.Node {
	if e.Extra {
		return nil
	}
	return item
}

// addFolderBar asks for a folder of the host that the workspace is to span as well.
func addFolderBar(cx *core.Scope, app *state.AppState, open *core.Signal[bool]) core.Node {
	dir := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	add := func() {
		folder := strings.TrimSpace(dir.GetUntracked())
		if folder == "" || busy.GetUntracked() {
			return
		}
		busy.Set(true)
		app.AddWorkspaceFolder(folder, func(ok bool) {
			busy.Set(false)
			if ok {
				open.Set(false)
			}
		})
	}
	return core.View{
		TestID: "explorer-folder-bar",
		Style:  core.Style{Gap: 4},
		Children: []core.Node{
			shellkit.PathField(cx, app, dir, "explorer-folder-input", func() string { return locales.ShellFolderPlaceholder(cx) }),
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 4}, Children: []core.Node{
				core.Show{
					When: func() bool {
						idiom := cx.Env().Idiom()
						return app.FilesOnThisDevice() && (idiom == core.IdiomDesktop || idiom == core.IdiomMac)
					},
					Then: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "explorer-folder-browse", TextFunc: func() string { return locales.WorkspaceMirrorBrowse(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() {
							cx.PickDirectories(core.PickDirectoriesOptions{}, func(dirs []core.Directory, err error) {
								if err != nil {
									app.NotifyError(err.Error())
								} else if len(dirs) > 0 && dirs[0].Path != "" {
									dir.Set(dirs[0].Path)
									add()
								}
							})
						}}
					},
				},
				motion.Action{TestID: "explorer-folder-add", TextFunc: func() string { return locales.ExplorerAddFolder(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: func() bool { return strings.TrimSpace(dir.Get()) == "" || busy.Get() }, OnPress: add},
				motion.IconButton{Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { open.Set(false) }},
			}},
		},
	}
}

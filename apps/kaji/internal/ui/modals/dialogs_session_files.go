package modals

import (
	"path"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// sessionFilesDialog lists the files a session wrote or edited, the last changed first; choosing one opens it.
func sessionFilesDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.SessionFilesSheet(cx, app)
	}
	sf := app.SessionFiles
	colors := ui.ColorsOf(cx)
	title := func() string { return locales.SessionFilesTitle(cx) }
	return motion.CommandDialog{
		TestID: "session-files-dialog",
		Open:   func() bool { return sf.Session.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				sf.Close()
			}
		},
		Command: ui.Command{
			TestID:          "session-files",
			PlaceholderFunc: title,
			SearchLabelFunc: title,
			EmptyTextFunc:   func() string { return formdata.SessionFilesEmpty(cx, sf) },
			Loading:         sf.Loading.Get,
			Error:           sf.Error.Get,
			Items: func() []base.CommandItem {
				files := sf.Result.Get().Files
				out := make([]base.CommandItem, 0, len(files))
				for _, f := range files {
					out = append(out, base.CommandItem{
						ID:          f.Path,
						Label:       path.Base(f.Path),
						Description: formdata.SessionFileFolder(f.Path),
						Keywords:    []string{f.Path},
						Icon:        lucide.FileCode(),
						Trailing:    core.Text{Content: formdata.SessionFileWhen(cx, f), MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexShrink: core.NoShrink}), StyleFunc: theme.Colored(colors.Muted)},
						Disabled:    f.Deleted,
					})
				}
				return out
			},
			Footer: core.Show{When: func() bool { return sf.Result.Get().Truncated }, Then: func(cx *core.Scope) core.Node {
				return core.Text{TestID: "session-files-older", ContentFunc: func() string { return formdata.SessionFilesOlder(cx, sf) }, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{Padding: core.Symmetric(8, 18), FlexShrink: core.NoShrink}), StyleFunc: theme.Colored(colors.Muted)}
			}},
			OnSelect: sf.OpenFile,
		},
	}
}

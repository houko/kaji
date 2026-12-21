//go:build !js && !ios && !android

package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localbuild"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func localUpdateRow(cx *core.Scope, app *state.AppState) core.Node {
	u := app.LocalUpdate
	if u == nil {
		return core.Group{}
	}
	cx.Cleanup(func() {
		if phase := u.View.GetUntracked().Phase; phase == state.LocalChecking || phase == state.LocalWaiting {
			u.Cancel()
		}
	})
	detail := func() string {
		v := u.View.Get()
		if v.Error != "" {
			return v.Error
		}
		if !app.LocalManaged() {
			return locales.LocalManaged(cx)
		}
		revision := v.Target.Revision
		if revision == "" {
			revision = locales.LocalBase(cx)
		} else {
			revision = revision[:min(10, len(revision))]
		}
		switch v.Phase {
		case state.LocalChecking, state.LocalInspecting, state.LocalSwapping:
			return locales.LocalChecking(cx)
		case state.LocalWaiting:
			return locales.LocalWaiting(cx)
		case state.LocalConfirm:
			return strings.Join([]string{tildePath(v.Target.Repo), locales.LocalHead(cx) + " " + revision, locales.LocalTrusted(cx)}, " · ")
		case state.LocalBuilding:
			return revision + " · " + locales.LocalBuilding(cx)
		case state.LocalReady:
			if v.Rollback {
				return locales.LocalRestore(cx) + " · " + revision
			}
			return locales.LocalVerified(cx) + " · " + revision
		}
		return ""
	}
	return settingItem(cx, app, "about.local-update", motion.FormRow{
		TitleFunc:  func() string { return locales.LocalUpdate(cx) },
		DetailFunc: detail,
		Control: core.Dynamic(func(cx *core.Scope) core.Node {
			v := u.View.Get()
			var buttons []core.Node
			add := func(id string, label func(*core.Scope) string, onPress func()) {
				buttons = append(buttons, motion.Action{TestID: "local-update-" + id, TextFunc: func() string { return label(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonOutline, Disabled: func() bool { return id != "cancel" && !app.LocalManaged() }, OnPress: onPress})
			}
			if v.Phase != "" && v.Phase != state.LocalSwapping {
				add("cancel", locales.ActionCancel, u.Cancel)
			}
			switch v.Phase {
			case "":
				if u.DaemonSelected.Current.ID != "" || u.DaemonSelected.Current.Binary != "" {
					add("rollback-backend", locales.LocalRestoreBackend, func() {
						prev := u.DaemonSelected.Previous
						u.View.Set(state.LocalUpdateView{
							Phase:      state.LocalReady,
							DaemonOnly: true,
							Rollback:   true,
							Target:     localbuild.Target{ID: prev.ID, Revision: prev.Revision, Repo: prev.Repo},
						})
					})
				}
				if u.Selected.Current.ID != "" {
					add("rollback", locales.LocalRestore, func() {
						u.View.Set(state.LocalUpdateView{Phase: state.LocalReady, Target: u.Selected.Previous, Rollback: true})
					})
				}
				add("source", locales.LocalSource, func() {
					cx.PickDirectories(core.PickDirectoriesOptions{}, func(dirs []core.Directory, err error) {
						if err != nil {
							u.View.Set(state.LocalUpdateView{Error: err.Error()})
							return
						}
						if len(dirs) > 0 && dirs[0].Path != "" {
							app.InspectLocalSource(dirs[0].Path)
						}
					})
				})
			case state.LocalConfirm:
				add("build-daemon", locales.LocalUpdateBackend, app.BuildLocalDaemon)
				add("build", locales.LocalUpdateApp, app.BuildLocalSource)
			case state.LocalReady:
				if v.DaemonOnly {
					add("apply-daemon", locales.LocalApplyBackend, app.ApplyLocalDaemon)
				} else {
					add("restart", locales.LocalRestart, app.RestartLocalBuild)
				}
			}
			return core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: buttons}
		}),
	})
}

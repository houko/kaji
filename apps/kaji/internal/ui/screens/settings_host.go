package screens

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// hostSettings are settings the active host's daemon keeps, under one line that says why they cannot be changed while it does not answer or its config is not read yet.
func hostSettings(cx *core.Scope, app *state.AppState, children ...core.Node) core.Node {
	return core.Group{hostSettingsNotice(cx, app), hostValues{app, children}}
}

// hostValues are rows and sections of the active host's settings: they show a dash until its config is read, and take no edits while it does not answer.
type hostValues struct {
	app      *state.AppState
	children []core.Node
}

func (v hostValues) Render(cx *core.Scope) core.Node {
	unknown := func() bool { return !v.app.ConfigKnown() }
	motion.RemoteForm.Provide(cx, &motion.Remote{Unknown: unknown, Off: func() bool { return unknown() || v.app.ConnStatus.Get() != "connected" }})
	return core.Group(v.children)
}

func hostSettingsNotice(cx *core.Scope, app *state.AppState) core.Node {
	away := func() bool { return app.ConnStatus.Get() != "connected" }
	return core.Show{When: func() bool { return away() || !app.ConfigKnown() }, Then: func(cx *core.Scope) core.Node {
		return motion.FormSection{TestID: "settings-host-notice", Children: []core.Node{motion.FormRow{
			TitleFunc: func() string {
				if !away() {
					return locales.SettingsHostReading(cx)
				}
				return cmp.Or(shellkit.ConnProblem(cx, app), shellkit.HostStatus(cx, app))
			},
			Control: core.Show{When: func() bool { return app.ConnStatus.Get() != "connecting" }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{
					TestID:   "settings-host-retry",
					TextFunc: func() string { label, _ := shellkit.ConnRemedy(cx, app); return label },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress:  func() { _, run := shellkit.ConnRemedy(cx, app); run() },
				}
			}},
		}}}
	}}
}

// hostField is a text field of a setting the active host keeps: what was typed, or else what is saved. Another host drops what was typed for the one before.
type hostField struct {
	saved func() string
	typed *core.Signal[*string]
}

func newHostField(cx *core.Scope, app *state.AppState, saved func() string) hostField {
	f := hostField{saved, core.NewSignal[*string](cx, nil)}
	onHostChange(cx, app, func() { f.typed.Set(nil) })
	return f
}

// onHostChange runs forget as the page opens and whenever another host becomes the active one.
func onHostChange(cx *core.Scope, app *state.AppState, forget func()) {
	cx.Effect(func() {
		app.ActiveHostID.Get()
		cx.Untrack(forget)
	})
}

func (f hostField) Get() string {
	if v := f.typed.Get(); v != nil {
		return *v
	}
	return f.saved()
}

func (f hostField) Set(v string) { f.typed.Set(&v) }

// Edit is the text to save, and whether it differs from what the host has (tracked).
func (f hostField) Edit() (text string, changed bool) {
	v := f.typed.Get()
	if v == nil {
		return "", false
	}
	text = strings.TrimSpace(*v)
	return text, text != strings.TrimSpace(f.saved())
}

// Saved drops what was typed once the host has it, unless the user typed on meanwhile.
func (f hostField) Saved(text string) {
	if v := f.typed.GetUntracked(); v != nil && strings.TrimSpace(*v) == text {
		f.typed.Set(nil)
	}
}

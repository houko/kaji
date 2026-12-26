package screens

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteSimulators is the menu of the simulators installed on the host: a press shows one, starting it first, and the button of a running one shuts it down.
func remoteSimulators(cx *core.Scope, rd *state.RemoteDesktopState) core.Node {
	sims := rd.Simulators
	open := core.NewSignal(cx, false)
	// leaving is the one to confirm, as something else may be using it.
	leaving := core.NewSignalFunc(cx, (*protocol.RemoteSimulator)(nil), nil)
	name := ""
	cx.Effect(func() {
		if st := rd.Status.Get(); rd.Open.Get() && st != nil && st.Enabled {
			cx.Untrack(sims.Load)
		}
	})
	shutDown := func(sim protocol.RemoteSimulator) {
		open.Set(false)
		if sim.Started {
			sims.ShutDown(sim, false)
			return
		}
		leaving.Set(&sim)
	}
	return core.Show{
		When: func() bool { return len(sims.List.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				motion.Menu{
					TestID:    "remote-desktop-simulators",
					LabelFunc: func() string { return locales.RemoteDesktopSimulators(cx) },
					Align:     core.AlignEnd,
					MaxHeight: 420,
					Face:      remoteRoundFace(cx, lucide.TabletSmartphone),
					Open:      open.Get,
					OnOpenChange: func(is bool, _ base.Reason) {
						open.Set(is)
						if is {
							sims.Load()
						}
					},
					Children: []core.Node{core.Each(sims.List.Get, func(sim protocol.RemoteSimulator) string { return sim.ID }, func(cx *core.Scope, sim func() protocol.RemoteSimulator, _ func() int) core.Node {
						return remoteSimulatorItem(cx, rd, sim, shutDown)
					})},
				},
				motion.AlertDialog{
					TestID: "remote-simulator-foreign",
					Open:   func() bool { return leaving.Get() != nil },
					TitleFunc: func() string {
						// The name stays while the dialog closes.
						if sim := leaving.Get(); sim != nil {
							name = sim.Name
						}
						return name
					},
					DescriptionFunc: func() string { return locales.RemoteSimulatorForeign(cx) },
					OnOpenChange: func(is bool, _ base.Reason) {
						if !is {
							leaving.Set(nil)
						}
					},
					Actions: []ui.AlertAction{
						{TestID: "remote-simulator-foreign-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { leaving.Set(nil) }},
						{TestID: "remote-simulator-foreign-go", TextFunc: func() string { return locales.RemoteSimulatorShutDown(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: func() {
							if sim := leaving.GetUntracked(); sim != nil {
								sims.ShutDown(*sim, true)
							}
							leaving.Set(nil)
						}},
					},
				},
			}}
		},
	}
}

func remoteSimulatorItem(cx *core.Scope, rd *state.RemoteDesktopState, sim func() protocol.RemoteSimulator, shutDown func(protocol.RemoteSimulator)) core.Node {
	id := "remote-simulator-" + strings.ReplaceAll(sim().ID, ":", "-")
	muted := ui.ColorsOf(cx).Muted
	is := func(states ...string) func() bool {
		return func() bool { return slices.Contains(states, sim().State) }
	}
	busy := is(protocol.RemoteSimulatorStarting, protocol.RemoteSimulatorStopping)
	return motion.MenuItem{
		TestID:   id,
		TextFunc: func() string { return sim().Name },
		Checked:  func() bool { return sim().DisplayID != 0 && sim().DisplayID == rd.DisplayID.Get() },
		Disabled: busy,
		OnSelect: func() { rd.Simulators.Open(sim()) },
		Trailing: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Margin: core.Edges{Left: 16}, FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Text{ContentFunc: func() string { return sim().System }, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: theme.Colored(muted)},
			core.View{Style: core.Style{Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
				core.Show{When: busy, Then: func(*core.Scope) core.Node {
					return ui.Spinner{TestID: id + "-busy", Size: 14, LineWidth: 2, Tint: muted}
				}},
				core.Show{When: is(protocol.RemoteSimulatorOn), Then: func(cx *core.Scope) core.Node {
					return motion.IconButton{TestID: id + "-off", Icon: lucide.Power, Size: 26, LabelFunc: func() string { return locales.RemoteSimulatorShutDown(cx) }, OnPress: func() { shutDown(sim()) }}
				}},
			}},
		}},
	}
}

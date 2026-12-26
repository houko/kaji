package screens

import (
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonPlacementSection sets how much of the active host's machine automatically placed tasks may use.
func daemonPlacementSection(cx *core.Scope, app *state.AppState) core.Node {
	caps := func() protocol.PlacementConfig { return app.DaemonConfig.Get().Placement }
	edit := func(change func(*protocol.PlacementConfig)) {
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { change(&cfg.Placement) }, nil)
	}
	offline := func() bool { return app.ConnStatus.Get() != "connected" }
	limit := func(id string, title func(*core.Scope) string, field func(*protocol.PlacementConfig) *int, def func() string, format func(int) string, choices ...int) core.Node {
		value := func() int {
			c := caps()
			return *field(&c)
		}
		return settingItem(cx, app, "daemon.placement-"+id, motion.FormRow{
			TitleFunc: func() string { return title(cx) },
			Disabled:  func() bool { return offline() || caps().Disabled },
			Control: core.Dynamic(func(cx *core.Scope) core.Node {
				// A value from config.yaml may not be among the choices.
				list := slices.Clone(choices)
				if v := value(); v != 0 && !slices.Contains(list, v) {
					list = append(list, v)
					slices.Sort(list)
				}
				options := []ui.Option[int]{{Value: 0, LabelFunc: def}}
				for _, v := range list {
					options = append(options, ui.Option[int]{Value: v, LabelFunc: func() string { return format(v) }})
				}
				return motion.Select[int]{
					TestID:   "settings-placement-" + id,
					Value:    value,
					Disabled: func() bool { return offline() || caps().Disabled },
					OnChange: func(v int) { edit(func(c *protocol.PlacementConfig) { *field(c) = v }) },
					Options:  options,
				}
			}),
		})
	}
	// A list is edited as text and saved when the field is left or submitted. One that cannot be read stays in the field, so that it can be corrected.
	list := func(id string, title, detail func(*core.Scope) string, placeholder string, show func(protocol.PlacementConfig) string, set func(c *protocol.PlacementConfig, text string) error) core.Node {
		last := show(app.DaemonConfig.GetUntracked().Placement)
		text := core.NewSignal(cx, last)
		// A list saved here or by another client replaces the field; a change to anything else keeps what is being typed.
		cx.Effect(func() {
			if v := show(caps()); v != last {
				last = v
				cx.Untrack(func() { text.Set(v) })
			}
		})
		save := func() {
			next := app.DaemonConfig.GetUntracked().Placement
			before := show(next)
			if err := set(&next, text.GetUntracked()); err != nil {
				app.NotifyError(title(cx) + ": " + err.Error())
				return
			}
			after := show(next)
			text.Set(after)
			if after != before {
				edit(func(c *protocol.PlacementConfig) { _ = set(c, after) })
			}
		}
		return core.Show{
			When: func() bool { return app.ServerInfo.Get().Features.HostRules },
			Then: func(cx *core.Scope) core.Node {
				return settingItem(cx, app, "daemon.placement-"+id, motion.FormRow{
					TitleFunc:  func() string { return title(cx) },
					DetailFunc: func() string { return detail(cx) },
					Disabled:   func() bool { return offline() || caps().Disabled },
					Control: motion.Input{
						TestID:      "settings-placement-" + id,
						Value:       text.Get,
						OnChange:    text.Set,
						OnBlur:      save,
						OnSubmit:    func(string) { save() },
						Placeholder: placeholder,
						LabelFunc:   func() string { return title(cx) },
						Disabled:    func() bool { return offline() || caps().Disabled },
						StyleFunc:   fieldWidth(cx, 260),
					},
				})
			},
		}
	}
	percent := func(v int) string { return hostview.Percent(float64(v)) }
	space := func(v int) string { return state.FormatBytes(uint64(v) << 30) }
	or := func(v string) func() string {
		return func() string { return locales.SettingsPlacementDefault(cx) + " (" + v + ")" }
	}
	return core.Show{
		When: func() bool { return app.ServerInfo.Get().Features.Placement },
		Then: func(cx *core.Scope) core.Node {
			return motion.FormSection{TestID: "settings-placement", TitleFunc: sectionTitle(cx, locales.SettingsPlacement), Children: []core.Node{
				settingItem(cx, app, "daemon.placement", motion.FormRow{
					TitleFunc:  func() string { return locales.SettingsPlacementAccept(cx) },
					DetailFunc: func() string { return locales.SettingsPlacementAcceptDetail(cx) },
					Control: motion.Switch{
						TestID:    "settings-placement-accept",
						Checked:   func() bool { return !caps().Disabled },
						OnChange:  func(on bool) { edit(func(c *protocol.PlacementConfig) { c.Disabled = !on }) },
						Disabled:  offline,
						LabelFunc: func() string { return locales.SettingsPlacementAccept(cx) },
					},
				}),
				limit("sessions", locales.SettingsPlacementSessions, func(c *protocol.PlacementConfig) *int { return &c.MaxSessions }, func() string { return locales.SettingsPlacementDefault(cx) }, strconv.Itoa, 1, 2, 3, 4, 6, 8, 12, 16, 24, 32),
				limit("cpu", locales.SettingsPlacementCPU, func(c *protocol.PlacementConfig) *int { return &c.MaxCPUPercent }, or(percent(protocol.DefaultPlacementMaxCPUPercent)), percent, 30, 40, 50, 60, 70, 90, 100),
				limit("memory", locales.SettingsPlacementMemory, func(c *protocol.PlacementConfig) *int { return &c.MaxMemoryPercent }, or(percent(protocol.DefaultPlacementMaxMemoryPercent)), percent, 40, 50, 60, 70, 80, 90),
				limit("disk", locales.SettingsPlacementDisk, func(c *protocol.PlacementConfig) *int { return &c.MinFreeDiskGB }, or(space(protocol.DefaultPlacementMinFreeDiskGB)), space, 2, 5, 20, 50, 100),
				list("labels", locales.SettingsPlacementLabels, locales.SettingsPlacementLabelsDetail, "gpu=yes, zone=home", func(c protocol.PlacementConfig) string { return protocol.FormatHostLabels(c.Labels) }, func(c *protocol.PlacementConfig, text string) (err error) {
					c.Labels, err = protocol.ParseHostLabels(text)
					return err
				}),
				list("taints", locales.SettingsPlacementTaints, locales.SettingsPlacementTaintsDetail, "ci, team=web", func(c protocol.PlacementConfig) string { return strings.Join(c.Taints, ",") }, func(c *protocol.PlacementConfig, text string) (err error) {
					c.Taints, err = protocol.ParseHostTaints(text)
					return err
				}),
			}}
		},
	}
}

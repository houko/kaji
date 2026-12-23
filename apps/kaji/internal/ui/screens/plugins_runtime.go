package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// findPlugin returns the installed plugin with id from app state.
func findPlugin(app *state.AppState, id string) (protocol.PluginManifest, bool) {
	for _, p := range app.Plugins.Get() {
		if p.ID == id {
			return p, true
		}
	}
	return protocol.PluginManifest{}, false
}

// singleKey turns an optional id into a one-element list so core.Each rebuilds its subtree when the id changes.
func singleKey(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}

// pluginStatusBadge shows a plugin process's state; plugins without a server process show nothing.
func pluginStatusBadge(cx *core.Scope, item func() protocol.PluginManifest) core.Node {
	return core.Show{
		When: func() bool { return item().Status != "" },
		Then: func(cx *core.Scope) core.Node {
			return motion.Badge{
				TextFunc: func() string {
					switch item().Status {
					case protocol.PluginStatusRunning:
						return locales.PluginsStatusRunning(cx)
					case protocol.PluginStatusStarting:
						return locales.PluginsStatusStarting(cx)
					case protocol.PluginStatusFailed:
						return locales.PluginsStatusFailed(cx)
					case protocol.PluginStatusStopped:
						return locales.PluginsStatusStopped(cx)
					default:
						return locales.PluginsStatusOff(cx)
					}
				},
				VariantFunc: func() ui.BadgeVariant {
					switch item().Status {
					case protocol.PluginStatusRunning:
						return ui.BadgeSuccess
					case protocol.PluginStatusFailed:
						return ui.BadgeDanger
					case protocol.PluginStatusStarting:
						return ui.BadgeWarn
					default:
						return ui.BadgeNeutral
					}
				},
			}
		},
	}
}

func settingString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		return fmt.Sprint(t)
	}
}

// pluginSettingsForm renders a form generated from the plugin's settings schema and saves it through plugin settings RPC.
func pluginSettingsForm(cx *core.Scope, app *state.AppState, pluginID string, onClose func()) core.Node {
	p, _ := findPlugin(app, pluginID)
	values := core.NewSignalFunc(cx, map[string]any{}, nil)
	// edited holds the fields the user changed, which keep their values when the saved settings arrive after the edit.
	edited := map[string]bool{}
	set := func(key string, v any) {
		edited[key] = true
		values.Update(func(m map[string]any) map[string]any {
			next := make(map[string]any, len(m)+1)
			for k, val := range m {
				next[k] = val
			}
			next[key] = v
			return next
		})
	}
	if cl := app.Client(); cl != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if vals, err := cl.GetPluginSettings(ctx, pluginID); err == nil && vals != nil {
				app.Scope.Post(func() {
					cur := values.GetUntracked()
					for k := range edited {
						vals[k] = cur[k]
					}
					values.Set(vals)
				})
			}
		}()
	}
	valueOf := func(f protocol.PluginSettingField) any {
		if v, ok := values.Get()[f.Key]; ok {
			return v
		}
		return f.Default
	}
	save := func() {
		cl := app.Client()
		if cl == nil {
			return
		}
		out := map[string]any{}
		for k, v := range values.GetUntracked() {
			out[k] = v
		}
		for _, f := range p.Settings {
			if f.Type != "number" {
				continue
			}
			if s, ok := out[f.Key].(string); ok {
				if n, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
					out[f.Key] = n
				}
			}
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if err := cl.SavePluginSettings(ctx, pluginID, out); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				onClose()
				app.NotifyInfo(p.Name + ": " + locales.ActionSave(cx))
			})
		}()
	}

	rows := make([]core.Node, 0, len(p.Settings)+1)
	for _, field := range p.Settings {
		f := field
		label := f.Label
		if label == "" {
			label = f.Key
		}
		var control core.Node
		switch f.Type {
		case "boolean":
			control = motion.Switch{
				TestID:  "plugin-setting-" + f.Key,
				Label:   label,
				Checked: func() bool { b, _ := valueOf(f).(bool); return b },
				OnChange: func(on bool) {
					set(f.Key, on)
				},
			}
		case "select":
			opts := make([]ui.Option[string], 0, len(f.Options))
			for _, o := range f.Options {
				opts = append(opts, ui.Option[string]{Value: o, Label: o})
			}
			// The same width as the text fields, so the form's controls line up.
			control = core.View{
				StyleFunc: fieldWidth(cx, 260),
				Children: []core.Node{motion.Select[string]{
					TestID:   "plugin-setting-" + f.Key,
					Label:    label,
					Options:  opts,
					Value:    func() string { return settingString(valueOf(f)) },
					OnChange: func(v string) { set(f.Key, v) },
					Style:    core.Style{Width: core.Pct(100)},
				}},
			}
		default:
			control = core.View{
				StyleFunc: fieldWidth(cx, 260),
				Children: []core.Node{motion.Input{
					TestID:   "plugin-setting-" + f.Key,
					Label:    label,
					Masked:   f.Type == "secret",
					Value:    func() string { return settingString(valueOf(f)) },
					OnChange: func(v string) { set(f.Key, v) },
				}},
			}
		}
		rows = append(rows, motion.FormRow{Title: label, Detail: f.Description, Control: control})
	}
	rows = append(rows, core.View{
		Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
		Children: []core.Node{
			motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: onClose},
			motion.Action{TestID: "plugin-settings-save-btn", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: save},
		},
	})
	return motion.FormSection{
		TestID:    "plugin-settings-form",
		TitleFunc: func() string { return locales.PluginsSettingsTitle(cx) + " · " + p.Name },
		Children:  rows,
	}
}

// pluginViewNode renders a declarative PluginView returned by a panel method.
func pluginViewNode(cx *core.Scope, app *state.AppState, pluginID string, view protocol.PluginView, reload func()) core.Node {
	colors := ui.ColorsOf(cx)
	children := make([]core.Node, 0, len(view.Blocks)+1)
	if view.Title != "" {
		children = append(children, theme.Textf(func() string { return view.Title }, 13, ui.Semibold, colors.Text))
	}
	for i, block := range view.Blocks {
		b := block
		switch b.Type {
		case "heading":
			children = append(children, theme.Textf(func() string { return b.Text }, 14, ui.Semibold, colors.Text))
		case "kv":
			children = append(children, core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Gap: 12},
				Children: []core.Node{
					theme.Textf(func() string { return b.Text }, 12.5, ui.Regular, colors.Muted),
					theme.Textf(func() string { return b.Value }, 12.5, ui.Medium, colors.Text),
				},
			})
		case "code", "link":
			text := b.Text
			if text == "" {
				text = b.URL
			}
			children = append(children, core.View{
				Style:     core.Style{Padding: core.Symmetric(6, 8), CornerRadius: 6},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
				Children:  []core.Node{core.Text{Content: text, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}}},
			})
		case "divider":
			children = append(children, core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }})
		case "button":
			if b.Action == nil {
				continue
			}
			action := *b.Action
			children = append(children, core.View{
				Style: core.Style{Direction: core.Row},
				Children: []core.Node{motion.Action{
					TestID:  fmt.Sprintf("plugin-view-action-%s-%d", pluginID, i),
					Text:    b.Text,
					Variant: ui.ButtonSecondary,
					Size:    ui.SizeSmall,
					OnPress: func() { invokePluginAction(app, pluginID, action.Method, action.Params, reload) },
				}},
			})
		default:
			children = append(children, theme.Textf(func() string { return b.Text }, 12.5, ui.Regular, colors.Text))
		}
	}
	return core.View{Style: core.Style{Gap: 8}, Children: children}
}

// invokePluginAction calls a plugin RPC method, shows its text result, then refreshes the panel.
func invokePluginAction(app *state.AppState, pluginID, method string, params map[string]any, after func()) {
	cl := app.Client()
	if cl == nil || method == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.InvokePlugin(ctx, pluginID, method, params)
		app.Scope.Post(func() {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			if text, _ := res["text"].(string); text != "" {
				app.NotifyInfo(text)
			}
			if after != nil {
				after()
			}
		})
	}()
}

// pluginPanel loads one declarative panel through plugin RPC.
func pluginPanel(cx *core.Scope, app *state.AppState, pluginID string, panel protocol.PluginPanel) core.Node {
	colors := ui.ColorsOf(cx)
	view := core.NewSignal(cx, (*protocol.PluginView)(nil))
	errMsg := core.NewSignal(cx, "")
	var load func()
	load = func() {
		cl := app.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			res, err := cl.InvokePlugin(ctx, pluginID, panel.Method, nil)
			var v protocol.PluginView
			if err == nil {
				err = decodeInto(res, &v)
			}
			app.Scope.Post(func() {
				if err != nil {
					errMsg.Set(err.Error())
					return
				}
				errMsg.Set("")
				view.Set(&v)
			})
		}()
	}
	load()
	return core.View{
		TestID:    "plugin-panel-" + pluginID + "-" + panel.ID,
		Style:     core.Style{Padding: core.All(12), Gap: 10, CornerRadius: 8, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line()} },
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				Children: []core.Node{
					theme.Textf(func() string { return panel.Title }, 12, ui.Medium, colors.Muted),
					motion.IconButton{Icon: lucide.RefreshCw, Size: 24, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: load},
				},
			},
			core.Show{
				When: func() bool { return errMsg.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(errMsg.Get, 12, ui.Regular, colors.Danger)
				},
			},
			core.Each(func() []string {
				if view.Get() == nil {
					return nil
				}
				return []string{fmt.Sprintf("%p", view.Get())}
			}, func(k string) string { return k }, func(cx *core.Scope, _ func() string, _ func() int) core.Node {
				v := *view.GetUntracked()
				if v.Title == panel.Title {
					v.Title = ""
				}
				return pluginViewNode(cx, app, pluginID, v, load)
			}),
		},
	}
}

func decodeInto(in map[string]any, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// pluginDetail is a plugin's detail section: panels, buttons, updates for managed sources, and the output tail.
func pluginDetail(cx *core.Scope, app *state.AppState, pluginID string) core.Node {
	colors := ui.ColorsOf(cx)
	p, _ := findPlugin(app, pluginID)
	logs := core.NewSignalFunc(cx, []protocol.PluginLogEntry(nil), nil)
	preview := core.NewSignal(cx, (*protocol.PluginUpdatePreview)(nil))
	busy := core.NewSignal(cx, false)
	loadLogs := func() {
		cl := app.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if list, err := cl.PluginLogs(ctx, pluginID, 60); err == nil {
				app.Scope.Post(func() { logs.Set(list) })
			}
		}()
	}
	loadLogs()
	checkUpdates := func() {
		cl := app.Client()
		if cl == nil {
			return
		}
		busy.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			out, err := cl.PreviewPluginUpdates(ctx, protocol.PluginUpdatePreviewRequest{PluginID: pluginID})
			app.Scope.Post(func() {
				busy.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				if len(out) == 1 {
					pv := out[0]
					preview.Set(&pv)
				}
			})
		}()
	}
	applyUpdate := func() {
		cl := app.Client()
		pv := preview.GetUntracked()
		if cl == nil || pv == nil || pv.Proposal == nil {
			return
		}
		busy.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			res, err := cl.ApplyPluginUpdates(ctx, []protocol.PluginUpdateProposal{*pv.Proposal})
			app.Scope.Post(func() {
				busy.Set(false)
				preview.Set(nil)
				if err == nil && len(res) == 1 && res[0].Outcome != "updated" {
					err = fmt.Errorf("%s: %s", res[0].Outcome, res[0].Error)
				}
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				app.NotifyInfo(locales.PluginsUpdated(cx))
				loadLogs()
			})
			app.RefreshAll()
		}()
	}

	children := []core.Node{}
	for _, panel := range p.Panels {
		children = append(children, core.View{Style: core.Style{Padding: core.Symmetric(8, 12)}, Children: []core.Node{pluginPanel(cx, app, pluginID, panel)}})
	}
	if len(p.Buttons) > 0 {
		buttons := make([]core.Node, 0, len(p.Buttons))
		for _, btn := range p.Buttons {
			b := btn
			buttons = append(buttons, motion.Action{
				TestID:  "plugin-button-" + pluginID + "-" + b.ID,
				Text:    b.Label,
				Variant: ui.ButtonSecondary,
				Size:    ui.SizeSmall,
				OnPress: func() {
					if b.Command != "" {
						runPluginCommandButton(app, b.Command)
						return
					}
					invokePluginAction(app, pluginID, b.Method, b.Params, nil)
				},
			})
		}
		children = append(children, motion.FormRow{
			TitleFunc: func() string { return locales.PluginsActions(cx) },
			Control:   core.View{Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: buttons},
		})
	}
	if p.Installation != nil && (p.Installation.Kind == "git" || p.Installation.Kind == "npm") {
		children = append(children, motion.FormRow{
			TitleFunc: func() string { return p.Installation.Kind + " · " + shortRevision(p.Installation.Revision) },
			DetailFunc: func() string {
				pv := preview.Get()
				switch {
				case pv == nil:
					return p.Installation.Spec
				case pv.Outcome == "available":
					return locales.PluginsUpdateAvailable(cx) + ": " + shortRevision(pv.Target)
				case pv.Outcome == "up_to_date":
					return locales.PluginsUpToDate(cx)
				case pv.Outcome == "unsupported":
					return locales.PluginsUpdateUnsupported(cx)
				default:
					return pv.Error
				}
			},
			Control: core.View{
				Style: core.Style{Direction: core.Row, Gap: 8},
				Children: []core.Node{
					motion.Action{TestID: "plugin-check-updates-" + pluginID, TextFunc: func() string { return locales.PluginsCheckUpdates(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Busy: busy.Get, OnPress: checkUpdates},
					core.Show{
						When: func() bool { pv := preview.Get(); return pv != nil && pv.Proposal != nil },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{TestID: "plugin-apply-update-" + pluginID, TextFunc: func() string { return locales.PluginsApplyUpdate(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Busy: busy.Get, OnPress: applyUpdate}
						},
					},
				},
			},
		})
	}
	if len(p.ActiveHooks) > 0 {
		children = append(children, pluginHooksSection(cx, pluginID, p.ActiveHooks))
	}
	children = append(children, core.View{
		Style: core.Style{Padding: core.All(12), Gap: 6},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
				Children: []core.Node{
					theme.Textf(func() string { return locales.PluginsLogs(cx) }, 12, ui.Medium, colors.Muted),
					motion.IconButton{TestID: "plugin-logs-refresh-" + pluginID, Icon: lucide.RefreshCw, Size: 24, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: loadLogs},
				},
			},
			core.Scroll{
				TestID:    "plugin-logs-" + pluginID,
				Style:     core.Style{MaxHeight: core.Pt(160), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
				Children: []core.Node{core.Text{
					ContentFunc: func() string {
						list := logs.Get()
						if len(list) == 0 {
							return locales.PluginsLogsEmpty(cx)
						}
						lines := make([]string, 0, len(list))
						for _, l := range list {
							lines = append(lines, l.Time.Local().Format("15:04:05")+"  "+l.Text)
						}
						return strings.Join(lines, "\n")
					},
					Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5},
				}},
			},
		},
	})
	return motion.FormSection{
		TestID: "plugin-detail-" + pluginID,
		TitleFunc: func() string {
			if cur, ok := findPlugin(app, pluginID); ok {
				return cur.Name
			}
			return pluginID
		},
		Children: children,
	}
}

func shortRevision(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

// pluginRowControls are the per-row actions of an installed (non-builtin) plugin.
func pluginRowControls(cx *core.Scope, app *state.AppState, item func() protocol.PluginManifest, detailOpen func(string) bool, openDetail, openSettings func(string)) []core.Node {
	return []core.Node{
		pluginStatusBadge(cx, item),
		motion.IconButton{
			TestID:    "plugin-detail-btn-" + item().ID,
			Icon:      lucide.PanelRight,
			Size:      26,
			LabelFunc: func() string { return locales.PluginsDetails(cx) },
			Selected:  func() bool { return detailOpen(item().ID) },
			OnPress:   func() { openDetail(item().ID) },
		},
		core.Show{
			When: func() bool { return len(item().Settings) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{
					TestID:    "plugin-settings-" + item().ID,
					Icon:      lucide.Settings,
					Size:      26,
					LabelFunc: func() string { return locales.PluginsSettingsTitle(cx) },
					OnPress:   func() { openSettings(item().ID) },
				}
			},
		},
		motion.IconButton{
			TestID:    "plugin-reload-" + item().ID,
			Icon:      lucide.RotateCw,
			Size:      26,
			LabelFunc: func() string { return locales.PluginsReload(cx) },
			OnPress: func() {
				cl := app.Client()
				if cl == nil {
					return
				}
				id := item().ID
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					_, err := cl.ReloadPlugin(ctx, id)
					app.Scope.Post(func() {
						if err != nil {
							app.NotifyError(err.Error())
							return
						}
						app.NotifyInfo(locales.PluginsReloaded(cx))
					})
					app.RefreshAll()
				}()
			},
		},
	}
}

// runPluginCommandButton runs a plugin slash command from a button and shows its output.
func runPluginCommandButton(app *state.AppState, command string) {
	cl := app.Client()
	if cl == nil {
		return
	}
	cwd := ""
	if ws := app.SelectedWorkspace(); ws != nil {
		cwd = ws.Cwd
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.ExecutePluginCommand(ctx, protocol.PluginExecCommandRequest{Command: command, Cwd: cwd})
		app.Scope.Post(func() {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			if out := strings.TrimSpace(res.Stdout); out != "" {
				app.NotifyInfo(out)
			}
		})
	}()
}

package modals

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// mcpClientExpiryDays are the sign-in lifetimes offered when connecting an outside agent; 30 days is T3 Code's default.
var mcpClientExpiryDays = []int{7, protocol.DefaultMCPClientDays, 90}

// mcpClientDialog signs in an outside agent (Claude Code, Codex CLI or any MCP client) with a scoped, expiring bearer token and shows the ready-to-paste setup commands once (T3 Code's "Use T3 Code in another app"). Closing it forgets the token.
func mcpClientDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	name := core.NewSignal(cx, "")
	preset := core.NewSignal(cx, protocol.MCPClientSupervised)
	days := core.NewSignal(cx, protocol.DefaultMCPClientDays)
	created := core.NewSignal(cx, (*protocol.CreateMCPClientResponse)(nil))
	creating := core.NewSignal(cx, false)

	setOpen := func(open bool) {
		app.MCPClientDialogOpen.Set(open)
		if !open {
			created.Set(nil)
			name.Set("")
			preset.Set(protocol.MCPClientSupervised)
			days.Set(protocol.DefaultMCPClientDays)
		}
	}

	create := func() {
		cl := app.Client()
		if cl == nil || creating.GetUntracked() {
			return
		}
		creating.Set(true)
		req := protocol.CreateMCPClientRequest{Name: strings.TrimSpace(name.GetUntracked()), Preset: preset.GetUntracked(), ExpiresInDays: days.GetUntracked()}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			res, err := cl.CreateMCPClient(ctx, req)
			app.Scope.Post(func() {
				creating.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				// A dialog closed while the request was in flight starts over when reopened; the sign-in still shows in Settings > Access, where it can be revoked.
				if !app.MCPClientDialogOpen.GetUntracked() {
					return
				}
				created.Set(&res)
			})
		}()
	}

	presetRow := func(p protocol.MCPClientPreset, title, detail func() string) core.Node {
		return motion.FormRow{
			TestID:     "mcp-client-preset-" + string(p),
			TitleFunc:  title,
			DetailFunc: detail,
			OnPress:    func() { preset.Set(p) },
			Control: core.Show{
				When: func() bool { return preset.Get() == p },
				Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Check, 15, theme.Inherited) },
			},
		}
	}

	expiryOptions := make([]ui.Option[int], 0, len(mcpClientExpiryDays))
	for _, d := range mcpClientExpiryDays {
		d := d
		expiryOptions = append(expiryOptions, ui.Option[int]{
			Value:     d,
			LabelFunc: func() string { return locales.AccessMCPDays(cx, strconv.Itoa(d)) },
			TestID:    "mcp-client-days-" + strconv.Itoa(d),
		})
	}

	commandBlock := func(id string, title, hint func() string, command func(protocol.MCPClientCommands) string) core.Node {
		text := func() string {
			if res := created.Get(); res != nil {
				return command(res.Commands)
			}
			return ""
		}
		return core.View{
			TestID: "mcp-client-command-" + id,
			Style:  core.Style{Gap: 5},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
							Children: []core.Node{
								theme.Textf(title, 12.5, ui.Medium, colors.Text),
								core.Show{
									When: func() bool { return hint != nil },
									Then: func(cx *core.Scope) core.Node { return theme.Textf(hint, 11.5, ui.Regular, colors.Muted) },
								},
							},
						},
						motion.Action{
							TestID:   "mcp-client-copy-" + id,
							TextFunc: func() string { return locales.AccessMCPCopy(cx) },
							Icon:     lucide.Copy,
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress: func() {
								if v := text(); v != "" {
									cx.SetClipboard(v)
									app.NotifyInfo(locales.AccessMCPCopied(cx))
								}
							},
						},
					},
				},
				core.View{
					Style:     core.Style{Padding: core.Symmetric(8, 10), CornerRadius: 8, BorderWidth: 1},
					StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
					Children: []core.Node{
						core.Text{
							ContentFunc: text,
							Selectable:  core.SelectableOn,
							Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
						},
					},
				},
			},
		}
	}

	form := func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Gap: 14},
			Children: []core.Node{
				formdata.ModalField(cx, func() string { return locales.AccessMCPName(cx) }, "",
					motion.Input{
						TestID:          "mcp-client-name",
						Value:           name.Get,
						OnChange:        name.Set,
						PlaceholderFunc: func() string { return locales.AccessMCPNamePlaceholder(cx) },
						LabelFunc:       func() string { return locales.AccessMCPName(cx) },
					}),
				motion.FormSection{
					TestID: "mcp-client-presets",
					Children: []core.Node{
						presetRow(protocol.MCPClientRead, func() string { return locales.AccessMCPPresetRead(cx) }, func() string { return locales.AccessMCPPresetReadDesc(cx) }),
						presetRow(protocol.MCPClientSupervised, func() string { return locales.AccessMCPPresetSupervised(cx) }, func() string { return locales.AccessMCPPresetSupervisedDesc(cx) }),
						presetRow(protocol.MCPClientFull, func() string { return locales.AccessMCPPresetFull(cx) }, func() string { return locales.AccessMCPPresetFullDesc(cx) }),
					},
				},
				formdata.ModalField(cx, func() string { return locales.AccessMCPExpiry(cx) }, "",
					motion.Tabs[int]{
						TestID:    "mcp-client-days",
						LabelFunc: func() string { return locales.AccessMCPExpiry(cx) },
						Equal:     true,
						Value:     days.Get,
						OnChange:  days.Set,
						Options:   expiryOptions,
					}),
			},
		}
	}

	result := func(cx *core.Scope) core.Node {
		return core.View{
			TestID: "mcp-client-result",
			Style:  core.Style{Gap: 14},
			Children: []core.Node{
				core.View{
					Style: core.Style{Gap: 5},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							Children: []core.Node{
								theme.Icon(lucide.Link, 14, colors.Muted),
								core.Text{
									TestID: "mcp-client-url",
									ContentFunc: func() string {
										if res := created.Get(); res != nil {
											return res.URL
										}
										return ""
									},
									MaxLines:   1,
									Selectable: core.SelectableOn,
									Style:      core.Style{FontFamily: ui.Mono, FontSize: 12, FlexShrink: core.Shrink(1)},
									StyleFunc:  func() core.Style { return core.Style{Color: colors.Text()} },
								},
								motion.Badge{
									TextFunc: func() string {
										if res := created.Get(); res != nil && res.URLSource == protocol.MCPURLSourceTunnel {
											return locales.AccessMCPEndpointTunnel(cx)
										}
										return locales.AccessMCPEndpointListen(cx)
									},
								},
							},
						},
						core.Show{
							When: func() bool { res := created.Get(); return res != nil && res.Insecure },
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									TestID: "mcp-client-insecure",
									Style:  core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8},
									Children: []core.Node{
										theme.Icon(lucide.TriangleAlert, 14, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
										theme.Textf(func() string { return locales.AccessMCPInsecure(cx) }, 12, ui.Regular, colors.Text),
									},
								}
							},
						},
						theme.Textf(func() string { return locales.AccessMCPTokenOnce(cx) }, 12, ui.Regular, colors.Muted),
					},
				},
				commandBlock("claude", func() string { return locales.AccessMCPClaude(cx) }, nil, func(c protocol.MCPClientCommands) string { return c.Claude }),
				commandBlock("codex", func() string { return locales.AccessMCPCodex(cx) }, func() string { return locales.AccessMCPCodexHint(cx) }, func(c protocol.MCPClientCommands) string { return c.Codex }),
				commandBlock("generic", func() string { return locales.AccessMCPGeneric(cx) }, nil, func(c protocol.MCPClientCommands) string { return c.Generic }),
			},
		}
	}

	return motion.Dialog{
		TestID:       "mcp-client-dialog",
		Open:         app.MCPClientDialogOpen.Get,
		TitleFunc:    func() string { return locales.AccessMCPTitle(cx) },
		StyleFunc:    responsiveDialogStyle(cx, core.Pt(560), core.Pt(620)),
		OnOpenChange: func(open bool, _ base.Reason) { setOpen(open) },
		Children: []core.Node{
			core.View{
				Style: core.Style{Width: core.Pct(100)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return created.Get() != nil },
						Then: result,
						Else: form,
					},
				},
			},
		},
		Footer: []core.Node{
			core.Show{
				When: func() bool { return created.Get() == nil },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						motion.Action{
							TextFunc: func() string { return locales.ActionCancel(cx) },
							Variant:  ui.ButtonSecondary,
							OnPress:  func() { setOpen(false) },
						},
						motion.Action{
							TestID:   "mcp-client-create",
							TextFunc: func() string { return locales.AccessMCPCreate(cx) },
							Icon:     lucide.KeyRound,
							Variant:  ui.ButtonPrimary,
							Busy:     creating.Get,
							OnPress:  create,
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return motion.Action{
						TestID:   "mcp-client-done",
						TextFunc: func() string { return locales.ActionClose(cx) },
						Variant:  ui.ButtonPrimary,
						OnPress:  func() { setOpen(false) },
					}
				},
			},
		},
	}
}

package screens

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsAccess lists connected sessions and paired devices, and issues scoped single-use pairing invitations (Paseo's principals, grants and pairing invitations).
func settingsAccess(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	clients := core.NewSignalFunc(cx, []protocol.ConnectedClient(nil), nil)
	devices := core.NewSignalFunc(cx, []protocol.AccessPrincipal(nil), nil)
	invites := core.NewSignalFunc(cx, []protocol.PairingInvitation(nil), nil)
	preset := core.NewSignal(cx, protocol.PresetOperator)
	created := core.NewSignal(cx, (*protocol.CreateInvitationResponse)(nil))
	creating := core.NewSignal(cx, false)
	revoking := core.NewSignal[*settingsQuestion](cx, nil)

	canManage := func() bool {
		return app.ServerInfo.Get().Access.Allows(protocol.PermAccessManage)
	}

	// A list that cannot be read stays as it is, so each has its own error.
	type lists struct {
		clients                       []protocol.ConnectedClient
		devices                       []protocol.AccessPrincipal
		invites                       []protocol.PairingInvitation
		clientsErr, devErr, inviteErr error
	}
	load := func(ctx context.Context, cl *client.Client) (l lists, _ error) {
		snap, err := cl.ListConnectedClients(ctx, true, false)
		l.clients, l.clientsErr = snap.Sessions, err
		l.devices, l.devErr = cl.ListPrincipals(ctx)
		l.invites, l.inviteErr = cl.ListInvitations(ctx)
		return l, nil
	}
	show := func(l lists) {
		if l.clientsErr == nil {
			clients.Set(l.clients)
		}
		if l.devErr == nil {
			devices.Set(l.devices)
		}
		if l.inviteErr == nil {
			invites.Set(l.invites)
			// Drop the shown link once its invitation was redeemed or expired.
			if res := created.GetUntracked(); res != nil && !slices.ContainsFunc(l.invites, func(inv protocol.PairingInvitation) bool { return inv.ID == res.Invitation.ID }) {
				created.Set(nil)
			}
		}
	}
	reload := func() { hostRead(app, load, show) }

	run := func(fn func(ctx context.Context) error) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if err := fn(ctx); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(reload)
		}()
	}

	createInvite := func() {
		cl := app.Client()
		if cl == nil || creating.GetUntracked() {
			return
		}
		creating.Set(true)
		p, host := preset.GetUntracked(), app.ActiveHostID.GetUntracked()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			res, err := cl.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: p})
			app.Scope.Post(func() {
				creating.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				if app.ActiveHostID.GetUntracked() == host {
					created.Set(&res)
				}
				reload()
			})
		}()
	}

	hostLoad(cx, app, func() {
		clients.Set(nil)
		devices.Set(nil)
		invites.Set(nil)
		created.Set(nil)
		revoking.Set(nil)
	}, load, show)
	// The outside agent dialog creates principals; refresh the lists once it closes.
	mcpDialogWasOpen := false
	cx.Effect(func() {
		open := app.MCPClientDialogOpen.Get()
		if mcpDialogWasOpen && !open {
			reload()
		}
		mcpDialogWasOpen = open
	})
	pairedDevices := func() []protocol.AccessPrincipal {
		return slices.DeleteFunc(slices.Clone(devices.Get()), func(p protocol.AccessPrincipal) bool { return p.Kind == protocol.PrincipalKindMCPClient })
	}
	mcpClients := func() []protocol.AccessPrincipal {
		return slices.DeleteFunc(slices.Clone(devices.Get()), func(p protocol.AccessPrincipal) bool { return p.Kind != protocol.PrincipalKindMCPClient })
	}
	mcpPresetLabel := func(perms []protocol.DaemonPermission) string {
		switch protocol.MCPClientPresetFor(perms) {
		case protocol.MCPClientRead:
			return locales.AccessMCPPresetRead(cx)
		case protocol.MCPClientSupervised:
			return locales.AccessMCPPresetSupervised(cx)
		case protocol.MCPClientFull:
			return locales.AccessMCPPresetFull(cx)
		}
		return locales.AccessPresetCustom(cx)
	}
	revokeButton := func(id, name string, consequence func() string) core.Node {
		return motion.IconButton{
			TestID:    "access-revoke-" + id,
			Icon:      lucide.UserX,
			Size:      24,
			LabelFunc: func() string { return locales.AccessRevoke(cx) },
			OnPress: func() {
				cl := app.Client()
				if cl == nil {
					return
				}
				revoking.Set(&settingsQuestion{
					Title:  locales.AccessRevokeTitle(cx, name),
					Text:   consequence(),
					Action: locales.AccessRevoke(cx),
					Go:     func() { run(func(ctx context.Context) error { return cl.RevokePrincipal(ctx, id) }) },
				})
			},
		}
	}

	presetLabel := func(perms []protocol.DaemonPermission) string {
		switch protocol.PresetFor(perms) {
		case protocol.PresetOwner:
			return locales.AccessPresetOwner(cx)
		case protocol.PresetOperator:
			return locales.AccessPresetOperator(cx)
		case protocol.PresetViewer:
			return locales.AccessPresetViewer(cx)
		}
		return locales.AccessPresetCustom(cx)
	}
	clientTypeLabel := func(t protocol.ClientType) string {
		switch t {
		case protocol.ClientMobile:
			return locales.AccessClientMobile(cx)
		case protocol.ClientBrowser:
			return locales.AccessClientBrowser(cx)
		case protocol.ClientCLI:
			return locales.AccessClientCLI(cx)
		case protocol.ClientMCP:
			return locales.AccessClientMCP(cx)
		}
		return locales.AccessClientDesktop(cx)
	}
	transportLabel := func(t string) string {
		switch t {
		case "local":
			return locales.AccessTransportLocal(cx)
		case protocol.SessionTransportTailscale:
			return "Tailscale"
		}
		return locales.AccessTransportDirect(cx)
	}

	presetRow := func(p protocol.AccessPreset, title, detail func() string) core.Node {
		return motion.FormRow{
			TestID:     "access-preset-" + string(p),
			TitleFunc:  title,
			DetailFunc: detail,
			OnPress:    func() { preset.Set(p) },
			Control: core.Show{
				When: func() bool { return preset.Get() == p },
				Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Check, 15, theme.Inherited) },
			},
		}
	}

	return core.Show{
		When: canManage,
		Else: func(cx *core.Scope) core.Node {
			return motion.FormSection{
				TitleFunc: sectionTitle(cx, locales.SettingsAccess),
				Children: []core.Node{
					motion.FormRow{TitleFunc: func() string { return locales.AccessNotAllowed(cx) }, Icon: lucide.Shield},
				},
			}
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				settingsAsk(cx, "access-revoke-ask", revoking),
				motion.FormSection{
					TestID:    "access-clients",
					TitleFunc: func() string { return locales.AccessClientsTitle(cx) },
					Children: []core.Node{
						core.Each(clients.Get, func(c protocol.ConnectedClient) string { return c.SessionID },
							func(cx *core.Scope, item func() protocol.ConnectedClient, _ func() int) core.Node {
								c := item()
								title := c.PrincipalName
								if title == "" {
									title = clientTypeLabel(c.ClientType)
								}
								parts := []string{transportLabel(c.Transport)}
								if c.RemoteAddr != "" && c.Transport != "local" {
									parts = append(parts, c.RemoteAddr)
								}
								parts = append(parts, presetLabel(c.Permissions))
								testID := "access-client-" + c.SessionID
								if c.IsCurrentSession {
									testID = "access-client-current"
								}
								return motion.FormRow{
									TestID: testID,
									Icon:   clientIcon(c.ClientType),
									Title:  title,
									Detail: strings.Join(parts, " · "),
									Control: core.Show{
										When: func() bool { return c.IsCurrentSession },
										Then: func(cx *core.Scope) core.Node {
											return motion.Badge{TextFunc: func() string { return locales.AccessThisSession(cx) }}
										},
									},
								}
							}),
					},
				},
				motion.FormSection{
					TestID:    "access-devices",
					TitleFunc: func() string { return locales.AccessDevicesTitle(cx) },
					Children: []core.Node{
						core.Show{
							When: func() bool { return len(pairedDevices()) == 0 },
							Then: func(cx *core.Scope) core.Node {
								return motion.FormRow{
									TitleFunc:  func() string { return locales.AccessNoDevices(cx) },
									TitleStyle: core.Style{Color: colors.Muted()},
								}
							},
						},
						core.Each(pairedDevices, func(p protocol.AccessPrincipal) string { return p.ID },
							func(cx *core.Scope, item func() protocol.AccessPrincipal, _ func() int) core.Node {
								p := item()
								name := p.Name
								if name == "" {
									name = p.ID
								}
								status := locales.AccessOffline(cx)
								if p.Online {
									status = locales.AccessOnline(cx)
								}
								return motion.FormRow{
									TestID:  "access-device-" + p.ID,
									Icon:    clientIcon(p.ClientType),
									Title:   name,
									Detail:  presetLabel(p.Permissions) + " · " + status,
									Control: revokeButton(p.ID, name, func() string { return locales.AccessRevokeDeviceText(cx) }),
								}
							}),
					},
				},
				motion.FormSection{
					TestID:    "access-mcp-clients",
					TitleFunc: func() string { return locales.AccessMCPTitle(cx) },
					Children: []core.Node{
						core.Show{
							When: func() bool { return len(mcpClients()) == 0 },
							Then: func(cx *core.Scope) core.Node {
								return motion.FormRow{
									TitleFunc:  func() string { return locales.AccessMCPNone(cx) },
									TitleStyle: core.Style{Color: colors.Muted()},
								}
							},
						},
						core.Each(mcpClients, func(p protocol.AccessPrincipal) string { return p.ID },
							func(cx *core.Scope, item func() protocol.AccessPrincipal, _ func() int) core.Node {
								p := item()
								detail := mcpPresetLabel(p.Permissions)
								switch {
								case p.Expired(time.Now()):
									detail += " · " + locales.AccessMCPExpired(cx)
								case p.ExpiresAt != nil:
									detail += " · " + locales.AccessMCPExpires(cx, p.ExpiresAt.Local().Format("2006-01-02"))
								}
								return motion.FormRow{
									TestID:  "access-mcp-client-" + p.ID,
									Icon:    lucide.Plug,
									Title:   p.Name,
									Detail:  detail,
									Control: revokeButton(p.ID, p.Name, func() string { return locales.AccessRevokeMCPText(cx) }),
								}
							}),
						settingItem(cx, app, "access.connect-mcp", motion.FormRow{
							Control: motion.Action{
								TestID:   "access-mcp-connect",
								TextFunc: func() string { return locales.AccessMCPConnect(cx) },
								Icon:     lucide.Plug,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.MCPClientDialogOpen.Set(true) },
							},
						}),
					},
				},
				motion.FormSection{
					TestID:    "access-invite",
					TitleFunc: func() string { return locales.AccessInviteTitle(cx) },
					Children: []core.Node{
						presetRow(protocol.PresetOwner, func() string { return locales.AccessPresetOwner(cx) }, func() string { return locales.AccessPresetOwnerDesc(cx) }),
						presetRow(protocol.PresetOperator, func() string { return locales.AccessPresetOperator(cx) }, func() string { return locales.AccessPresetOperatorDesc(cx) }),
						presetRow(protocol.PresetViewer, func() string { return locales.AccessPresetViewer(cx) }, func() string { return locales.AccessPresetViewerDesc(cx) }),
						core.Show{
							When: func() bool { return created.Get() != nil },
							Then: func(cx *core.Scope) core.Node {
								return motion.FormRow{
									TestID: "access-invite-link",
									Icon:   lucide.Link,
									TitleFunc: func() string {
										if res := created.Get(); res != nil {
											return res.Link
										}
										return ""
									},
									TitleMaxLines: 1,
									TitleStyle:    core.Style{FontFamily: ui.Mono, FontSize: 11.5},
									DetailFunc: func() string {
										if res := created.Get(); res != nil {
											return locales.AccessInviteExpires(cx, res.Invitation.ExpiresAt.Local().Format("15:04"))
										}
										return ""
									},
									Control: motion.Action{
										TestID:   "access-copy-link",
										TextFunc: func() string { return locales.AccessCopyLink(cx) },
										Icon:     lucide.Copy,
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if res := created.GetUntracked(); res != nil {
												cx.SetClipboard(res.Link)
												app.NotifyInfo(locales.AccessLinkCopied(cx))
											}
										},
									},
								}
							},
						},
						settingItem(cx, app, "access.create-invite", motion.FormRow{
							Control: motion.Action{
								TestID:   "access-create-invite",
								TextFunc: func() string { return locales.AccessCreateInvite(cx) },
								Icon:     lucide.KeyRound,
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Busy:     creating.Get,
								OnPress:  createInvite,
							},
						}),
					},
				},
				core.Show{
					When: func() bool { return len(invites.Get()) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return motion.FormSection{
							TestID:    "access-pending",
							TitleFunc: func() string { return locales.AccessPendingTitle(cx) },
							Children: []core.Node{
								core.Each(invites.Get, func(inv protocol.PairingInvitation) string { return inv.ID },
									func(cx *core.Scope, item func() protocol.PairingInvitation, _ func() int) core.Node {
										inv := item()
										title := inv.Label
										if title == "" {
											title = inv.ID
										}
										return motion.FormRow{
											Title:  title,
											Detail: presetLabel(inv.Permissions) + " · " + locales.AccessInviteExpires(cx, inv.ExpiresAt.Local().Format("15:04")),
											Control: motion.IconButton{
												Icon:      lucide.X,
												Size:      24,
												LabelFunc: func() string { return locales.AccessRevokeInvite(cx) },
												OnPress: func() {
													cl := app.Client()
													if cl == nil {
														return
													}
													run(func(ctx context.Context) error {
														if err := cl.RevokeInvitation(ctx, inv.ID); err != nil {
															return err
														}
														app.Scope.Post(func() {
															if res := created.GetUntracked(); res != nil && res.Invitation.ID == inv.ID {
																created.Set(nil)
															}
														})
														return nil
													})
												},
											},
										}
									}),
							},
						}
					},
				},
			}
		},
	}
}

func clientIcon(t protocol.ClientType) func() *core.SVG {
	switch t {
	case protocol.ClientMobile:
		return lucide.Smartphone
	case protocol.ClientCLI, protocol.ClientMCP:
		return lucide.SquareTerminal
	case protocol.ClientBrowser:
		return lucide.Globe
	}
	return lucide.Monitor
}

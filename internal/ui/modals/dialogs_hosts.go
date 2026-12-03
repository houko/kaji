package modals

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
)

// parsePortField reads an optional port field: empty means the default (0) and unparsable text becomes -1 so validation reports the allowed range.
func parsePortField(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return -1
	}
	return n
}

// sshHostFields are the add-host inputs for a daemon reached over SSH (Paseo add-remote-ssh-host-modal.tsx), with the ~/.ssh/config host picker and the step that installs and starts kaji on the host.
func sshHostFields(cx *core.Scope, app *state.AppState, errVal, target, sshPort, daemonPort, daemonPassword *core.Signal[string]) core.Node {
	return core.View{
		Style: core.Style{Gap: 12},
		Children: []core.Node{
			sshAliasPicker(cx, app, target, sshPort),
			modalFieldErr(cx, func() string { return locales.HostSSHTarget(cx) }, errVal.Get,
				ui.Input{
					TestID:      "add-host-ssh-target",
					Value:       target.Get,
					OnChange:    target.Set,
					Placeholder: "user@host",
					LabelFunc:   func() string { return locales.HostSSHTarget(cx) },
				}),
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
						Children: []core.Node{
							modalField(cx, func() string { return locales.HostSSHPort(cx) }, "",
								ui.Input{
									TestID:      "add-host-ssh-port",
									Value:       sshPort.Get,
									OnChange:    sshPort.Set,
									Placeholder: "22",
									LabelFunc:   func() string { return locales.HostSSHPort(cx) },
								}),
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
						Children: []core.Node{
							modalField(cx, func() string { return locales.HostDaemonPort(cx) }, "",
								ui.Input{
									TestID:      "add-host-daemon-port",
									Value:       daemonPort.Get,
									OnChange:    daemonPort.Set,
									Placeholder: "6767",
									LabelFunc:   func() string { return locales.HostDaemonPort(cx) },
								}),
						},
					},
				},
			},
			modalField(cx, func() string { return locales.HostDaemonPassword(cx) }, "", daemonPasswordInput(cx, daemonPassword)),
			sshSetupPanel(cx, app, func() {
				app.SetupSSHHost(target.GetUntracked(), parsePortField(sshPort.GetUntracked()), parsePortField(daemonPort.GetUntracked()))
			}),
		},
	}
}

// daemonPasswordInput is the optional remote daemon password, masked unless the user reveals it to check what they typed (Paseo add-remote-ssh-host-modal.tsx).
func daemonPasswordInput(cx *core.Scope, password *core.Signal[string]) core.Node {
	visible := core.NewSignal(cx, false)
	field := func(masked bool) core.Node {
		return ui.Input{
			TestID:        "add-host-ssh-daemon-password",
			Value:         password.Get,
			OnChange:      password.Set,
			Masked:        masked,
			NoAutoCorrect: true,
			LabelFunc:     func() string { return locales.HostDaemonPassword(cx) },
		}
	}
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: visible.Get,
						Then: func(cx *core.Scope) core.Node { return field(false) },
						Else: func(cx *core.Scope) core.Node { return field(true) },
					},
				},
			},
			ui.IconButton{
				TestID: "add-host-ssh-daemon-password-toggle",
				Icon: func() *core.SVG {
					if visible.Get() {
						return lucide.EyeOff()
					}
					return lucide.Eye()
				},
				Size: 28,
				LabelFunc: func() string {
					if visible.Get() {
						return locales.HostHidePassword(cx)
					}
					return locales.HostShowPassword(cx)
				},
				OnPress: func() { visible.Set(!visible.GetUntracked()) },
			},
		},
	}
}

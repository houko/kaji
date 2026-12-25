package modals

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uiterm "github.com/nsgo-dev/nsgo/ui/terminal"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Only locally resolved, fixed commands can run on the client. A host cannot supply an executable or arguments.
func agentLoginCommand(id string) (login, status []string) {
	switch id {
	case "claude":
		return []string{"claude", "auth", "login"}, []string{"claude", "auth", "status"}
	case "codex":
		return []string{"codex", "login"}, []string{"codex", "login", "status"}
	case protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID, protocol.EveryAPIAntigravityProviderID:
		return []string{"everyapi", "auth", "login"}, []string{"everyapi", "auth", "status"}
	case "cursor":
		return []string{"cursor-agent", "login"}, nil
	case "opencode":
		return []string{"opencode", "auth", "login"}, nil
	case "kimi":
		return []string{"kimi", "login"}, nil
	case "gemini", "pi", "omp":
		return []string{id}, nil
	}
	return nil, nil
}

func localLoginBinary(path, name string) bool {
	switch runtime.GOOS {
	case "darwin", "windows", "linux":
	default:
		return false
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	local, err := os.Stat(bin)
	if err != nil {
		return false
	}
	host, err := os.Stat(path)
	return err == nil && os.SameFile(local, host)
}

func onboardingAgentSetup(cx *core.Scope, app *state.AppState, id string, busy *core.Signal[bool], manage func()) core.Node {
	colors := ui.ColorsOf(cx)
	cl := app.Client()
	ctx := cx.Context()
	current := func() protocol.ProviderSnapshotEntry {
		if p := app.ProviderByID(id); p != nil {
			return *p
		}
		return protocol.ProviderSnapshotEntry{Provider: id}
	}
	ready := func() bool { p := current(); return p.Enabled && p.Status == protocol.ProviderStatusReady }
	available := func() bool {
		return cl != nil && app.Client() == cl && app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage)
	}
	disabled := func() bool { return busy.Get() || !available() }
	message := core.NewSignal(cx, "")
	success := core.NewSignal(cx, false)
	clearResult := func() { message.Set(""); success.Set(false) }
	// The initial inventory can still contain the built-in models while the daemon probes the CLI. Request the result once per ready transition, including after installation.
	catalogRequested := false
	cx.Effect(func() {
		if !ready() || !available() {
			catalogRequested = false
			return
		}
		if app.Home.Config.GetUntracked().Provider != id {
			app.Home.SetDefaultProvider(id)
		}
		if (id == "codex" || id == protocol.EveryAPICodexProviderID) && !catalogRequested {
			catalogRequested = true
			app.RefreshProviderCatalog(id, nil)
		}
	})
	missing := func() string {
		switch p := current(); {
		case p.IsKajiAgent():
			return locales.ShellAgentNoService(cx)
		case p.IsNSGoBot():
			return locales.ShellAgentNoBot(cx)
		}
		return locales.ShellAgentMissingPath(cx)
	}
	reload := func(install bool) {
		if disabled() {
			return
		}
		busy.Set(true)
		clearResult()
		go func() {
			op, cancel := context.WithTimeout(ctx, 135*time.Second)
			defer cancel()
			var installErr error
			if install {
				_, installErr = cl.InstallProvider(op, id)
			}
			entries, err := cl.ListProviders(op)
			cx.Post(func() {
				busy.Set(false)
				if !available() {
					return
				}
				if err == nil {
					app.Providers.Set(entries)
				}
				if installErr != nil {
					message.Set(locales.ShellAgentInstallFailed(cx))
				} else if err != nil || !ready() {
					message.Set(missing())
				}
			})
		}()
	}
	refresh := func() {
		if disabled() {
			return
		}
		clearResult()
		busy.Set(true)
		app.RefreshProviderCatalog(id, func(err error) {
			cx.Post(func() {
				busy.Set(false)
				if err != nil || current().CatalogError != "" {
					message.Set(locales.ShellAgentRefreshFailed(cx))
				}
			})
		})
	}
	model := func() string { return app.Home.Config.Get().Model }
	verify := func() {
		if disabled() || !ready() {
			return
		}
		selected := model()
		clearResult()
		busy.Set(true)
		go func() {
			op, cancel := context.WithTimeout(ctx, 70*time.Second)
			defer cancel()
			result, err := cl.VerifyProvider(op, id, selected)
			cx.Post(func() {
				busy.Set(false)
				if !available() || !ready() || model() != selected {
					return
				}
				switch {
				case err == nil && result.Connected:
					success.Set(true)
					message.Set(locales.ShellAgentConnected(cx))
				case result.Reason == protocol.VerifyUnavailable:
					message.Set(missing())
				case result.Reason == protocol.VerifyTimeout:
					message.Set(locales.ShellAgentTimeout(cx))
				case result.Reason == protocol.VerifyModel:
					message.Set(locales.ShellAgentModelMissing(cx))
				case result.Reason == protocol.VerifyUnexpected:
					message.Set(locales.ShellAgentUnexpected(cx))
				default:
					message.Set(locales.ShellAgentFailed(cx))
				}
			})
		}()
	}
	row := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8}
	return core.View{TestID: "onboarding-agent-setup", Style: core.Style{Gap: 14}, Children: []core.Node{
		core.View{Style: row, Children: []core.Node{
			motion.Badge{TextFunc: func() string { return providerStatusText(cx, current()) }},
			motion.Action{TestID: "onboarding-agent-recheck", Icon: lucide.RefreshCw, Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ExplorerRefresh(cx) }, Disabled: disabled, OnPress: func() { reload(false) }},
			motion.Action{TestID: "onboarding-agent-settings", Icon: lucide.Settings, Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ShellProviderSettings(cx) }, Disabled: disabled, OnPress: manage},
		}},
		core.Show{When: func() bool { return !current().Enabled }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "onboarding-agent-enable", TextFunc: func() string { return locales.ShellAgentEnable(cx) }, Disabled: disabled, OnPress: func() {
				app.SaveProviderConf(id, func(conf *protocol.ProviderUserConf) { conf.Disabled = false })
			}}
		}},
		core.Show{When: func() bool { return current().Enabled && !ready() && current().InstallCommand != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				theme.Textf(func() string { return current().InstallCommand }, 13, ui.Regular, colors.Text),
				motion.Action{TestID: "onboarding-agent-install", Icon: lucide.Download, TextFunc: func() string { return locales.CliInstall(cx) }, Variant: ui.ButtonPrimary, Disabled: disabled, Busy: busy.Get, OnPress: func() { reload(true) }},
			}}
		}},
		core.Show{When: ready, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				onboardingLogin(cx, app, current(), busy, disabled, clearResult, refresh),
				core.View{Style: row, Children: []core.Node{
					motion.Select[string]{TestID: "onboarding-agent-model", LabelFunc: func() string { return locales.ComposerModel(cx) }, Value: model, Disabled: disabled,
						OptionsFunc: func() []ui.Option[string] {
							opts := []ui.Option[string]{{Value: "", Label: locales.ComposerModelDefault(cx), TestID: "onboarding-model-default"}}
							for _, m := range state.VisibleModels(current(), model()) {
								if m.ID == "" || !m.IsSelectable {
									continue
								}
								label := m.Label
								if label == "" {
									label = m.ID
								}
								opts = append(opts, ui.Option[string]{Value: m.ID, Label: label, TestID: "onboarding-model-" + m.ID})
							}
							return opts
						}, OnChange: func(m string) { clearResult(); app.Home.SetDefaultModel(m) }},
					motion.Action{TestID: "onboarding-agent-refresh-models", TextFunc: func() string { return locales.ProviderRefresh(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Disabled: disabled, OnPress: refresh},
				}},
				theme.Textf(func() string { return locales.ShellAgentVerifyCost(cx) }, 12, ui.Regular, colors.Muted),
				motion.Action{TestID: "onboarding-agent-verify", TextFunc: func() string { return locales.ShellAgentVerify(cx) }, Variant: ui.ButtonPrimary, Disabled: disabled, OnPress: verify},
			}}
		}},
		core.Show{When: busy.Get, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string { return locales.LocalChecking(cx) }, 12, ui.Regular, colors.Muted)
		}},
		core.Show{When: func() bool { return message.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			color := colors.Danger
			if success.Get() {
				color = colors.Accent
			}
			return core.View{TestID: "onboarding-agent-result", Children: []core.Node{theme.Textf(message.Get, 13, ui.Regular, color)}}
		}},
	}}
}

func onboardingLogin(cx *core.Scope, app *state.AppState, p protocol.ProviderSnapshotEntry, busy *core.Signal[bool], disabled func() bool, clearResult, refresh func()) core.Node {
	if p.NeedsNoProgram() {
		return core.Group{}
	}
	colors := ui.ColorsOf(cx)
	login, status := agentLoginCommand(p.Provider)
	if len(login) == 0 {
		return theme.Textf(func() string { return locales.ShellAgentLoginManual(cx) }, 13, ui.Regular, colors.Muted)
	}
	command := strings.Join(login, " ")
	if len(login) == 1 {
		if p.Provider == "gemini" {
			command += "  →  /auth"
		} else {
			command += "  →  /login"
		}
	}
	canRun := func() bool {
		current := app.ProviderByID(p.Provider)
		return app.LocalProviderHost() && current != nil && localLoginBinary(current.BinaryPath, login[0])
	}
	if !canRun() {
		return theme.Textf(func() string { return locales.ShellAgentLoginHost(cx) + " · " + command }, 13, ui.Regular, colors.Text)
	}
	ctx := cx.Context()
	session := core.NewSignal[*terminal.Terminal](cx, nil)
	info := core.NewSignal(cx, "")
	stop := func() {
		if term := session.GetUntracked(); term != nil {
			session.Set(nil)
			_ = term.Close()
			busy.Set(false)
		}
	}
	cx.Cleanup(stop)
	check := func() {
		if disabled() || !canRun() {
			return
		}
		clearResult()
		busy.Set(true)
		info.Set("")
		go func() {
			op, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(op, status[0], status[1:]...)
			cmd.Dir, _ = os.UserHomeDir()
			err := cmd.Run()
			cx.Post(func() {
				busy.Set(false)
				if err == nil {
					info.Set(locales.ShellAgentSignedIn(cx))
					if p.Provider == "codex" || p.Provider == protocol.EveryAPICodexProviderID {
						refresh()
					}
				} else {
					info.Set(locales.ShellAgentNotSignedIn(cx))
				}
			})
		}()
	}
	start := func() {
		if disabled() || !canRun() {
			return
		}
		clearResult()
		info.Set("")
		term, err := terminal.New(terminal.Options{Command: login, Scrollback: -1})
		if err != nil {
			info.Set(locales.ShellAgentNotSignedIn(cx))
			return
		}
		busy.Set(true)
		session.Set(term)
		go func() {
			<-term.Done()
			cx.Post(func() {
				if term != session.GetUntracked() {
					return
				}
				code := term.ExitCode()
				stop()
				if code != 0 {
					info.Set(locales.ShellAgentNotSignedIn(cx))
					return
				}
				if len(status) > 0 {
					check()
				} else {
					info.Set(locales.ShellAgentLoginDone(cx))
				}
			})
		}()
	}
	return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
		theme.Textf(func() string { return command }, 12, ui.Regular, colors.Muted),
		core.View{Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			motion.Action{TestID: "onboarding-agent-login", TextFunc: func() string { return locales.ShellAgentLogin(cx) }, Disabled: disabled, OnPress: start},
			core.Show{When: func() bool { return len(status) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "onboarding-agent-auth-status", TextFunc: func() string { return locales.ShellAgentCheckLogin(cx) }, Disabled: disabled, Variant: ui.ButtonSecondary, OnPress: check}
			}},
			core.Show{When: func() bool { return session.Get() != nil }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "onboarding-agent-close-login", TextFunc: func() string { return locales.ActionClose(cx) }, OnPress: stop}
			}},
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			term := session.Get()
			if term == nil {
				return theme.Textf(info.Get, 12, ui.Regular, colors.Text)
			}
			return uiterm.View{TestID: "onboarding-login-terminal", Label: locales.TerminalInteractive(cx), Terminal: term, Theme: terminal.DarkTheme(), Font: core.Font{Size: 12}, AutoFocus: true, Style: core.Style{Height: core.Pt(244), MinWidth: core.Pt(0)}}
		}),
	}}
}

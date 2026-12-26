package screens

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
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

// localPath resolves the ~ of a folder on this computer.
func localPath(dir string) string {
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return dir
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

// AgentLogin signs in to an agent with its own command, in a terminal when the agent is on this computer. A profile with an account of its own signs in to that one.
func AgentLogin(cx *core.Scope, app *state.AppState, p protocol.ProviderSnapshotEntry, busy func(bool), disabled func() bool, clearResult, refresh func()) core.Node {
	if p.NeedsNoProgram() {
		return core.Group{}
	}
	colors := ui.ColorsOf(cx)
	agent, account := p.Provider, ""
	if p.AccountDir != "" {
		agent, account = p.Extends, protocol.ProviderAccountEnv(p.Extends)
	}
	login, status := agentLoginCommand(agent)
	if len(login) == 0 {
		return theme.Textf(func() string { return locales.ShellAgentLoginManual(cx) }, 13, ui.Regular, colors.Muted)
	}
	command := strings.Join(login, " ")
	var env []string
	if account != "" {
		command = account + "=" + p.AccountDir + " " + command
		env = []string{account + "=" + localPath(p.AccountDir)}
	}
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
			busy(false)
		}
	}
	cx.Cleanup(stop)
	check := func() {
		if disabled() || !canRun() {
			return
		}
		clearResult()
		busy(true)
		info.Set("")
		go func() {
			op, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(op, status[0], status[1:]...)
			cmd.Dir, _ = os.UserHomeDir()
			cmd.Env = append(os.Environ(), env...)
			err := cmd.Run()
			cx.Post(func() {
				busy(false)
				if err == nil {
					info.Set(locales.ShellAgentSignedIn(cx))
					if agent == "codex" || p.Provider == protocol.EveryAPICodexProviderID {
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
		term, err := terminal.New(terminal.Options{Command: login, Env: env, Scrollback: -1})
		if err != nil {
			info.Set(locales.ShellAgentNotSignedIn(cx))
			return
		}
		busy(true)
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

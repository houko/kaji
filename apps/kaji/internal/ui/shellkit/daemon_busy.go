package shellkit

import (
	"os"
	"strings"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DaemonBusySummary names the active host's work that a daemon restart would cut short ("2 running sessions, 1 schedule run"), or "" when there is none. A daemon without the busy report counts its running sessions.
func DaemonBusySummary(cx *core.Scope, app *state.AppState) string {
	var buf [8]string
	parts := buf[:0]
	add := func(n int, label func(*core.Scope, int) string) {
		if n > 0 {
			parts = append(parts, label(cx, n))
		}
	}
	if app.ServerInfo.Get().Features.UpdateGate {
		b := app.Lifecycle.Updates.Busy.Get()
		add(b.RunningTurns, locales.DaemonBusyTurns)
		add(b.RunningSchedules, locales.DaemonBusySchedules)
		add(b.RunningWorkflows, locales.DaemonBusyWorkflows)
		add(b.ActiveMoves, locales.DaemonBusyMoves)
		add(b.KilnJobs, locales.DaemonBusyKilnJobs)
		add(b.OAuthFlows, locales.DaemonBusyOAuthFlows)
		add(b.GitCommands, locales.DaemonBusyGitCommands)
		add(b.Deploys, locales.DaemonBusyDeploys)
	} else {
		add(len(app.RunningSessionTitles()), locales.DaemonBusyTurns)
	}
	return strings.Join(parts, locales.DaemonBusySeparator(cx))
}

// DaemonBusyWorkList lists, one per line, the work a forced daemon restart stops.
func DaemonBusyWorkList(cx *core.Scope, app *state.AppState) string {
	var lines []string
	if app.ServerInfo.Get().Features.UpdateGate {
		for _, w := range app.Lifecycle.Updates.Busy.Get().Work {
			title := w.Title
			if title == "" {
				title = w.ID
			}
			switch w.Kind {
			case protocol.BusyWorkSchedule:
				title = locales.DaemonBusyScheduleItem(cx, title)
			case protocol.BusyWorkWorkflow:
				title = locales.DaemonBusyWorkflowItem(cx, title)
			case protocol.BusyWorkMove:
				title = locales.DaemonBusyMoveItem(cx, title)
			case protocol.BusyWorkKiln:
				title = locales.DaemonBusyKilnItem(cx, title)
			case protocol.BusyWorkOAuth:
				title = locales.DaemonBusyOAuthItem(cx, title)
			}
			lines = append(lines, "• "+title)
		}
	} else {
		for _, title := range app.RunningSessionTitles() {
			lines = append(lines, "• "+title)
		}
	}
	return strings.Join(lines, "\n")
}

type homePrefixCache struct {
	envHome string
	home    string
	prefix  string
}

var cachedHomePrefix atomic.Pointer[homePrefixCache]

// TildePath shortens a path under the home directory to ~/..., keeping the account name off the screen.
func TildePath(p string) string {
	envHome := os.Getenv("HOME")
	c := cachedHomePrefix.Load()
	if c == nil || c.envHome != envHome {
		home, err := os.UserHomeDir()
		if err != nil {
			home = ""
		}
		prefix := ""
		if home != "" {
			prefix = home + string(os.PathSeparator)
		}
		c = &homePrefixCache{envHome: envHome, home: home, prefix: prefix}
		cachedHomePrefix.Store(c)
	}
	if c.prefix == "" || !strings.HasPrefix(p, c.prefix) {
		return p
	}
	return "~" + p[len(c.home):]
}

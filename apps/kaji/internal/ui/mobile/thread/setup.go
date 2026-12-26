package thread

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// setupPage is how the worktree's own setup went, with each command's log.
func setupPage(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{TestID: "thread-setup-page", Style: phone.Fill, Children: []core.Node{
		phone.PushHeader{Title: reviewdata.Saying(cx, locales.SetupTitle), Detail: toolDetail(app), Lined: true, Back: phone.Back(cx, app)},
		phone.OfflineBar(cx, app),
		phone.Column("setup-log", setupReport(cx, app)),
	}}
}

func setupReport(cx *core.Scope, app *state.AppState) core.Node {
	snap := func() protocol.WorkspaceSetupSnapshot {
		if v := app.SelectedWorkspaceSetup(); v != nil {
			return *v
		}
		return protocol.WorkspaceSetupSnapshot{}
	}
	status := func() protocol.WorkspaceSetupStatus { return snap().Status }
	runnable := func() bool {
		ws := app.SelectedWorkspace()
		return status() != protocol.SetupRunning && ws != nil && !ws.Archived && !workspace.RecoveryNeedsBanner(app.SelectedWorkspaceRecovery())
	}
	mono := func(id string, show func() bool, text func() string) core.Node {
		return core.Show{When: show, Then: func(cx *core.Scope) core.Node { return phone.Pad(0, phone.MonoBox(cx, id, text)) }}
	}
	return core.Show{When: func() bool { return status() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "workspace-setup-section", Style: core.Style{Gap: 8, Padding: core.Edges{Bottom: 8}}, Children: []core.Node{
			phone.SectionHeader(cx, func() string { return workspace.SetupStatusLabel(cx, status()) }, nil),
			mono("workspace-setup-error", func() bool { return snap().Error != "" && len(snap().Detail.Commands) == 0 }, func() string { return snap().Error }),
			mono("workspace-setup-pending", func() bool { return status() == protocol.SetupBlocked }, func() string { return strings.Join(snap().PendingCommands, "\n") }),
			core.Each(func() []protocol.WorktreeSharedDirectory { return snap().Detail.SharedDirectories }, func(d protocol.WorktreeSharedDirectory) string { return d.Path }, func(cx *core.Scope, d func() protocol.WorktreeSharedDirectory, _ func() int) core.Node {
				return phone.OrderFact(cx, "setup-shared-"+core.Untracked(cx, d).Path, func() string { return d().Path }, func() string { return workspace.SharedDirectoryStatus(cx, d()) })
			}),
			core.Each(func() []protocol.WorktreeSetupCommand { return snap().Detail.Commands }, func(c protocol.WorktreeSetupCommand) int { return c.Index }, func(cx *core.Scope, c func() protocol.WorktreeSetupCommand, _ func() int) core.Node {
				id := strconv.Itoa(core.Untracked(cx, c).Index)
				return logged(cx, loggedRow{id: "setup-command-" + id, lead: workspace.SetupStatusIcon(cx, func() protocol.WorkspaceSetupStatus { return workspace.CommandStatus(c()) }, 18), name: func() string { return c().Command }, value: func() string {
					return phoneSpan(cx, time.Duration(c().DurationMs)*time.Millisecond)
				}, log: func() string { return workspace.RenderSetupLog(c().Log) }, status: func() string { return workspace.SetupStatusLabel(cx, workspace.CommandStatus(c())) }, open: core.Untracked(cx, c).Status == protocol.SetupCommandFailed})
			}),
			core.Show{When: runnable, Then: func(cx *core.Scope) core.Node {
				return phone.Pad(0, phone.Button{TestID: "btn-setup-run", Icon: lucide.Hammer, Text: func() string {
					if status() == protocol.SetupBlocked {
						return locales.SetupRun(cx)
					}
					return locales.SetupRunAgain(cx)
				}, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
					if ws := app.SelectedWorkspace(); ws != nil {
						app.RunWorkspaceSetup(ws.ID)
					}
				}})
			}},
		}}
	}}
}

// loggedRow is something that runs, whose log unfolds under it.
type loggedRow struct {
	id string
	// toggle is the row's own test id, id when empty.
	toggle       string
	lead         core.Node
	name, detail func() string
	value, log   func() string
	// status says to assistive technology what lead shows. It is nil when value does.
	status func() string
	end    core.Node
	open   bool
}

func logged(cx *core.Scope, r loggedRow) core.Node {
	colors, open := phone.ColorsOf(cx), core.NewSignal(cx, r.open)
	names := []core.Node{phone.Label(r.name, phone.TypeMonoName, colors.Text, 1)}
	if r.detail != nil {
		names[0] = phone.Label(r.name, phone.TypeLabel, colors.Text, 1)
		names = append(names, phone.Label(r.detail, phone.TypeMono, colors.Muted, 1))
	}
	kids := []core.Node{r.lead, core.View{Style: phone.Grow.Merge(core.Style{Gap: 1}), Children: names}}
	if r.value != nil {
		kids = append(kids, phone.Label(r.value, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink}), colors.Faint, 1))
	}
	label := func() string {
		parts := []string{r.name()}
		for _, part := range []func() string{r.status, r.value} {
			if part != nil {
				parts = append(parts, part())
			}
		}
		return phone.Spoken(parts...)
	}
	has := func() bool { return strings.TrimSpace(r.log()) != "" }
	kids = append(kids, core.Show{When: has, Then: func(*core.Scope) core.Node {
		return theme.Icon(func() *core.SVG {
			if open.Get() {
				return lucide.ChevronDown()
			}
			return lucide.ChevronRight()
		}, 18, colors.Faint)
	}})
	return core.View{TestID: r.id, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{
			base.Button{TestID: reviewdata.NonEmpty(r.toggle, r.id+"-toggle"), LabelFunc: label, Expanded: open.Get, Disabled: func() bool { return !has() }, OnPress: func(core.PressEvent) { open.Set(!open.GetUntracked()) },
				Style: phone.Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(56), Padding: core.Symmetric(8, phone.Inset)}), StyleFunc: phone.Pressed(cx), Children: kids},
			r.end,
		}},
		core.Show{When: func() bool { return open.Get() && has() }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Edges{Bottom: 12}}, Children: []core.Node{phone.Pad(0, phone.MonoBox(cx, r.id+"-log", r.log))}}
		}},
	}}
}

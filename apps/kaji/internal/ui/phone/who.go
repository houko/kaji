package phone

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A row of the Control list shows the same way wherever it is named: in the list, on a card, in the conversation's header and on the next one's button.

// RowName is who works: a person or a bot by name, and a session by its task.
func RowName(r state.ControlRow) string {
	if r.Staff.Name != "" {
		return r.Staff.Name
	}
	return cmp.Or(r.Bot.Name, taskOf(r))
}

// RowWork is what a person or a bot works on, "" for a session, whose name says it.
func RowWork(r state.ControlRow) string {
	if r.Staff.Name == "" && r.Bot.Name == "" {
		return ""
	}
	return taskOf(r)
}

func taskOf(r state.ControlRow) string {
	return cmp.Or(r.Mission.Title, SpaceWork(r.Workspace, r.Session), r.Workspace.ID, r.Mission.ID)
}

// SpaceWork names what is worked on in w: its title, or its session's while w still has the branch or folder it opened with as its title, which every conversation on that branch shares.
func SpaceWork(w protocol.Workspace, a protocol.SessionSnapshot) string {
	if !w.UserTitled() && w.Title == protocol.WorkspacePlaceholderTitle(w.Branch, w.Cwd) && !protocol.IsDefaultSessionTitle(a.Title) {
		return cmp.Or(a.Title, w.Title)
	}
	return cmp.Or(w.Title, a.Title)
}

// SpaceName is what a list calls workspace w of the active host, the same as its conversation does (tracked).
func SpaceName(app *state.AppState, w protocol.Workspace) string {
	for _, r := range app.Control.Rows.Get() {
		if r.HostID == "" && r.Workspace.ID == w.ID {
			return cmp.Or(SpaceWork(w, r.Session), w.ID)
		}
	}
	return w.Title
}

// RowPlace is where the row's work is: its project, or the other computer it runs on (tracked).
func RowPlace(app *state.AppState, r state.ControlRow) string {
	if r.HostID != "" {
		for _, h := range app.RemoteHosts() {
			if h.ID == r.HostID {
				return cmp.Or(h.Name, h.ID)
			}
		}
		return r.HostID
	}
	return ProjectName(app, r.Workspace.ProjectID)
}

// ProjectName is the name of project id on the active host, "" for none (tracked).
func ProjectName(app *state.AppState, id string) string {
	for _, p := range app.Projects.Get() {
		if p.ID == id && id != "" {
			return p.Name
		}
	}
	return ""
}

// RowBadge is what r's avatar says about it.
func RowBadge(r state.ControlRow) Badge {
	switch r.Kind {
	case state.AttentionPermission:
		return Approve
	case state.AttentionQuestion:
		return Question
	case state.AttentionFailed, state.AttentionUsageLimited:
		return Failed
	case state.AttentionWorking:
		return Working
	}
	return NoBadge
}

// BotFace is a bot's portrait: that of the employee it works as, else one picked by its name (tracked).
func BotFace(app *state.AppState, b protocol.Bot) string {
	if studio := app.Shell.Studio.Get(); studio != nil && b.ID != "" {
		for _, e := range studio.Staff.Get() {
			if e.ID == b.ID {
				return Face(e)
			}
		}
	}
	return LeadFace("lounge", b.Name)
}

// RowAvatar is the portrait of a person or a bot, or a session's tile, with r's badge.
func RowAvatar(cx *core.Scope, app *state.AppState, row func() state.ControlRow, size core.Points, behind func() core.Color) core.Node {
	someone := core.NewMemo(cx, func() bool { r := row(); return r.Staff.Name != "" || r.Bot.Name != "" }).Get
	badge := func() Badge { return RowBadge(row()) }
	return core.Show{When: someone, Then: func(*core.Scope) core.Node {
		return FaceAvatar{Face: func() string {
			if r := row(); r.Staff.Name == "" {
				return BotFace(app, r.Bot)
			}
			return Face(row().Staff)
		}, Size: size, Badge: badge, Behind: behind}
	}, Else: func(*core.Scope) core.Node {
		provider := func() string { return row().Session.Provider }
		return TileAvatar{Project: func() string { r := row(); return cmp.Or(r.Workspace.ProjectID, RowPlace(app, r)) }, Provider: provider, Extends: func() string { return app.ProviderExtends(provider()) }, Size: size, Badge: badge, Behind: behind}
	}}
}

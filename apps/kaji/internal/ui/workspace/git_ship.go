package workspace

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shipOps holds the git pane's session-driven delivery actions (Amp's Ship and Restack): the Ship button and its confirmation sheet naming the target and the session, and the Restack commits action.
type shipOps struct {
	app     *state.AppState
	refresh func()
	// preview is the dry run the confirmation sheet shows; nil while the sheet is closed.
	preview *core.Signal[*protocol.WorkspaceShipResponse]
	busy    *core.Signal[bool]
}

func newShipOps(cx *core.Scope, app *state.AppState, refresh func()) *shipOps {
	return &shipOps{
		app:     app,
		refresh: refresh,
		preview: core.NewSignal[*protocol.WorkspaceShipResponse](cx, nil),
		busy:    core.NewSignal(cx, false),
	}
}

// sessionID is the session the pane ships with: the selected session when it belongs to the workspace; otherwise the daemon picks the workspace's running or most recent session.
func (s *shipOps) sessionID() string {
	ws := s.app.SelectedWorkspace()
	ag := s.app.Session(s.app.SelectedSessionID.Get())
	if ws == nil || ag == nil || ag.WorkspaceID != ws.ID {
		return ""
	}
	return ag.ID
}

// disabled keeps Ship and Restack off outside a git checkout and in a repository chosen in a folder, while a request runs, and while the session waits on a permission decision.
func (s *shipOps) disabled() bool {
	// The session is asked to deliver what is in its folder, which one of several repositories is not.
	if s.busy.Get() || s.app.ActiveRepository() != "" {
		return true
	}
	if st := s.app.CheckoutStatus.Get(); st == nil || !st.IsGitRepo {
		return true
	}
	ag := s.app.Session(s.sessionID())
	return ag != nil && len(ag.PendingPermissions) > 0
}

// restackDisabled also keeps Restack off while a session of the workspace runs a turn or has prompts queued, which the daemon refuses: that work would land after the old head is recorded.
func (s *shipOps) restackDisabled() bool {
	if s.disabled() {
		return true
	}
	ws := s.app.SelectedWorkspace()
	if ws == nil {
		return true
	}
	for _, a := range s.app.Sessions.Get() {
		if a.WorkspaceID == ws.ID && !a.Archived && (a.Status == protocol.SessionStatusRunning || len(a.QueuedMessages) > 0) {
			return true
		}
	}
	return false
}

// call runs op against the selected workspace off the UI thread, then reports a failure.
func (s *shipOps) call(op func(ctx context.Context, ws protocol.Workspace) error) {
	cl := s.app.Client()
	ws := s.app.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	w := *ws
	s.busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := op(ctx, w)
		s.app.Scope.Post(func() {
			s.busy.Set(false)
			if err != nil {
				s.app.NotifyError(err.Error())
			}
		})
	}()
}

// start resolves the ship target; a policy that confirms opens the sheet, one that does not ships at once.
func (s *shipOps) start(cx *core.Scope) {
	sessionID := s.sessionID()
	s.call(func(ctx context.Context, ws protocol.Workspace) error {
		cl := s.app.Client()
		if cl == nil {
			return nil
		}
		preview, err := cl.ShipWorkspace(ctx, protocol.WorkspaceShipRequest{WorkspaceID: ws.ID, SessionID: sessionID, DryRun: true})
		if err != nil {
			return err
		}
		if !preview.Confirm {
			return s.ship(ctx, cx, ws, sessionID)
		}
		s.app.Scope.Post(func() { s.preview.Set(&preview) })
		return nil
	})
}

func (s *shipOps) confirm(cx *core.Scope) {
	sessionID := ""
	if p := s.preview.GetUntracked(); p != nil && p.Session != nil {
		sessionID = p.Session.ID
	}
	s.preview.Set(nil)
	s.call(func(ctx context.Context, ws protocol.Workspace) error { return s.ship(ctx, cx, ws, sessionID) })
}

func (s *shipOps) ship(ctx context.Context, cx *core.Scope, ws protocol.Workspace, sessionID string) error {
	cl := s.app.Client()
	if cl == nil {
		return nil
	}
	resp, err := cl.ShipWorkspace(ctx, protocol.WorkspaceShipRequest{WorkspaceID: ws.ID, SessionID: sessionID})
	if err != nil {
		return err
	}
	s.app.Scope.Post(func() {
		if resp.Session != nil {
			s.app.NotifyInfo(locales.GitShipSent(cx, resp.Session.Title))
		}
	})
	return nil
}

// restack asks the workspace's session to rewrite the branch's commits; the daemon saves the old head first, so no confirmation is needed.
func (s *shipOps) restack(cx *core.Scope) {
	sessionID := s.sessionID()
	s.call(func(ctx context.Context, ws protocol.Workspace) error {
		cl := s.app.Client()
		if cl == nil {
			return nil
		}
		resp, err := cl.RestackWorkspace(ctx, protocol.WorkspaceRestackRequest{WorkspaceID: ws.ID, SessionID: sessionID})
		if err != nil {
			return err
		}
		s.app.Scope.Post(func() { s.app.NotifyInfo(locales.GitRestackSent(cx, resp.Restack.OldCommits, resp.Session.Title)) })
		s.refresh()
		return nil
	})
}

// button is the git pane header's primary Ship action.
func (s *shipOps) button(cx *core.Scope) core.Node {
	return motion.Action{
		TestID:   "git-ship-btn",
		TextFunc: func() string { return locales.GitShip(cx) },
		Icon:     lucide.Rocket,
		Variant:  ui.ButtonPrimary,
		Size:     ui.SizeSmall,
		Disabled: s.disabled,
		OnPress:  func() { s.start(cx) },
	}
}

// shipTargetText words the ship target for the confirmation sheet.
func shipTargetText(cx *core.Scope, t protocol.ShipTarget) string {
	switch t.Mode {
	case protocol.ShipTrunk:
		return locales.GitShipTargetTrunk(cx, t.Base, t.Remote)
	case protocol.ShipBranchPR:
		if t.PullRequestURL != "" {
			return locales.GitShipTargetBranchUpdate(cx, t.Branch)
		}
		return locales.GitShipTargetBranch(cx, t.Branch, t.Base)
	}
	return locales.GitShipTargetCustom(cx, t.Prompt, t.Branch)
}

// dialog is the confirmation sheet: the target the session delivers to and the session that does it.
func (s *shipOps) dialog(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	preview := func() protocol.WorkspaceShipResponse {
		if p := s.preview.Get(); p != nil {
			return *p
		}
		return protocol.WorkspaceShipResponse{}
	}
	return motion.Dialog{
		TestID:    "git-ship-dialog",
		Open:      func() bool { return s.preview.Get() != nil },
		TitleFunc: func() string { return locales.GitShipTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				s.preview.Set(nil)
			}
		},
		OnConfirm: func() { s.confirm(cx) },
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 6, MinWidth: core.Pt(360)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Icon(lucide.Rocket, 15, colors.Accent),
							core.Text{
								TestID:      "git-ship-target",
								ContentFunc: func() string { return shipTargetText(cx, preview().Target) },
								Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
						},
					},
					core.Text{
						TestID: "git-ship-session",
						ContentFunc: func() string {
							if ag := preview().Session; ag != nil {
								return locales.GitShipSession(cx, ag.Title)
							}
							return locales.GitShipNewSession(cx)
						},
						Style:     core.Style{FontSize: 12},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { s.preview.Set(nil) }},
			motion.Action{TestID: "git-ship-confirm", TextFunc: func() string { return locales.GitShip(cx) }, Icon: lucide.Rocket, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { s.confirm(cx) }},
		},
	}
}

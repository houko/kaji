package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Mute presets the sidebar row and chat header menus offer (Alma tab mute).
const (
	MuteOneHour  = "1h"
	MuteTomorrow = "tomorrow"
	MuteAlways   = "always"
)

// MutePreset is one mute choice and the end it saves (nil: until unmuted).
type MutePreset struct {
	ID    string
	Until *time.Time
}

// MutePresets are the mute choices at now: an hour, until tomorrow morning (09:00, as the snooze preset), and until unmuted.
func MutePresets(now time.Time) []MutePreset {
	hour := now.Add(time.Hour)
	y, m, d := now.Date()
	tomorrow := time.Date(y, m, d+1, 9, 0, 0, 0, now.Location())
	return []MutePreset{
		{ID: MuteOneHour, Until: &hour},
		{ID: MuteTomorrow, Until: &tomorrow},
		{ID: MuteAlways},
	}
}

// SetWorkspaceMute mutes the workspace's notifications until until (nil: until unmuted), or unmutes it when muted is false.
func (s *AppState) SetWorkspaceMute(workspaceID string, muted bool, until *time.Time) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ws, err := cl.SetWorkspaceMute(ctx, protocol.WorkspaceMuteRequest{WorkspaceID: workspaceID, Muted: muted, Until: until})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(ws)
		})
	}()
}

// SetSessionMute mutes one session's notifications until until (nil: until unmuted), or unmutes it when muted is false.
func (s *AppState) SetSessionMute(sessionID string, muted bool, until *time.Time) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a, err := cl.SetSessionMute(ctx, protocol.SessionMuteRequest{SessionID: sessionID, Muted: muted, Until: until})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(a)
		})
	}()
}

// SetWorkspaceColor tints the workspace with a palette colour, or clears its tint when color is empty.
func (s *AppState) SetWorkspaceColor(workspaceID, color string) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ws, err := cl.SetWorkspaceColor(ctx, protocol.WorkspaceColorRequest{WorkspaceID: workspaceID, Color: color})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(ws)
		})
	}()
}

// WorkspaceTint is the palette token the workspace is tinted with, its own or its project's, "" for none (tracked).
func (s *AppState) WorkspaceTint(w protocol.Workspace) string {
	return protocol.WorkspaceTint(w, s.Projects.Get())
}

// WorkspaceLabels are the workspace's labels in its own order, skipping IDs whose label is gone (tracked).
func (s *AppState) WorkspaceLabels(w protocol.Workspace) []protocol.WorkspaceLabel {
	if len(w.LabelIDs) == 0 {
		return nil
	}
	all := s.Labels.Get()
	out := make([]protocol.WorkspaceLabel, 0, len(w.LabelIDs))
	for _, id := range w.LabelIDs {
		for i := range all {
			if all[i].ID == id {
				out = append(out, all[i])
				break
			}
		}
	}
	return out
}

// FilterByLabel narrows the sidebar to the workspaces carrying the label, as a label chip press anywhere does (Amp: clicking a label filters); an empty ID clears the filter.
func (s *AppState) FilterByLabel(labelID string) {
	s.SelectedLabelID.Set(labelID)
	if labelID != "" {
		s.SidebarOpen.Set(true)
	}
}

// SelectedLabel is the label the sidebar is filtered by, if any (tracked).
func (s *AppState) SelectedLabel() (protocol.WorkspaceLabel, bool) {
	id := s.SelectedLabelID.Get()
	if id == "" {
		return protocol.WorkspaceLabel{}, false
	}
	for _, l := range s.Labels.Get() {
		if l.ID == id {
			return l, true
		}
	}
	return protocol.WorkspaceLabel{}, false
}

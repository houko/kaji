package state

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceSchedules(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	schedules := []protocol.Schedule{
		{ID: "later", WorkspaceID: "ws-1", NextRunAt: at(2 * time.Hour)},
		{ID: "event", WorkspaceID: "ws-1"},
		{ID: "soon", WorkspaceID: "ws-1", NextRunAt: at(time.Hour)},
		{ID: "heartbeat", TargetSessionID: "session-1", NextRunAt: at(3 * time.Hour)},
		{ID: "done", WorkspaceID: "ws-1", Completed: true},
		{ID: "other", WorkspaceID: "ws-2"},
		{ID: "other-session", TargetSessionID: "session-2"},
	}
	sessions := []protocol.SessionSnapshot{{ID: "session-1", WorkspaceID: "ws-1"}, {ID: "session-2", WorkspaceID: "ws-2"}}
	var ids []string
	for _, sc := range WorkspaceSchedules(schedules, sessions, "ws-1") {
		ids = append(ids, sc.ID)
	}
	if want := []string{"soon", "later", "heartbeat", "event"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("WorkspaceSchedules = %v, want %v", ids, want)
	}
	if got := WorkspaceSchedules(schedules, sessions, ""); got != nil {
		t.Fatalf("no workspace has no schedules: %v", got)
	}
}

func TestArchivedWorkspaces(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	all := []protocol.Workspace{
		{ID: "old", Archived: true, ArchivedAt: at(-48 * time.Hour)},
		{ID: "live"},
		{ID: "new", Archived: true, ArchivedAt: at(-time.Hour)},
		{ID: "legacy", Archived: true, UpdatedAt: now.Add(-24 * time.Hour)},
	}
	var ids []string
	for _, w := range ArchivedWorkspaces(all) {
		ids = append(ids, w.ID)
	}
	if want := []string{"new", "legacy", "old"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ArchivedWorkspaces = %v, want %v", ids, want)
	}
}

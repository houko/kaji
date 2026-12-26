package screens

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEqualScreensTypes(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	sec1 := state.HomeSectionView{
		Key:   state.HomeNeedsYou,
		Count: 1,
		Rows: []state.HomeRow{{
			Key:       "ws-1",
			Workspace: protocol.Workspace{ID: "ws-1", Title: "A", UpdatedAt: now},
			Session:   protocol.SessionSnapshot{ID: "ag-1", Status: protocol.SessionStatusRunning, UpdatedAt: now},
			Since:     now,
		}},
	}
	sec2 := sec1
	sec2.Rows = append([]state.HomeRow(nil), sec1.Rows...)
	if !equalHomeSectionView(sec1, sec2) {
		t.Fatal("expected equal HomeSectionView")
	}
	sec2.Rows[0].Session.Status = protocol.SessionStatusIdle
	if equalHomeSectionView(sec1, sec2) {
		t.Fatal("expected nested Session.Status change to be detected")
	}

	c1 := state.ControlRow{
		Key:       "workspace:ws-1",
		Workspace: protocol.Workspace{ID: "ws-1", Title: "A"},
		Requests:  []state.ControlRequest{{Key: "req-1", Row: "workspace:ws-1", Since: now}},
		At:        now,
	}
	c2 := c1
	c2.Requests = []state.ControlRequest{{Key: "req-1", Row: "workspace:ws-1", Since: now.Add(time.Second)}}
	if screens.EqualControlRow(c1, c2) {
		t.Fatal("expected ControlRow.Requests change to be detected")
	}
}

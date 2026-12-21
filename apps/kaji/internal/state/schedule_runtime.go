package state

import (
	"context"
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// refreshScheduleRuntime loads the schedule run state of a newly connected host; a daemon without the RPC reports none.
func (s *AppState) refreshScheduleRuntime(cl *client.Client) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		snap, err := cl.ScheduleRuntime(ctx)
		if err != nil {
			snap = protocol.ScheduleRuntimeSnapshot{}
		}
		s.Scope.Post(func() {
			if s.Client() == cl {
				s.ScheduleRuntime.Set(snap)
			}
		})
	}()
}

// handleScheduleRuntime applies a schedule.runtime_snapshot push.
func (s *AppState) handleScheduleRuntime(data json.RawMessage) {
	var snap protocol.ScheduleRuntimeSnapshot
	if json.Unmarshal(data, &snap) == nil {
		s.Scope.Post(func() { s.ScheduleRuntime.Set(snap) })
	}
}

//go:build !js

package schedule

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A schedule that prompts an agent ends with that agent, but not because the agent's record cannot be read for now.
func TestScheduleOutlivesAnUnreadableTarget(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, target := range []string{"bad", "deleted"} {
		if _, err := st.SaveSchedule(protocol.Schedule{ID: "for-" + target, Cron: "0 0 1 1 *", Prompt: "ping", TargetAgentID: target}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.SaveAgent(protocol.AgentSnapshot{ID: "bad", Provider: "demo"}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE agents SET data = '{"id":'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	am, err := agent.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRunner(st, am, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	if sc, err := r.Get("for-deleted"); err != nil || !sc.Completed {
		t.Fatalf("the schedule of a deleted agent = %+v, %v", sc, err)
	}
	if _, err := r.RunOnce("for-bad"); err != nil {
		t.Fatal(err)
	}
	if sc, err := r.Get("for-bad"); err != nil || sc.Completed || sc.LastStatus != protocol.ScheduleRunFailed {
		t.Fatalf("the schedule of an unreadable agent = %+v, %v", sc, err)
	}
}

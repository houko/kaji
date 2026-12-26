//go:build !js

package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestControlTasksSurviveRestart(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	eta := now.Add(time.Hour)
	bound := ControlTask{Key: "PROJ-1", Title: "One", ServerID: "srv", SessionID: "se-1", State: protocol.HookStateRunning, RegisteredAt: now, ETA: &eta}
	pending := ControlTask{Key: "PROJ-2", RegisteredAt: now, Pending: &ControlTaskCreation{
		Request: protocol.CreateWorkspaceRequest{Cwd: "/repo", IdempotencyKey: "control-x", InitialPrompt: "go"}, Title: "Two",
	}}
	for _, task := range []ControlTask{bound, pending, {Key: "PROJ-3", RegisteredAt: now}} {
		if err := st.SaveControlTask(task); err != nil {
			t.Fatal(err)
		}
	}
	bound.State = protocol.HookStateDone
	if err := st.SaveControlTask(bound); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteControlTask("PROJ-3"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.ListControlTasks()
	if err != nil || len(got) != 2 {
		t.Fatalf("tasks = %+v, %v", got, err)
	}
	for _, task := range got {
		want := bound
		if task.Key == pending.Key {
			want = pending
		}
		if !reflect.DeepEqual(task, want) {
			t.Errorf("task = %+v, want %+v", task, want)
		}
	}
}

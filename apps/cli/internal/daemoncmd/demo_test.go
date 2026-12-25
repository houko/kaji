package daemoncmd

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The sample work shows every state the control room lists, and a home that is kept gets it only once.
func TestDemoSampleWork(t *testing.T) {
	home := filepath.Join(t.TempDir(), "demo")
	open := func(check func(sample []protocol.SessionSnapshot) bool) {
		t.Helper()
		ctx, stop := context.WithTimeout(context.Background(), 90*time.Second)
		defer stop()
		err := runDemo(ctx, home, false, func(d *server.Daemon, inv protocol.CreateInvitationResponse) {
			defer stop()
			cl := client.New(client.Options{URL: d.WSURL(), ClientID: "phone", AuthToken: inv.Offer.AuthToken}, client.EventHandlers{})
			if err := cl.Connect(ctx); err != nil {
				t.Error(err)
				return
			}
			defer cl.Close()
			for {
				sessions, err := cl.ListSessions(ctx, "", false)
				if err != nil {
					t.Error("the sample work is not there: ", err)
					return
				}
				// The rehearsal's own staff work outside the sample projects.
				sessions = slices.DeleteFunc(sessions, func(a protocol.SessionSnapshot) bool {
					return a.Cwd != filepath.Join(home, "projects", filepath.Base(a.Cwd))
				})
				if check(sessions) {
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if t.Failed() {
			t.FailNow()
		}
	}
	open(func(sample []protocol.SessionSnapshot) bool {
		states := map[string]int{}
		for _, a := range sample {
			switch {
			case len(a.PendingPermissions) > 0:
				states["permission"]++
			case len(a.PendingQuestions) > 0:
				states["question"]++
			default:
				states[string(a.Status)]++
			}
		}
		return states["permission"] == 1 && states["question"] == 1 && states[string(protocol.SessionStatusRunning)] == 2 && states[string(protocol.SessionStatusIdle)] == 1
	})
	open(func(sample []protocol.SessionSnapshot) bool {
		if len(sample) != len(demoTasks) {
			t.Errorf("a second start has %d sample sessions, want %d", len(sample), len(demoTasks))
		}
		return true
	})
}

// Without --home nothing is left behind.
func TestDemoDeletesItsData(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ctx, stop := context.WithTimeout(context.Background(), 90*time.Second)
	defer stop()
	if err := runDemo(ctx, "", false, func(*server.Daemon, protocol.CreateInvitationResponse) { stop() }); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "kaji-demo-*")); len(left) > 0 {
		t.Fatal("left ", left)
	}
}

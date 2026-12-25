//go:build !js

package session

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestChildWaitingForALockIsNotReportedFinished(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	var waits atomic.Bool
	waits.Store(true)
	parent := createChild(t, mgr, "", "Lead")
	mgr.SetLockWaits(func(string) (string, bool) { return "build", waits.Load() })
	child, err := mgr.Create(protocol.CreateSessionRequest{CallerSessionID: parent.ID, NotifyOnFinish: true, Config: protocol.SessionConfig{Provider: "scripted", Title: "Worker"}, Prompt: "merge it"})
	if err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, child.ID)
	waitFor(t, "the subscription to follow the child", func() bool {
		subs := mgr.FinishSubscriptions(parent.ID)
		return len(subs) == 1 && subs[0].FollowingSince != nil
	})
	if got := sp.requestsFor(parent.ID); len(got) != 0 {
		t.Fatalf("the parent was woken while its child waits: %q", got[0].Prompt)
	}

	waits.Store(false)
	if err := mgr.NotifyLock(child.ID, protocol.SessionNotificationLockGranted, "app", "The lock on app is yours now."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the finish notice", func() bool { return len(sp.requestsFor(parent.ID)) == 1 })
	if got := sp.requestsFor(parent.ID)[0].Prompt; !strings.Contains(got, "Worker") || !strings.Contains(got, "finished") {
		t.Fatalf("finish notice: %q", got)
	}
	turns := sp.requestsFor(child.ID)
	if len(turns) != 2 || !strings.Contains(turns[1].Prompt, `kind="lock"`) || !strings.Contains(turns[1].Prompt, `lock="app"`) || strings.Contains(turns[1].Prompt, "source-session-id") {
		t.Fatalf("lock message: %+v", turns)
	}
	rows := toolRows(t, mgr, child.ID, "lock_granted")
	if len(rows) != 1 || rows[0].Item.Detail.Type != protocol.ToolDetailPlainText || rows[0].Item.Detail.Description != "app" {
		t.Fatalf("timeline rows: %+v", rows)
	}
}

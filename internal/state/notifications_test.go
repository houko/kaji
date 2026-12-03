package state

import (
	"reflect"
	"testing"

	"github.com/yldm/kaji/pkg/protocol"
)

func TestRetireNotifications(t *testing.T) {
	waiting := protocol.AgentSnapshot{ID: "a1", AttentionRequired: true, AttentionReason: "permission:Bash"}
	settled := protocol.AgentSnapshot{ID: "a2"}
	termNeeds := protocol.TerminalInfo{ID: "t1", WorkspaceID: "w1", Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}}

	// First sight: a settled agent's notification from an earlier run retires; a waiting agent's stays.
	retired, live := retireNotifications(nil, []protocol.AgentSnapshot{waiting, settled}, []protocol.TerminalInfo{termNeeds})
	if !reflect.DeepEqual(retired, []string{"agent:a2"}) {
		t.Fatalf("first sight retired %v", retired)
	}
	// Nothing changed: nothing retires again.
	if retired, _ := retireNotifications(live, []protocol.AgentSnapshot{waiting, settled}, []protocol.TerminalInfo{termNeeds}); len(retired) != 0 {
		t.Fatalf("unchanged state retired %v", retired)
	}

	// The permission was answered on another client and the terminal read: both retire.
	answered := waiting
	answered.AttentionRequired, answered.AttentionReason = false, ""
	termRead := termNeeds
	termRead.Activity = &protocol.TerminalActivity{}
	retired, live = retireNotifications(live, []protocol.AgentSnapshot{answered, settled}, []protocol.TerminalInfo{termRead})
	if !reflect.DeepEqual(retired, []string{"agent:a1", "terminal:w1:t1"}) {
		t.Fatalf("cleared attention retired %v", retired)
	}

	// A terminal of another workspace drops out of the list without retiring; a deleted waiting agent retires.
	retired, live = retireNotifications(live, []protocol.AgentSnapshot{waiting}, []protocol.TerminalInfo{termNeeds})
	if len(retired) != 0 {
		t.Fatalf("attention coming back retired %v", retired)
	}
	retired, live = retireNotifications(live, nil, nil)
	if !reflect.DeepEqual(retired, []string{"agent:a1"}) || !live["terminal:w1:t1"] {
		t.Fatalf("deleted agent / unlisted terminal: retired %v live %v", retired, live)
	}
	archived := waiting
	archived.Archived = true
	if retired, _ := retireNotifications(map[string]bool{"agent:a1": true}, []protocol.AgentSnapshot{archived}, nil); !reflect.DeepEqual(retired, []string{"agent:a1"}) {
		t.Fatalf("archived agent retired %v", retired)
	}
}

func TestNotificationPermissionStillMatches(t *testing.T) {
	act := protocol.NotificationAction{Kind: protocol.NotificationActionPermission, RequestID: "p1", OperationText: "go test ./..."}
	one := protocol.AgentSnapshot{PendingPermissions: []protocol.AgentPermissionRequest{{ID: "p1", Command: "go test ./..."}}}
	if !notificationPermissionStillMatches(one, act, protocol.PermissionAllowOnce) {
		t.Fatal("the unchanged request may be allowed")
	}
	changed := protocol.AgentSnapshot{PendingPermissions: []protocol.AgentPermissionRequest{{ID: "p1", Command: "go test ./... && rm -rf ."}}}
	if notificationPermissionStillMatches(changed, act, protocol.PermissionAllowOnce) {
		t.Fatal("a request whose operation differs from the notification must not be allowed")
	}
	if !notificationPermissionStillMatches(changed, act, protocol.PermissionDeny) {
		t.Fatal("denying needs only the request to wait")
	}
	two := one
	two.PendingQuestions = []protocol.AgentQuestionRequest{{ID: "q1"}}
	if notificationPermissionStillMatches(two, act, protocol.PermissionAllowOnce) {
		t.Fatal("allowing needs the request to be the only one waiting")
	}
	if notificationPermissionStillMatches(protocol.AgentSnapshot{}, act, protocol.PermissionDeny) {
		t.Fatal("a request answered elsewhere takes no decision")
	}
}

func TestBuiltinNotificationSounds(t *testing.T) {
	for _, id := range []string{protocol.NotificationSoundChime, protocol.NotificationSoundBell, protocol.NotificationSoundPop} {
		samples, rate, channels, err := decodeWAVFloat32(builtinNotificationSound(id))
		if err != nil || rate != 44100 || channels != 1 || len(samples) < rate/20 {
			t.Fatalf("%s: %d samples at %d Hz x%d: %v", id, len(samples), rate, channels, err)
		}
		peak := float32(0)
		for _, v := range samples {
			peak = max(peak, v, -v)
		}
		if peak < 0.1 || peak > 1 {
			t.Fatalf("%s peaks at %v", id, peak)
		}
	}
}

package state

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRetireNotifications(t *testing.T) {
	waiting := protocol.SessionSnapshot{ID: "a1", AttentionRequired: true, AttentionReason: "permission:Bash"}
	settled := protocol.SessionSnapshot{ID: "a2"}
	termNeeds := protocol.TerminalInfo{ID: "t1", WorkspaceID: "w1", Activity: &protocol.TerminalActivity{AttentionReason: protocol.TerminalAttentionNeedsInput}}

	// First full list: a settled session's notification from an earlier run retires; a waiting session's stays.
	retired, live := retireNotifications(nil, []protocol.SessionSnapshot{waiting, settled}, []protocol.TerminalInfo{termNeeds}, true)
	if !reflect.DeepEqual(retired, []string{"session:a2"}) {
		t.Fatalf("first sight retired %v", retired)
	}
	// Nothing changed: nothing retires again; a session that appears later settled leaves its notification alone, as it may be showing it this frame.
	fresh := protocol.SessionSnapshot{ID: "a3"}
	if retired, _ := retireNotifications(live, []protocol.SessionSnapshot{waiting, settled, fresh}, []protocol.TerminalInfo{termNeeds}, false); len(retired) != 0 {
		t.Fatalf("unchanged state retired %v", retired)
	}

	// The permission was answered on another client and the terminal read: both retire.
	answered := waiting
	answered.AttentionRequired, answered.AttentionReason = false, ""
	termRead := termNeeds
	termRead.Activity = &protocol.TerminalActivity{}
	retired, live = retireNotifications(live, []protocol.SessionSnapshot{answered, settled}, []protocol.TerminalInfo{termRead}, false)
	if !reflect.DeepEqual(retired, []string{"session:a1", "terminal:w1:t1"}) {
		t.Fatalf("cleared attention retired %v", retired)
	}

	// A terminal of another workspace drops out of the list without retiring; a deleted waiting session retires.
	retired, live = retireNotifications(live, []protocol.SessionSnapshot{waiting}, []protocol.TerminalInfo{termNeeds}, false)
	if len(retired) != 0 {
		t.Fatalf("attention coming back retired %v", retired)
	}
	retired, live = retireNotifications(live, nil, nil, false)
	if !reflect.DeepEqual(retired, []string{"session:a1"}) || live["terminal:w1:t1"] != protocol.TerminalAttentionNeedsInput {
		t.Fatalf("deleted session / unlisted terminal: retired %v live %v", retired, live)
	}
	// An answered permission whose session finishes before the app sees it settle retires too.
	finished := waiting
	finished.AttentionReason = protocol.AttentionFinished
	if retired, _ := retireNotifications(map[string]string{"session:a1": protocol.AttentionPermission}, []protocol.SessionSnapshot{finished}, nil, false); !reflect.DeepEqual(retired, []string{"session:a1"}) {
		t.Fatalf("permission then finish retired %v", retired)
	}
	archived := waiting
	archived.Archived = true
	if retired, _ := retireNotifications(map[string]string{"session:a1": protocol.AttentionPermission}, []protocol.SessionSnapshot{archived}, nil, false); !reflect.DeepEqual(retired, []string{"session:a1"}) {
		t.Fatalf("archived session retired %v", retired)
	}
}

func TestNotificationPermissionStillMatches(t *testing.T) {
	act := protocol.NotificationAction{Kind: protocol.NotificationActionPermission, RequestID: "p1", OperationText: "go test ./..."}
	one := protocol.SessionSnapshot{PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1", Command: "go test ./..."}}}
	if !notificationPermissionStillMatches(one, act, protocol.PermissionAllowOnce) {
		t.Fatal("the unchanged request may be allowed")
	}
	changed := protocol.SessionSnapshot{PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1", Command: "go test ./... && rm -rf ."}}}
	if notificationPermissionStillMatches(changed, act, protocol.PermissionAllowOnce) {
		t.Fatal("a request whose operation differs from the notification must not be allowed")
	}
	if !notificationPermissionStillMatches(changed, act, protocol.PermissionDeny) {
		t.Fatal("denying needs only the request to wait")
	}
	two := one
	two.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q1"}}
	if notificationPermissionStillMatches(two, act, protocol.PermissionAllowOnce) {
		t.Fatal("allowing needs the request to be the only one waiting")
	}
	if notificationPermissionStillMatches(protocol.SessionSnapshot{}, act, protocol.PermissionDeny) {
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

// TestBuiltinNotificationSoundFiles checks that the WAVs under resources/ the notification plays are the sounds the app plays itself, to within a step of rounding, as the platforms' math may round a sample apart.
func TestBuiltinNotificationSoundFiles(t *testing.T) {
	for _, id := range []string{protocol.NotificationSoundChime, protocol.NotificationSoundBell, protocol.NotificationSoundPop} {
		data, err := os.ReadFile(filepath.Join("..", "..", "resources", filepath.FromSlash(notificationSoundFile(id))))
		if err != nil {
			t.Fatal(err)
		}
		want := builtinNotificationSound(id)
		if len(data) != len(want) || string(data[:44]) != string(want[:44]) {
			t.Fatalf("%s: the bundled file has another format or length (%d bytes, want %d)", id, len(data), len(want))
		}
		for i := 44; i+1 < len(data); i += 2 {
			got, w := int16(uint16(data[i])|uint16(data[i+1])<<8), int16(uint16(want[i])|uint16(want[i+1])<<8)
			if d := int(got) - int(w); d < -1 || d > 1 {
				t.Fatalf("%s: sample %d is %d, want %d", id, (i-44)/2, got, w)
			}
		}
	}
}

package hub

import "testing"

func TestPushPayloads(t *testing.T) {
	alert := pushMessage{title: "Session needs permission", body: "Bash - ls", data: map[string]any{"notificationId": "session:a1"}, categoryID: "session-permission"}
	p := expoPayload("ExponentPushToken[x]", alert)
	if p["title"] != alert.title || p["categoryId"] != "session-permission" || p["sound"] != "default" {
		t.Fatalf("expo alert: %+v", p)
	}
	if p := expoPayload("ExponentPushToken[x]", pushMessage{title: "t"}); p["categoryId"] != nil {
		t.Fatalf("a push without an action names no category: %+v", p)
	}
	dismiss := pushMessage{data: map[string]any{"type": "dismiss", "notificationId": "session:a1"}, dismiss: true}
	p = expoPayload("ExponentPushToken[x]", dismiss)
	if p["title"] != nil || p["body"] != nil || p["sound"] != nil || p["_contentAvailable"] != true {
		t.Fatalf("an expo dismissal must be data-only: %+v", p)
	}
	if w := webhookPayload("tok", dismiss); w["type"] != "dismiss" || w["title"] != nil {
		t.Fatalf("webhook dismissal: %+v", w)
	}
	if !isExpoToken("ExpoPushToken[y]") || isExpoToken("plain") {
		t.Fatal("expo token detection")
	}
}

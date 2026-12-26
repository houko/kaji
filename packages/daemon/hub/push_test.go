package hub

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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

// expoAnswers answers a push to each token like Expo does: with status 200 and a ticket that says whether it took the message.
type expoAnswers map[string]string

func (a expoAnswers) RoundTrip(req *http.Request) (*http.Response, error) {
	var msg struct {
		To string `json:"to"`
	}
	if err := json.NewDecoder(req.Body).Decode(&msg); err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(a[msg.To])), Request: req}, nil
}

func TestPushForgetsATokenExpoNoLongerKnows(t *testing.T) {
	const live, dead, busy = "ExponentPushToken[live]", "ExponentPushToken[dead]", "ExponentPushToken[busy]"
	answers := expoAnswers{
		live: `{"data":{"status":"ok","id":"ticket"}}`,
		dead: `{"data":{"status":"error","message":"not a registered push notification recipient","details":{"error":"DeviceNotRegistered"}}}`,
		busy: `{"data":{"status":"error","message":"too many messages","details":{"error":"MessageRateExceeded"}}}`,
	}
	for _, tc := range []struct {
		name         string
		tokens, left []string
		sent         int
	}{
		{"one device", []string{dead}, nil, 0},
		{"several devices", []string{live, dead, busy}, []string{busy, live}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			m := NewManager(st)
			m.httpCli = &http.Client{Transport: answers}
			for _, token := range tc.tokens {
				if _, err := m.RegisterPushDevice(protocol.PushDevice{Token: token, Platform: "ios"}); err != nil {
					t.Fatal(err)
				}
			}
			sent, err := m.SendPushNotification(t.Context(), "Done", "The session finished", nil)
			if err != nil || sent != tc.sent {
				t.Errorf("sent %d, %v; want %d", sent, err, tc.sent)
			}
			devices, err := m.ListPushDevices()
			if err != nil {
				t.Fatal(err)
			}
			var left []string
			for _, d := range devices {
				left = append(left, d.Token)
			}
			slices.Sort(left)
			if !slices.Equal(left, tc.left) {
				t.Errorf("devices left: %v, want %v", left, tc.left)
			}
		})
	}
}

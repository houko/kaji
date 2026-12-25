//go:build !js && !ios && !android

package control

import (
	"encoding/json"
	"testing"
)

func TestParseHealthFastParity(t *testing.T) {
	cases := []struct {
		raw      string
		serverID string
	}{
		{`{"status":"ok","serverId":"srv-1"}`, "srv-1"},
		{`{"status":"ok","serverId":"srv-1"}`, "srv-2"},
		{`{"status":"ok","serverId":"srv-1"}`, ""},
		{`{"serverId":"srv-1","status":"ok","version":2,"ready":true}`, "srv-1"},
		{`{"status":"degraded","serverId":"srv-1"}`, "srv-1"},
		{`{"status":"ok","serverId":"srv-\u0031"}`, "srv-1"},
		{`{"status":"ok","nested":{"a":1},"serverId":"srv-1"}`, "srv-1"},
		{`not json`, "srv-1"},
		{`{"status":"ok"} trailing`, ""},
	}
	for _, tc := range cases {
		var body struct {
			Status   string `json:"status"`
			ServerID string `json:"serverId"`
		}
		want := json.Unmarshal([]byte(tc.raw), &body) == nil && body.Status == "ok" && (tc.serverID == "" || body.ServerID == tc.serverID)
		got, handled := parseHealthFast([]byte(tc.raw), tc.serverID)
		if !handled {
			got = want
		}
		if got != want {
			t.Errorf("parseHealthFast(%q, %q) = %v (handled=%v), want %v", tc.raw, tc.serverID, got, handled, want)
		}
	}
}

package browsertools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWriteJSONStringParityWithJSONMarshal(t *testing.T) {
	inputs := []string{
		"",
		"Simple ASCII Title 123",
		`Quote "here" and slash \there`,
		`<script>&"test"'</script>`,
		"line1\nline2\t\r\x00\x1f",
		"日本語タイトル 🚀",
		"line\u2028sep\u2029end",
	}
	for _, in := range inputs {
		wantBytes, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		writeJSONString(&b, in)
		if got := b.String(); got != string(wantBytes) {
			t.Errorf("writeJSONString(%q) = %s, want %s", in, got, string(wantBytes))
		}
	}
}

func TestSummarizeAllCommandsAndParity(t *testing.T) {
	host := &protocol.BrowserHostTarget{BrowserHostID: "h1", Label: "Kaji <Main>", CanOpenTabs: true}
	cases := []struct {
		name string
		resp protocol.BrowserAutomationResponse
		want string
	}{
		{
			name: "select",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdSelect, Value: "us", Ref: "@e1"}),
			want: "Selected us in browser element @e1.",
		},
		{
			name: "hover",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdHover, Ref: "@e2"}),
			want: "Hovered browser element @e2.",
		},
		{
			name: "drag",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdDrag, SourceRef: "@e1", TargetRef: "@e2"}),
			want: "Dragged browser element @e1 to @e2.",
		},
		{
			name: "scroll_ref",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdScroll, Ref: "@e3", DeltaX: 12.500, DeltaY: -100.0}),
			want: "Scrolled browser element @e3 by 12.5, -100.",
		},
		{
			name: "scroll_page",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdScroll, DeltaX: 0, DeltaY: 3.125}),
			want: "Scrolled browser by 0, 3.125.",
		},
		{
			name: "resize",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdResize, Width: 1280, Height: 720}),
			want: "Resized browser viewport to 1280x720.",
		},
		{
			name: "evaluate_truncated",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdEvaluate, ResultJSON: `{"a":1}`, Truncated: true}),
			want: "Browser evaluate returned:\n{\"a\":1}\nResult was truncated.",
		},
		{
			name: "logs_empty",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdLogs}),
			want: "Read 0 console logs and 0 network entries.",
		},
		{
			name: "logs_singular_and_json",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{
				Command: protocol.BrowserCmdLogs,
				Console: []protocol.BrowserConsoleLogEntry{{Level: "info", Message: "ok"}},
				Network: []protocol.BrowserNetworkLogEntry{{URL: "https://example.com", Method: "GET", Status: 200}},
			}),
			want: func() string {
				body, _ := json.MarshalIndent(map[string]any{
					"console": []protocol.BrowserConsoleLogEntry{{Level: "info", Message: "ok"}},
					"network": []protocol.BrowserNetworkLogEntry{{URL: "https://example.com", Method: "GET", Status: 200}},
				}, "", "  ")
				return "Read 1 console log and 1 network entry.\n" + string(body)
			}(),
		},
		{
			name: "list_tabs_special_chars",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{
				Command: protocol.BrowserCmdListTabs,
				Tabs: []protocol.BrowserTabInfo{
					{BrowserID: "t1", Title: `A & "B"`, URL: "https://a.test", IsActive: true, BrowserHost: host},
					{BrowserID: "t2", Title: "", URL: "https://b.test"},
				},
			}),
			want: "Found 2 Kaji browser tabs. Use these browserId values for tab-scoped browser tools.\n" +
				`- browserId=t1 active title="A \u0026 \"B\"" url=https://a.test host="Kaji \u003cMain\u003e"` + "\n" +
				`- browserId=t2 title="Untitled" url=https://b.test host=""`,
		},
		{
			name: "snapshot_with_dialogs",
			resp: protocol.BrowserAutomationResponse{
				RequestID: "r",
				OK:        true,
				Result: &protocol.BrowserAutomationResult{
					Command:  protocol.BrowserCmdSnapshot,
					Title:    "Home",
					URL:      "https://example.com",
					Snapshot: "- button",
					Stats:    &protocol.BrowserSnapshotStats{NodeCount: 1, RefCount: 2},
				},
				Dialogs: []protocol.BrowserDialogEvent{
					{Action: "accepted", Type: "alert", Message: "hi"},
					{Action: "dismissed", Type: "confirm", Message: "sure?"},
				},
			},
			want: "Snapshot captured 1 node with 2 refs.\nTitle: Home\nURL: https://example.com\n\n- button\nHandled browser dialogs: accepted alert \"hi\"; dismissed confirm \"sure?\".",
		},
		{
			name: "upload_plural",
			resp: protocol.BrowserSuccess("r", protocol.BrowserAutomationResult{Command: protocol.BrowserCmdUpload, Ref: "@e9", FilePaths: []string{"a.txt", "b.txt"}}),
			want: "Uploaded 2 files to browser element @e9.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Summarize(tc.resp); got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}

	hostsText := SummarizeHosts([]protocol.BrowserHostTarget{
		{BrowserHostID: "h1", Label: "Desktop", CanOpenTabs: true},
		{BrowserHostID: "h2", Label: "Viewer", CanOpenTabs: false},
	})
	wantHosts := "Connected browser hosts\n- Desktop (h1)\n- Viewer (h2) (cannot open tabs)"
	if hostsText != wantHosts {
		t.Fatalf("SummarizeHosts = %q, want %q", hostsText, wantHosts)
	}
}

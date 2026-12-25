package theme

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestToolStatusMark checks what a row shows of a call's status and what assistive technology hears of it.
func TestToolStatusMark(t *testing.T) {
	var item *core.Signal[protocol.TimelineItem]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		item = core.NewSignalFunc(cx, protocol.TimelineItem{}, nil)
		return core.View{TestID: "row", Children: []core.Node{ToolStatusMark(cx, item.Get)}}
	}, nsgotest.Environment(core.Environment{Locale: "ja"}))
	zero, exit := 0, 2
	for _, tc := range []struct {
		status protocol.ToolCallStatus
		detail *protocol.ToolCallDetail
		id     string
		label  string
		text   string
	}{
		{status: protocol.ToolCallRunning, id: "tool-status-running", label: "実行中"},
		{status: protocol.ToolCallCompleted, id: "tool-status-completed", label: "完了"},
		{status: protocol.ToolCallFailed, id: "tool-status-failed", label: "失敗"},
		{status: protocol.ToolCallFailed, detail: &protocol.ToolCallDetail{ExitCode: &exit, Output: "no such file"}, id: "tool-status-failed", label: "失敗、終了コード 2"},
		{status: protocol.ToolCallFailed, detail: &protocol.ToolCallDetail{Output: "\nno such file\nmore"}, id: "tool-status-failed", label: "失敗: no such file"},
		{status: protocol.ToolCallFailed, detail: &protocol.ToolCallDetail{ExitCode: &zero, Output: "no such file"}, id: "tool-status-failed", label: "失敗: no such file"},
		{status: protocol.ToolCallCompleted, detail: &protocol.ToolCallDetail{ExitCode: &exit}, id: "tool-status-failed", label: "失敗、終了コード 2"},
		{status: protocol.ToolCallWaiting, id: "tool-status-text", text: "待機中"},
		{status: protocol.ToolCallCanceled, id: "tool-status-text", text: "キャンセル"},
		{status: "paused", id: "tool-status-text", text: "paused"},
	} {
		app.Post(func() { item.Set(protocol.TimelineItem{ToolStatus: tc.status, Detail: tc.detail}) })
		app.Settle()
		if !app.Exists("id:" + tc.id) {
			t.Errorf("%s shows no %s", tc.status, tc.id)
			continue
		}
		if got := app.Find("id:" + tc.id).Props.Label; got != tc.label {
			t.Errorf("%s is called %q, want %q", tc.status, got, tc.label)
		}
		if got := app.Exists("id:row >> text:/./"); got != (tc.text != "") {
			t.Errorf("%s shows a word: %v", tc.status, got)
		}
		if tc.text != "" && !app.Exists("id:row >> text:"+tc.text) {
			t.Errorf("%s does not say %q", tc.status, tc.text)
		}
	}
	app.Post(func() { item.Set(protocol.TimelineItem{}) })
	app.Settle()
	if app.Exists("id:row >> *") {
		t.Error("a call without a status has a mark")
	}
}

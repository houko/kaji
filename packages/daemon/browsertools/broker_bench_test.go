package browsertools

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkBrokerExecute(b *testing.B) {
	broker := NewBroker(time.Second)
	host := HostClient{
		ConnectionID:      "c1",
		HostKind:          "Kaji",
		SupportedCommands: protocol.BrowserAutomationCommandNames,
		Send: func(req protocol.BrowserAutomationRequest) error {
			broker.Receive(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{
				Command:   req.Command.Command,
				BrowserID: req.Command.BrowserID,
				Ref:       req.Command.Ref,
			}), "c1")
			return nil
		},
	}
	broker.Register(host)
	ctx := context.Background()
	in := ExecuteInput{
		Command: protocol.BrowserAutomationCommand{
			Command:   protocol.BrowserCmdClick,
			BrowserID: tabA,
			Ref:       "@e1",
		},
		SessionID:   "s1",
		WorkspaceID: "w1",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp := broker.Execute(ctx, in)
		if !resp.OK {
			b.Fatalf("execute failed: %+v", resp.Error)
		}
	}
}

func BenchmarkBrokerExecuteListTabsMultiHost(b *testing.B) {
	broker := NewBroker(time.Second)
	for i := range 4 {
		connID := fmt.Sprintf("c%d", i)
		tabID := fmt.Sprintf("%d1111111-1111-4111-8111-111111111111", i+1)
		broker.Register(HostClient{
			ConnectionID:      connID,
			HostKind:          "Kaji",
			Label:             fmt.Sprintf("Window %d", i+1),
			SupportedCommands: protocol.BrowserAutomationCommandNames,
			Send: func(req protocol.BrowserAutomationRequest) error {
				broker.Receive(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{
					Command: protocol.BrowserCmdListTabs,
					Tabs: []protocol.BrowserTabInfo{
						{BrowserID: tabID, Title: "Dashboard", URL: "http://localhost:3000", IsActive: i == 0},
					},
				}), connID)
				return nil
			},
		})
	}
	ctx := context.Background()
	in := ExecuteInput{
		Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		resp := broker.Execute(ctx, in)
		if !resp.OK || len(resp.Result.Tabs) != 4 {
			b.Fatalf("list_tabs failed: %+v", resp)
		}
	}
}

func BenchmarkBrokerRegisterUnregister(b *testing.B) {
	broker := NewBroker(time.Second)
	client := HostClient{
		ConnectionID:      "c1",
		HostKind:          "Kaji",
		InstanceID:        "window-1",
		SupportedCommands: protocol.BrowserAutomationCommandNames,
		Send:              func(protocol.BrowserAutomationRequest) error { return nil },
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, unreg := broker.Register(client)
		unreg()
	}
}

func BenchmarkSummarizeSnapshot(b *testing.B) {
	snap := strings.Repeat("- button \"Submit\" [ref=@e12]\n", 512)
	resp := protocol.BrowserSuccess("req-1", protocol.BrowserAutomationResult{
		Command:  protocol.BrowserCmdSnapshot,
		Title:    "Kaji Workspace Dashboard",
		URL:      "http://localhost:3000/workspaces/main",
		Snapshot: snap,
		Stats:    &protocol.BrowserSnapshotStats{NodeCount: 512, RefCount: 128},
	})
	resp.Dialogs = []protocol.BrowserDialogEvent{{Type: "alert", Message: "Saved changes", Action: "accepted"}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Summarize(resp)
	}
}

func BenchmarkSummarizeListTabs(b *testing.B) {
	tabs := make([]protocol.BrowserTabInfo, 20)
	host := &protocol.BrowserHostTarget{BrowserHostID: "host-1", Label: "Kaji Desktop", CanOpenTabs: true}
	for i := range tabs {
		tabs[i] = protocol.BrowserTabInfo{
			BrowserID:   fmt.Sprintf("tab-%02d", i),
			Title:       fmt.Sprintf("Project Page %d", i),
			URL:         fmt.Sprintf("https://example.com/page/%d", i),
			IsActive:    i == 0,
			BrowserHost: host,
		}
	}
	resp := protocol.BrowserSuccess("req-1", protocol.BrowserAutomationResult{
		Command: protocol.BrowserCmdListTabs,
		Tabs:    tabs,
	})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Summarize(resp)
	}
}

func BenchmarkSummarizeClick(b *testing.B) {
	resp := protocol.BrowserSuccess("req-1", protocol.BrowserAutomationResult{
		Command: protocol.BrowserCmdClick,
		Ref:     "@e42",
	})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Summarize(resp)
	}
}

func BenchmarkSummarizeScroll(b *testing.B) {
	resp := protocol.BrowserSuccess("req-1", protocol.BrowserAutomationResult{
		Command: protocol.BrowserCmdScroll,
		Ref:     "@e7",
		DeltaX:  12.5,
		DeltaY:  -480.0,
	})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Summarize(resp)
	}
}

func BenchmarkSummarizeLogs(b *testing.B) {
	console := make([]protocol.BrowserConsoleLogEntry, 20)
	network := make([]protocol.BrowserNetworkLogEntry, 20)
	for i := range 20 {
		console[i] = protocol.BrowserConsoleLogEntry{Level: "info", Message: "rendered frame"}
		network[i] = protocol.BrowserNetworkLogEntry{Method: "GET", URL: "https://example.com/api", Status: 200}
	}
	resp := protocol.BrowserSuccess("req-1", protocol.BrowserAutomationResult{
		Command: protocol.BrowserCmdLogs,
		Console: console,
		Network: network,
	})
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = Summarize(resp)
	}
}

func BenchmarkSummarizeHosts(b *testing.B) {
	hosts := make([]protocol.BrowserHostTarget, 8)
	for i := range hosts {
		hosts[i] = protocol.BrowserHostTarget{
			BrowserHostID: fmt.Sprintf("host-%d", i),
			Label:         fmt.Sprintf("Kaji Window %d", i),
			CanOpenTabs:   i%2 == 0,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = SummarizeHosts(hosts)
	}
}

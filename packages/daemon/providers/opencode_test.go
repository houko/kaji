//go:build unix && !js

package providers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOpenCodeTurnsCarryTheSessionsMcpServers(t *testing.T) {
	bin := writeHelperWrapper(t, "opencode-v2")
	servers := map[string]protocol.McpServerConfig{"kaji": {Type: "http", URL: "http://127.0.0.1:1/mcp?callerSessionId=a", Headers: map[string]string{"Authorization": "Bearer token-a"}}}
	for name, tc := range map[string]struct {
		conf   protocol.ProviderUserConf
		launch LaunchOverride
	}{
		"default binary":  {conf: protocol.ProviderUserConf{BinaryPath: bin}},
		"profile command": {launch: LaunchOverride{Command: []string{bin}}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := NewOpenCodeProvider(tc.conf).RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", McpServers: servers, Launch: tc.launch}, newRecordingSink())
			want := "hi|kaji http://127.0.0.1:1/mcp?callerSessionId=a Authorization=Bearer token-a"
			if err != nil || res.LastText != want {
				t.Fatalf("reply = %q, %v; want %q", res.LastText, err, want)
			}
			if res.Persistence == nil || res.Persistence.Provider != "opencode" || res.Persistence.ProviderSessionID != "ses_2" {
				t.Fatalf("persistence = %+v", res.Persistence)
			}
		})
	}
}

func TestOpenCodeCompactRunsTheCompactCommand(t *testing.T) {
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "opencode-v2")})
	session := &protocol.SessionPersistenceHandle{Provider: "opencode", ProviderSessionID: "ses_2"}
	res, err := oc.Compact(context.Background(), CompactRequest{TurnRequest: TurnRequest{Cwd: t.TempDir(), Resume: session, SystemPrompt: "rules"}}, newRecordingSink())
	if err != nil || res.LastText != "/compact|" {
		t.Fatalf("compact prompt = %q, %v", res.LastText, err)
	}
	if _, err := oc.Compact(context.Background(), CompactRequest{}, newRecordingSink()); err == nil {
		t.Fatal("a session without a provider session has nothing to compact")
	}
}

func TestOpenCodeRefusesVersion1(t *testing.T) {
	bin := writeHelperWrapper(t, "opencode-v2")
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	req := TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}
	t.Setenv("FAKE_VERSION", "1.19.6")
	if _, err := oc.RunTurn(context.Background(), req, newRecordingSink()); err == nil || !strings.Contains(err.Error(), "OpenCode 1.19.6 is not supported") {
		t.Fatalf("turn on version 1: %v", err)
	}
	if _, err := oc.FetchCatalog(context.Background(), LaunchOverride{}); err == nil {
		t.Fatal("the catalog of version 1 must be refused")
	}
	// Upgrading takes effect without a restart, and a version nobody can read is not held against the binary.
	for _, version := range []string{"opencode v2.5.1", "dev build"} {
		t.Setenv("FAKE_VERSION", version)
		if _, err := oc.RunTurn(context.Background(), req, newRecordingSink()); err != nil {
			t.Fatalf("turn on %q: %v", version, err)
		}
	}
}

// An upgrade made outside Kaji shows up in the provider list without a daemon restart.
func TestOpenCodeSnapshotFollowsAnUpgrade(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "opencode")
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	for i, tc := range []struct {
		version string
		status  protocol.ProviderStatus
	}{{"1.19.6", protocol.ProviderStatusUnavailable}, {"opencode v2.5.1", protocol.ProviderStatusReady}} {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho '"+tc.version+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(bin, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		snap := oc.Snapshot(context.Background())
		for deadline := time.Now().Add(10 * time.Second); snap.Version == "" && time.Now().Before(deadline); snap = oc.Snapshot(context.Background()) {
			time.Sleep(10 * time.Millisecond)
		}
		if snap.Version != tc.version || snap.Status != tc.status || (snap.Error != "") != (tc.status == protocol.ProviderStatusUnavailable) {
			t.Fatalf("snapshot of %q = %q %s %q", tc.version, snap.Version, snap.Status, snap.Error)
		}
	}
}

func TestOpenCodeListsAndReadsSessions(t *testing.T) {
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "opencode-v2")})
	list, err := oc.ListProviderSessions(context.Background(), t.TempDir())
	if err != nil || len(list) != 1 || list[0].ProviderSessionID != "ses_2" || list[0].Title != "Repo tour" || list[0].UpdatedAt.IsZero() {
		t.Fatalf("sessions = %+v, %v; want the parent session only", list, err)
	}
	items, err := oc.ReadSessionHistory(context.Background(), "ses_2", t.TempDir())
	if err != nil || len(items) != 4 {
		t.Fatalf("history = %+v, %v", items, err)
	}
	if items[1].Type != protocol.TimelineUserMessage || items[1].Text != "Explain this repo" || items[3].Type != protocol.TimelineAssistantMessage || items[3].Text != "It is Kaji." {
		t.Fatalf("messages = %+v", items)
	}
	if tool := items[2]; tool.Type != protocol.TimelineToolCall || tool.ToolStatus != protocol.ToolCallCompleted || tool.Detail == nil || tool.Detail.Output != "# Kaji" {
		t.Fatalf("tool = %+v", tool)
	}
}

func TestOpenCodeRewindFallsBackToTheTranscript(t *testing.T) {
	p := newProfileProvider("opencode", "opencode", NewOpenCodeProvider(protocol.ProviderUserConf{}), protocol.ProviderUserConf{})
	session := &protocol.SessionPersistenceHandle{Provider: "opencode", ProviderSessionID: "ses_2"}
	if _, err := p.RewindConversation(context.Background(), RewindRequest{Mode: "both", ProviderSession: session, DropTurns: 1}); !errors.Is(err, ErrRewindUnsupported) {
		t.Fatalf("rewind err = %v, want ErrRewindUnsupported", err)
	}
}

// Reopening a session must not repeat the earlier conversation as output of the new turn, whichever call the agent offers.
func TestACPResumeDoesNotRepeatHistory(t *testing.T) {
	for name, tc := range map[string]struct{ noResume, method string }{
		"resume":    {"", "session/resume"},
		"load only": {"1", "session/load"},
	} {
		t.Run(name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			t.Setenv("FAKE_CALLS", calls)
			t.Setenv("FAKE_NO_RESUME", tc.noResume)
			p := NewACPProvider(ACPProviderSpec{ID: "x", Label: "X", Command: writeHelperWrapper(t, "opencode-v2"), Args: []string{"acp"}}, protocol.ProviderUserConf{})
			sink := newRecordingSink()
			res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "next", Resume: &protocol.SessionPersistenceHandle{ProviderSessionID: "ses_2"}}, sink)
			if err != nil || res.LastText != "next|" || sink.assistant != "next|" {
				t.Fatalf("reply = %q, streamed %q, %v", res.LastText, sink.assistant, err)
			}
			got, _ := os.ReadFile(calls)
			if want := "initialize\n" + tc.method + "\nsession/prompt\n"; string(got) != want {
				t.Fatalf("calls = %q, want %q", got, want)
			}
		})
	}
}

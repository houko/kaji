//go:build !js

package mcp

import (
	"context"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkSessionServerCallerDeferred(b *testing.B) {
	cfg := protocol.DaemonConfig{
		Providers: map[string]protocol.ProviderUserConf{
			"demo": {KajiTools: &protocol.KajiToolsPolicy{Mode: protocol.KajiToolsModeDeferred}},
		},
	}
	srv := newBenchServer(b, cfg)
	a, err := srv.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-bench",
		Cwd:         b.TempDir(),
		Prompt:      "hi",
		Config:      protocol.SessionConfig{Provider: "demo", Title: "Bench"},
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := srv.SessionServer(a.ID)
		if s == nil {
			b.Fatal("nil server")
		}
	}
}

func BenchmarkToolNamesCaller(b *testing.B) {
	cfg := protocol.DaemonConfig{
		Providers: map[string]protocol.ProviderUserConf{
			"demo": {KajiTools: &protocol.KajiToolsPolicy{Mode: protocol.KajiToolsModeDeferred}},
		},
	}
	srv := newBenchServer(b, cfg)
	a, err := srv.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-bench",
		Cwd:         b.TempDir(),
		Prompt:      "hi",
		Config:      protocol.SessionConfig{Provider: "demo", Title: "Bench"},
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		names := srv.ToolNames(a.ID)
		if len(names) == 0 {
			b.Fatal("empty")
		}
	}
}

type noopComputerTools struct{}

func (noopComputerTools) Displays(remotedesktop.Controller) ([]protocol.RemoteDisplay, error) {
	return []protocol.RemoteDisplay{
		{ID: 1, Width: 1280, Height: 800, Scale: 2, Primary: true},
		{ID: protocol.FirstDeviceDisplayID, Width: 1080, Height: 2160, Scale: 1, Name: "Pixel 9"},
	}, nil
}

func (noopComputerTools) Screenshot(remotedesktop.Controller, int) (remotedesktop.SessionShot, error) {
	return remotedesktop.SessionShot{
		JPEG:    []byte{0xff, 0xd8, 0xff, 0xd9},
		Width:   1280,
		Height:  800,
		Display: protocol.RemoteDisplay{ID: 1, Width: 1280, Height: 800, Scale: 2, Primary: true},
		CursorX: 100,
		CursorY: 50,
	}, nil
}

func (noopComputerTools) Input(remotedesktop.Controller, int, protocol.RemoteDesktopInput) error {
	return nil
}

func (noopComputerTools) CanReadControls() bool { return false }

func (noopComputerTools) Controls(remotedesktop.Controller, string, string, bool) (remotedesktop.ControlList, error) {
	return remotedesktop.ControlList{}, nil
}

func (noopComputerTools) ControlDo(remotedesktop.Controller, int, string) error { return nil }

func (noopComputerTools) ControlText(remotedesktop.Controller, int, string) error { return nil }

func BenchmarkComputerTools(b *testing.B) {
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	reg := providers.NewPracticeRegistry()
	b.Cleanup(func() { reg.Close() })
	am, err := session.NewManager(st, reg)
	if err != nil {
		b.Fatal(err)
	}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{
		Profiles: profiles.NewManager(st),
		Computer: noopComputerTools{},
		Config:   func() protocol.DaemonConfig { return protocol.DaemonConfig{} },
	})
	a, err := srv.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-comp",
		Cwd:         b.TempDir(),
		Prompt:      "hi",
		Config:      protocol.SessionConfig{Provider: "demo", Title: "CompBench"},
	})
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stT, ctT := sdkmcp.NewInMemoryTransports()
	if _, err := srv.SessionServer(a.ID).Connect(ctx, stT, nil); err != nil {
		b.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "bench", Version: "1"}, nil).Connect(ctx, ctT, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer cs.Close()

	calls := []*sdkmcp.CallToolParams{
		{Name: "computer_displays", Arguments: map[string]any{}},
		{Name: "computer_click", Arguments: map[string]any{"x": 400, "y": 300, "clicks": 2}},
		{Name: "computer_type", Arguments: map[string]any{"text": "Hello world from Kaji computer use benchmark!"}},
		{Name: "computer_key", Arguments: map[string]any{"key": "c", "modifiers": []string{"cmd", "shift"}}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cs.CallTool(ctx, calls[i%len(calls)])
		if err != nil || res.IsError {
			b.Fatalf("call failed: err=%v res=%+v", err, res)
		}
	}
}

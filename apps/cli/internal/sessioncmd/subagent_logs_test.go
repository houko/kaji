//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// talkativeProvider has a subagent that says more than one page of its transcript holds.
type talkativeProvider struct{ *providers.MockProvider }

func (talkativeProvider) RunTurn(_ context.Context, req providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	req.Background.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "sub", Status: protocol.ProviderSubagentCompleted})
	for i := range 20 {
		text := fmt.Sprintf("part %d of 20 ", i+1)
		req.Background.OnSubagent(providers.SubagentEvent{Type: providers.SubagentTimeline, ID: "sub", Item: &protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: fmt.Sprint("m", i), Text: text + strings.Repeat("x", 200<<10)}})
	}
	return providers.TurnResult{}, nil
}

func TestSubagentLogsReachTheEnd(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{talkativeProvider{providers.NewMockProvider()}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	// A session of a running daemon has KAJI_HOME set, which would point the test at that daemon.
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_HOST", d.Addr())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "survey the code"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, ws.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = stdout })
	read := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		read <- string(b)
	}()
	cmd := newSessionSubagentsCmd()
	cmd.SetArgs([]string{"logs", ws.Session.ID, "sub"})
	err = cmd.Execute()
	os.Stdout = stdout
	_ = w.Close()
	out := <-read
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if n := strings.Count(out, fmt.Sprintf("part %d of 20 ", i+1)); n != 1 {
			t.Errorf("part %d of 20 is printed %d times, want once", i+1, n)
		}
	}
}

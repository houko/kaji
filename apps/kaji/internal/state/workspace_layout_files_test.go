package state

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// fileDaemon is a surfaceDaemon that reads out any file but gone.txt, and hangs up when it is asked for the file named drop.
type fileDaemon struct {
	*surfaceDaemon
	drop string
}

func (d *fileDaemon) Write(ctx context.Context, kind websocket.MessageType, data []byte) error {
	var env protocol.Envelope
	var sm protocol.SessionMessage
	if json.Unmarshal(data, &env) != nil || env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &sm) != nil || sm.Type != protocol.MsgFileReadReq {
		return d.surfaceDaemon.Write(ctx, kind, data)
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(sm.Data, &req); err != nil {
		return err
	}
	if req.Path == d.drop {
		return d.Close(websocket.StatusGoingAway, "")
	}
	reply := protocol.SessionMessage{Type: sm.Type, RequestID: sm.RequestID}
	if req.Path == "gone.txt" {
		reply.Type, reply.Error = protocol.MsgRPCError, "no such file"
	} else {
		reply.Data, _ = json.Marshal(protocol.FileReadResponse{Path: req.Path, Content: "text of " + req.Path})
	}
	d.send(protocol.EnvelopeSession, reply)
	return nil
}

func connectFileDaemon(t *testing.T, s *AppState, drop string) {
	t.Helper()
	d := &fileDaemon{surfaceDaemon: &surfaceDaemon{toClient: make(chan []byte, 64), done: make(chan struct{}), fails: map[string]string{}, held: map[string]chan struct{}{}, asked: map[string]int{}, watched: map[string]string{}}, drop: drop}
	cl := client.New(client.Options{Dialer: func(context.Context) (relay.Transport, error) { return d, nil }}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	s.mu.Lock()
	s.client = cl
	s.mu.Unlock()
}

// An editor tab whose file the host could not be asked for is read again later. One whose file is gone closes.
func TestTabWhoseFileWasNotReadIsNotLost(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	connectFileDaemon(t, s, "b.txt")
	key := s.Shell.layoutKey("a")
	s.Shell.storeLayoutWithKey(key, WorkspaceLayout{ActivePane: PaneChat, OpenFiles: []string{"a.txt", "gone.txt", "b.txt"}, ActiveFile: "a.txt"})
	s.SelectWorkspace("a")
	tabs := func() (out []string) {
		for _, f := range s.OpenFiles.GetUntracked() {
			out = append(out, f.Path)
		}
		return out
	}
	stored := func() []string { return core.Untracked(s.Scope, s.Shell.WorkspaceLayouts.Get)[key].OpenFiles }
	app.WaitUntil(5*time.Second, func() bool { return slices.Equal(tabs(), []string{"a.txt"}) })
	app.Settle()
	if got := stored(); !slices.Equal(got, []string{"a.txt", "b.txt"}) {
		t.Fatalf("the layout keeps %v", got)
	}

	connectFileDaemon(t, s, "")
	s.Shell.resumeRestore("a")
	app.WaitUntil(5*time.Second, func() bool { return slices.Equal(tabs(), []string{"a.txt", "b.txt"}) })
	app.Settle()
	if got := stored(); !slices.Equal(got, []string{"a.txt", "b.txt"}) {
		t.Errorf("the layout keeps %v", got)
	}
	if got := s.OpenFilePath.GetUntracked(); got != "a.txt" {
		t.Errorf("the editor shows %q", got)
	}
}

func TestPinThatFailedSaysWhy(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.fail("the disk is full", protocol.MsgPinWorkspaceReq)
	s.Shell.TogglePin("a")
	app.WaitFor("text:the disk is full", 5*time.Second)
}

func TestVoiceThatCannotPlayIsNotSpeaking(t *testing.T) {
	// A test has no audio output.
	_, s, _ := startSurfaceApp(t)
	if err := s.PlayWAVBytes(encodeWAVPCM16(make([]int16, 160), 16000)); err == nil {
		t.Fatal("it played")
	}
	if s.VoiceSpeaking.GetUntracked() {
		t.Error("the voice counts as speaking")
	}
}

// Going back to a bot or a group loads what its page shows, which was another one's meanwhile.
func TestPhoneBackToABotLoadsItAgain(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.Bots.Bots.Set([]protocol.Bot{{ID: "luna"}, {ID: "otto"}})
	s.Bots.Groups.Set([]protocol.BotGroup{{ID: "docs"}, {ID: "ops"}})
	s.CompactLayout.Set(true)
	loaded := func(kind string, n int) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool { return d.times(kind) == n })
		app.Settle()
	}
	s.Bots.SelectBot("luna")
	loaded(protocol.MsgBotMemoryGetReq, 1)
	s.Bots.SelectBot("otto")
	loaded(protocol.MsgBotMemoryGetReq, 2)
	back(t, s)
	if got := s.Bots.SelectedBotID.GetUntracked(); got != "luna" {
		t.Fatalf("back shows %q", got)
	}
	loaded(protocol.MsgBotMemoryGetReq, 3)

	s.Bots.SelectGroup("docs")
	loaded(protocol.MsgBotGroupMemoryGetReq, 1)
	s.Bots.SelectGroup("ops")
	loaded(protocol.MsgBotGroupMemoryGetReq, 2)
	s.Bots.ActiveGroupTab.Set(BotGroupTabMemory)
	back(t, s)
	if got := s.Bots.SelectedGroupID.GetUntracked(); got != "docs" {
		t.Fatalf("back shows %q", got)
	}
	loaded(protocol.MsgBotGroupMemoryGetReq, 3)
	if got := s.Bots.ActiveGroupTab.GetUntracked(); got != BotGroupTabMemory {
		t.Errorf("back went to the tab %q", got)
	}
}

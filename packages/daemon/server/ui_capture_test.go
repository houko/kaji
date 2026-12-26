package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// connectUIApp connects a desktop app that answers every request for a picture with answer, or never when it is nil.
func connectUIApp(t *testing.T, d *Daemon, pid int, answer func(protocol.UICaptureCommand) protocol.UICaptureResult) *client.Client {
	t.Helper()
	var cl *client.Client
	ready := make(chan struct{})
	cl, err := dialAs(t, d, "", client.EventHandlers{OnUICapture: func(cmd protocol.UICaptureCommand) {
		if answer == nil {
			return
		}
		go func() {
			<-ready
			_ = cl.SendUICaptureResult(context.Background(), answer(cmd))
		}()
	}})
	if err != nil {
		t.Fatal(err)
	}
	close(ready)
	if err := cl.RegisterUIHost(t.Context(), protocol.UIHostRegistration{PID: pid, Name: "Kaji", AppVersion: "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	return cl
}

func TestUICapture(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	cli, err := dialAs(t, d, "", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	if !cli.ServerInfo().Features.UICapture {
		t.Fatal("the daemon does not advertise UICapture")
	}
	refused := func(req protocol.UICaptureRequest, want string) {
		t.Helper()
		if _, err := cli.CaptureUI(t.Context(), req); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("CaptureUI(%+v) = %v, want an error with %q", req, err, want)
		}
	}
	refused(protocol.UICaptureRequest{}, "no Kaji desktop app on this computer is connected")

	png := append(slices.Clone(pngSignature), "pixels"...)
	var got protocol.UICaptureRequest
	first := connectUIApp(t, d, 11, func(cmd protocol.UICaptureCommand) protocol.UICaptureResult {
		got = cmd.UICaptureRequest
		// The daemon knows who answered, whatever the answer says.
		return protocol.UICaptureResult{RequestID: cmd.RequestID, Capture: &protocol.UICapture{App: "Other", PID: 99, View: cmd.View, PNG: png, Width: 2, Height: 1, Scale: 2}}
	})
	want := protocol.UICaptureRequest{View: protocol.UIViewSwarm, Region: &protocol.UIRegion{X: 1, Y: 2, Width: 3, Height: 4}}
	shot, err := cli.CaptureUI(t.Context(), want)
	if err != nil {
		t.Fatal(err)
	}
	if got.View != want.View || got.Region == nil || *got.Region != *want.Region {
		t.Errorf("the app was asked for %+v", got)
	}
	if shot.App != "Kaji" || shot.PID != 11 || shot.View != protocol.UIViewSwarm || !slices.Equal(shot.PNG, png) || shot.Scale != 2 {
		t.Errorf("capture = %+v", shot)
	}
	refused(protocol.UICaptureRequest{View: "nowhere"}, `unknown view "nowhere"`)
	refused(protocol.UICaptureRequest{Region: &protocol.UIRegion{Width: 5}}, "positive size")
	refused(protocol.UICaptureRequest{PID: 12}, "only Kaji 1.2.3 (PID 11)")

	connectUIApp(t, d, 22, func(cmd protocol.UICaptureCommand) protocol.UICaptureResult {
		return protocol.UICaptureResult{RequestID: cmd.RequestID, Error: "the window is hidden"}
	})
	refused(protocol.UICaptureRequest{}, "choose one with --pid: Kaji 1.2.3 (PID 11), Kaji 1.2.3 (PID 22)")
	refused(protocol.UICaptureRequest{PID: 22}, "the window is hidden")

	// An app that registers again on the same connection stays registered, and one that leaves is forgotten.
	if err := first.RegisterUIHost(t.Context(), protocol.UIHostRegistration{PID: 11, Name: "Kaji"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.CaptureUI(t.Context(), protocol.UICaptureRequest{PID: 11}); err != nil {
		t.Fatalf("after registering again: %v", err)
	}
	first.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := cli.CaptureUI(t.Context(), protocol.UICaptureRequest{PID: 11})
		if err != nil && strings.Contains(err.Error(), "only Kaji 1.2.3 (PID 22)") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a closed app is still asked: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestUICaptureWithoutAnAnswer(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	app := connectUIApp(t, d, 11, nil)
	if _, err := d.captureUI(protocol.UICaptureRequest{}, 20*time.Millisecond); err == nil || !strings.Contains(err.Error(), "sent no picture") {
		t.Fatalf("a silent app: %v", err)
	}
	failed := make(chan error, 1)
	go func() {
		_, err := d.captureUI(protocol.UICaptureRequest{}, time.Minute)
		failed <- err
	}()
	for {
		d.uiCaptures.mu.Lock()
		waiting := len(d.uiCaptures.pending) == 1
		d.uiCaptures.mu.Unlock()
		if waiting {
			break
		}
		time.Sleep(time.Millisecond)
	}
	app.Close()
	select {
	case err := <-failed:
		if err == nil || !strings.Contains(err.Error(), "disconnected") {
			t.Fatalf("an app that left: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the request outlived its app")
	}
}

// The window of an app on another computer is none of the daemon's business, and neither is an answer from a connection that was not asked.
func TestUICaptureOnlyFromTheAppAsked(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	remote := newIdleClient("remote")
	remote.meta.transport = protocol.SessionTransportDirect
	remote.setAuthLocked(true, newSessionPermissions(protocol.AllDaemonPermissions))
	d.handleUICaptureRPC(remote, sessionRequest(t, protocol.MsgUIHostRegisterReq, protocol.UIHostRegistration{PID: 7, Name: "Kaji"}))
	if _, _, _, err := d.uiCaptures.begin(0); err == nil {
		t.Fatal("an app on another computer was registered")
	}
	local, other := newIdleClient("local"), newIdleClient("other")
	d.uiCaptures.register(local, protocol.UIHostRegistration{PID: 7, Name: "Kaji"})
	_, id, done, err := d.uiCaptures.begin(0)
	if err != nil {
		t.Fatal(err)
	}
	if d.uiCaptures.finish(other, protocol.UICaptureResult{RequestID: id}) {
		t.Fatal("another connection answered")
	}
	if !d.uiCaptures.finish(local, protocol.UICaptureResult{RequestID: id, Error: "x"}) || (<-done).Error != "x" {
		t.Fatal("the app's own answer was lost")
	}
}

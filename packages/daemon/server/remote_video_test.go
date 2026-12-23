//go:build unix && !ios && !android

package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startVideoDaemon runs a daemon with remote desktop on whose video sessions are serve.
func startVideoDaemon(t *testing.T, serve func(context.Context, io.ReadWriteCloser) error) (*server.Daemon, *client.Client) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeScreen{}, RemoteDesktopVideo: serve})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	c := client.New(client.Options{URL: d.WSURL(), ClientName: "Viewer"}, client.EventHandlers{})
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return d, c
}

func setRemoteDesktop(t *testing.T, c *client.Client, on bool) {
	t.Helper()
	cfg, err := c.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = on
	if _, err := c.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
}

func remoteSessions(t *testing.T, c *client.Client, want int) []protocol.RemoteDesktopSession {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err := c.RemoteDesktopStatus(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(st.Sessions) == want {
			return st.Sessions
		}
		if time.Now().After(deadline) {
			t.Fatalf("sessions %+v, want %d", st.Sessions, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// echo sends back what it reads until the stream or ctx ends.
func echo(ctx context.Context, stream io.ReadWriteCloser) error {
	stop := context.AfterFunc(ctx, func() { stream.Close() })
	defer stop()
	_, _ = io.Copy(stream, stream)
	return nil
}

func TestRemoteDesktopVideoCarriesTheSession(t *testing.T) {
	_, c := startVideoDaemon(t, echo)
	if !c.ServerInfo().Features.RemoteDesktopVideo {
		t.Fatal("feature not advertised")
	}
	if _, err := c.OpenRemoteDesktopVideo(t.Context()); err == nil {
		t.Fatal("opened while remote desktop is off")
	}
	setRemoteDesktop(t, c, true)
	v, err := c.OpenRemoteDesktopVideo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// More than one message holds, as a large picture is.
	sent := make([]byte, 3<<20)
	for i := range sent {
		sent[i] = byte(i * 7)
	}
	go func() { _, _ = v.Write(sent) }()
	got := make([]byte, len(sent))
	if _, err := io.ReadFull(v, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != string(sent) {
		t.Fatal("the bytes changed on the way")
	}
	if s := remoteSessions(t, c, 1); s[0].ClientName != "Viewer" {
		t.Fatalf("session %+v", s[0])
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	remoteSessions(t, c, 0)
}

func TestRemoteDesktopVideoEndsWhenTurnedOff(t *testing.T) {
	_, c := startVideoDaemon(t, echo)
	setRemoteDesktop(t, c, true)
	v, err := c.OpenRemoteDesktopVideo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	remoteSessions(t, c, 1)
	setRemoteDesktop(t, c, false)
	if _, err := io.ReadAll(v); err != nil {
		t.Fatal(err)
	}
	v.Close()
	if got := v.Reason(5 * time.Second); got != "remote desktop was turned off on this computer" {
		t.Fatalf("reason %q", got)
	}
	remoteSessions(t, c, 0)
}

func TestRemoteDesktopVideoSaysWhyItFailed(t *testing.T) {
	_, c := startVideoDaemon(t, func(context.Context, io.ReadWriteCloser) error { return errors.New("no encoder here") })
	setRemoteDesktop(t, c, true)
	v, err := c.OpenRemoteDesktopVideo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Reason(5 * time.Second); got != "no encoder here" {
		t.Fatalf("reason %q", got)
	}
	remoteSessions(t, c, 0)
}

func TestRemoteDesktopVideoEndsWithItsClient(t *testing.T) {
	ended := make(chan struct{})
	d, c := startVideoDaemon(t, func(ctx context.Context, s io.ReadWriteCloser) error {
		defer close(ended)
		return echo(ctx, s)
	})
	setRemoteDesktop(t, c, true)
	other := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := other.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := other.OpenRemoteDesktopVideo(t.Context()); err != nil {
		t.Fatal(err)
	}
	remoteSessions(t, c, 1)
	other.Close()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the video session outlived its client")
	}
}

func TestRemoteDesktopVideoTicketWorksOnce(t *testing.T) {
	d, c := startVideoDaemon(t, echo)
	setRemoteDesktop(t, c, true)
	var ticket protocol.RemoteDesktopVideoTicket
	if err := c.Call(t.Context(), protocol.MsgRemoteDesktopVideoReq, protocol.RemoteDesktopVideoRequest{StreamID: 900}, &ticket); err != nil {
		t.Fatal(err)
	}
	open := func(tok string) error {
		conn, err := client.DialTransport(t.Context(), d.WSURL())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close(websocket.StatusNormalClosure, "") })
		payload, _ := json.Marshal(protocol.RemoteDesktopVideoHello{Ticket: tok})
		hello, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeRemoteDesktopVideoHello, Payload: payload})
		if err := conn.Write(t.Context(), websocket.MessageText, hello); err != nil {
			return err
		}
		if err := conn.Write(t.Context(), websocket.MessageBinary, []byte("hi")); err != nil {
			return err
		}
		_, _, err = conn.Read(t.Context())
		return err
	}
	if err := open(ticket.Ticket); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{ticket.Ticket, "", "made-up"} {
		if err := open(tok); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
			t.Fatalf("ticket %q: %v", tok, err)
		}
	}
}

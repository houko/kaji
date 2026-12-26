//go:build !js && !ios && !android

package state

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// deafHost takes connections on addr and hangs up at once, counting them, until stop.
func deafHost(t *testing.T, addr string) (listening string, dials *atomic.Int64, stop func()) {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	dials = new(atomic.Int64)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			c.Close()
		}
	}()
	t.Cleanup(func() { l.Close() })
	return l.Addr().String(), dials, func() { l.Close() }
}

// A host that does not answer keeps its reason on screen while the app goes on trying, loses it once the host answers, and never hands it to another host.
func TestConnectionReasonStaysUntilTheHostAnswers(t *testing.T) {
	other, _ := startPairingDaemon(t)
	s, app := startPairingPhone(t)
	addr, dials, stop := deafHost(t, "127.0.0.1:0")
	status, reason := s.ConnStatus.GetUntracked, s.ConnError.GetUntracked

	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: "ws://" + addr + "/ws"})
	app.WaitUntil(10*time.Second, func() bool { return status() == "error" && reason() != "" })
	var blinked atomic.Bool
	app.Post(func() {
		s.Scope.Effect(func() {
			if st := s.ConnStatus.Get(); s.ConnError.Get() == "" && st != "connected" || st == "connecting" {
				blinked.Store(true)
			}
		})
	})
	before := dials.Load()
	app.WaitUntil(15*time.Second, func() bool { return dials.Load() >= before+2 })
	app.Settle()
	if blinked.Load() {
		t.Fatal("the reason went away while the app tried again by itself")
	}

	stop()
	far, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: addr})
	if err != nil {
		t.Fatal(err)
	}
	defer far.Close()
	app.WaitUntil(20*time.Second, func() bool { return status() == "connected" })
	if reason() != "" || s.ConnHelp.GetUntracked() != "" {
		t.Fatalf("a connected host still shows %q", reason())
	}

	// A drop counts as reconnecting for a moment, and then says why.
	far.Close()
	app.WaitUntil(10*time.Second, func() bool { return status() != "connected" })
	_, dials, stop = deafHost(t, addr)
	app.WaitUntil(15*time.Second, func() bool { return dials.Load() >= 2 })
	if status() == "error" {
		t.Fatal("a drop of a moment already counts as a failure")
	}
	app.FastForward(reconnectGrace)
	app.WaitUntil(20*time.Second, func() bool { return status() == "error" && reason() != "" })

	var leaked atomic.Bool
	app.Post(func() {
		s.Scope.Effect(func() {
			if s.ActiveHostID.Get() == "other" && (s.ConnError.Get() != "" || s.ConnStatus.Get() == "error") {
				leaked.Store(true)
			}
		})
	})
	go s.ConnectHost(HostEntry{ID: "other", Name: "Other", URL: other.WSURL()})
	app.WaitUntil(10*time.Second, func() bool { return status() == "connected" })
	if leaked.Load() {
		t.Fatal("the next host started with the failure of the one before")
	}
}

// A host that needs the user is left alone until they ask for it or come back to the app.
func TestRefusedHostIsDialedAgainOnlyForTheUser(t *testing.T) {
	d, owner := startPairingDaemon(t)
	phone, app := startPairingPhone(t)
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() { _ = phone.AddHostFromPairing(inv.Link, "Workstation") })
	app.WaitUntil(10*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	if err := owner.RevokePrincipal(context.Background(), phone.ServerInfo.GetUntracked().Access.PrincipalID); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool {
		return phone.ConnStatus.GetUntracked() == "error" && phone.ActiveHostNeedsPairing()
	})
	seq := func() uint64 {
		phone.mu.Lock()
		defer phone.mu.Unlock()
		return phone.reconnectSeq
	}
	was := seq()
	app.SimulateSystemWake()
	// Another try would come within two seconds.
	time.Sleep(2500 * time.Millisecond)
	if got := seq(); got != was {
		t.Fatalf("a refused host was dialed %d more times", got-was)
	}
	// A phone goes to the background, a window on a computer only loses the focus.
	for i, away := range []core.Lifecycle{core.LifecycleBackground, core.LifecycleInactive} {
		app.SetEnvironment(core.Environment{Lifecycle: away})
		app.SetEnvironment(core.Environment{})
		app.WaitUntil(10*time.Second, func() bool { return seq() == was+uint64(i)+1 })
		app.WaitUntil(10*time.Second, func() bool { return phone.connStopped && phone.ConnStatus.GetUntracked() == "error" })
	}
}

// A dial that reaches the screen after the one that replaced it does not take it over.
func TestReplacedDialShowsNothing(t *testing.T) {
	s, app := startPairingPhone(t)
	addr, _, _ := deafHost(t, "127.0.0.1:0")
	app.Post(func() {
		s.ActiveHostID.Set("new")
		s.ConnStatus.Set("connected")
		s.shownDial = 100
	})
	app.Settle()
	s.ConnectHost(HostEntry{ID: "old", Name: "Old", URL: "ws://" + addr + "/ws"})
	app.Settle()
	if id, status := s.ActiveHostID.GetUntracked(), s.ConnStatus.GetUntracked(); id != "new" || status != "connected" {
		t.Fatalf("the replaced dial shows host %q as %q", id, status)
	}
}

func TestDialNeedsUser(t *testing.T) {
	refused, network := errors.New("device credential is not valid"), errors.New("connection refused")
	remote, ssh := HostEntry{ID: "far"}, HostEntry{ID: "far", Transport: HostTransportSSH}
	for _, tt := range []struct {
		name       string
		host       HostEntry
		err, cause error
		want       bool
	}{
		{"credential refused", remote, refused, refused, true},
		{"host away", remote, network, network, false},
		{"other version", remote, &protocol.ProtocolMismatchError{}, &protocol.ProtocolMismatchError{}, false},
		{"this computer", HostEntry{ID: "local", IsLocal: true}, refused, refused, false},
		{"ssh cannot sign in", ssh, network, errors.New("dev@box: Permission denied (publickey)."), true},
		{"ssh cannot verify the host key", ssh, network, errors.New("Host key verification failed."), true},
		{"ssh found another host key", ssh, network, errors.New("WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key verification failed."), true},
		{"ssh cannot reach", ssh, network, errors.New("ssh: connect to host box port 22: Connection refused"), false},
		{"local network", remote, network, errors.New("permission denied"), false},
	} {
		if got := dialNeedsUser(tt.host, tt.err, tt.cause); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestDialReasonIsWhatTheSystemSaid(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	err = client.New(client.Options{URL: "ws://" + l.Addr().String() + "/ws"}, client.EventHandlers{}).Connect(t.Context())
	if err == nil {
		t.Fatal("nobody listens there")
	}
	if got := dialReason(err); !strings.HasPrefix(got, "dial tcp "+l.Addr().String()+": ") {
		t.Fatalf("reason = %q, from %q", got, err)
	}
	if got := dialReason(fmt.Errorf("dial ws://10.0.0.2:6767/ws: %w", &anytls.UnreachableError{Reason: "no route to host"})); got != "the AnyTLS server could not reach the computer: no route to host" {
		t.Errorf("reason of a computer the AnyTLS server cannot reach = %q", got)
	}
	if got := dialReason(errors.New("the token was refused")); got != "the token was refused" {
		t.Fatalf("another failure became %q", got)
	}
}

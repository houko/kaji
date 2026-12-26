//go:build !js && !ios && !android

package state

import (
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// sleepyLink is a way to a daemon whose connections go dead without a sign, as they do while a computer sleeps. Those made afterwards work.
type sleepyLink struct {
	url   string
	dials atomic.Int64
	mu    sync.Mutex
	conns []*atomic.Bool
}

func newSleepyLink(t *testing.T, d *server.Daemon) *sleepyLink {
	t.Helper()
	to, err := url.Parse(d.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	link := &sleepyLink{url: "ws://" + l.Addr().String() + "/ws"}
	pass := func(dst, src net.Conn, dead *atomic.Bool) {
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if err != nil {
				_ = dst.Close()
				return
			}
			if !dead.Load() {
				_, _ = dst.Write(buf[:n])
			}
		}
	}
	go func() {
		for {
			near, err := l.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", to.Host)
			if err != nil {
				_ = near.Close()
				continue
			}
			dead := new(atomic.Bool)
			link.mu.Lock()
			link.conns = append(link.conns, dead)
			link.mu.Unlock()
			link.dials.Add(1)
			go pass(near, far, dead)
			go pass(far, near, dead)
		}
	}()
	return link
}

func (l *sleepyLink) sleep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, dead := range l.conns {
		dead.Store(true)
	}
}

// Connections that died while the computer slept are replaced seconds after it woke up, and those that live stay.
func TestDeadConnectionsAreReplacedAfterWake(t *testing.T) {
	d, _ := startPairingDaemon(t)
	shown, other := newSleepyLink(t, d), newSleepyLink(t, d)
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: shown.url}, HostEntry{ID: "other", Name: "Laptop", URL: other.url})
	connected := func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.answers("other") }
	app.WaitUntil(20*time.Second, connected)

	for name, notice := range map[string]func(){
		"a wake":          app.SimulateSystemWake,
		"another network": func() { app.SetEnvironment(core.Environment{Network: &core.Network{Online: true, Expensive: true}}) },
		"the return to a phone's app": func() {
			app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleBackground})
			app.SetEnvironment(core.Environment{})
		},
	} {
		a, b := shown.dials.Load(), other.dials.Load()
		notice()
		// Whatever the check of a living connection does, it has done once the daemon answered.
		time.Sleep(time.Second)
		if !connected() || shown.dials.Load() != a || other.dials.Load() != b {
			t.Fatalf("%s replaced living connections", name)
		}
	}

	shown.sleep()
	other.sleep()
	a, b := shown.dials.Load(), other.dials.Load()
	app.SimulateSystemWake()
	app.WaitUntil(15*time.Second, func() bool { return shown.dials.Load() > a && other.dials.Load() > b && connected() })
}

// Computers that wait for their next try are dialed at once.
func TestWakeSkipsTheWaitForTheNextTry(t *testing.T) {
	shown, shownDials, _ := deafHost(t, "127.0.0.1:0")
	other, otherDials, _ := deafHost(t, "127.0.0.1:0")
	s, app := startSavedPhone(t, "shown", HostEntry{ID: "shown", Name: "Studio", URL: "ws://" + shown + "/ws"}, HostEntry{ID: "other", Name: "Laptop", URL: "ws://" + other + "/ws"})
	waits := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.retrySeq == s.reconnectSeq
	}
	// The try after the fifth is at least five seconds away.
	app.WaitUntil(40*time.Second, func() bool { return shownDials.Load() >= 5 && otherDials.Load() >= 5 && waits() })
	a, b := shownDials.Load(), otherDials.Load()
	offline := core.Network{}
	app.SetEnvironment(core.Environment{Network: &offline})
	app.SimulateSystemWake()
	app.Settle()
	if !waits() {
		t.Fatal("dialed without a network")
	}
	app.SetEnvironment(core.Environment{Network: &core.Network{Online: true}})
	app.WaitUntil(3*time.Second, func() bool { return shownDials.Load() > a && otherDials.Load() > b })
}

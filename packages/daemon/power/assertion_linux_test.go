//go:build !js && !android

package power

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeScreenSaver is the desktop's side of org.freedesktop.ScreenSaver.
type fakeScreenSaver struct{ inhibited chan dbus.Sender }

func (f fakeScreenSaver) Inhibit(sender dbus.Sender, app, reason string) (uint32, *dbus.Error) {
	f.inhibited <- sender
	return 7, nil
}

func TestDisplayAssertionInhibitsTheScreenSaver(t *testing.T) {
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skip("dbus-daemon is not installed")
	}
	bus := exec.Command(path, "--session", "--nofork", "--print-address")
	out, err := bus.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bus.Process.Kill(); _ = bus.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))

	if _, err := acquireDisplayAssertion(func(error) {}); err == nil {
		t.Fatal("a desktop without a screen saver service was taken for one that stays on")
	}

	desktop, err := dbus.Connect(strings.TrimSpace(address))
	if err != nil {
		t.Fatal(err)
	}
	defer desktop.Close()
	saver := fakeScreenSaver{inhibited: make(chan dbus.Sender, 1)}
	if err := desktop.Export(saver, "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver"); err != nil {
		t.Fatal(err)
	}
	if _, err := desktop.RequestName("org.freedesktop.ScreenSaver", 0); err != nil {
		t.Fatal(err)
	}
	// The desktop drops an inhibitor when its owner leaves the bus.
	gone := make(chan *dbus.Signal, 8)
	desktop.Signal(gone)
	if err := desktop.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged")); err != nil {
		t.Fatal(err)
	}

	lost := make(chan error, 1)
	a, err := acquireDisplayAssertion(func(err error) { lost <- err })
	if err != nil {
		t.Fatal(err)
	}
	owner := string(<-saver.inhibited)
	a.Release()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case sig := <-gone:
			if len(sig.Body) == 3 && sig.Body[0] == owner && sig.Body[2] == "" {
				select {
				case err := <-lost:
					t.Fatalf("a released assertion was reported as lost: %v", err)
				default:
				}
				return
			}
		case <-deadline:
			t.Fatal("the released assertion is still on the bus")
		}
	}
}

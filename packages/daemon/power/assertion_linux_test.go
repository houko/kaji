//go:build !js && !android

package power

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeLogind grants the locks that refused does not name.
type fakeLogind struct {
	t       *testing.T
	refused map[string]error
	asked   []string
	file    *os.File
}

func (l *fakeLogind) inhibit(what string) (*os.File, error) {
	l.asked = append(l.asked, what)
	if err := l.refused[what]; err != nil {
		return nil, err
	}
	f, err := os.Create(filepath.Join(l.t.TempDir(), "lock"))
	if err != nil {
		l.t.Fatal(err)
	}
	l.file = f
	return f, nil
}

func TestInhibitSleep(t *testing.T) {
	denied := dbus.Error{Name: "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired", Body: []any{"Interactive authentication required."}}
	forbidden := dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied", Body: []any{"Access denied"}}
	for _, c := range []struct {
		name    string
		old     bool // logind of before systemd 257
		refused map[string]error
		asked   []string
		partial bool
		err     string
	}{
		{name: "at the computer", asked: []string{"idle:sleep"}},
		{name: "at the computer, old logind", old: true, asked: []string{"idle:sleep"}, partial: true},
		{name: "over SSH", refused: map[string]error{"idle:sleep": denied}, asked: []string{"idle:sleep", "idle"}, partial: true},
		{name: "refused", refused: map[string]error{"idle:sleep": denied, "idle": forbidden}, asked: []string{"idle:sleep", "idle"}, err: "the system does not let this user keep the computer awake: Access denied"},
		{name: "broken", refused: map[string]error{"idle:sleep": errors.New("connection closed")}, asked: []string{"idle:sleep"}, err: "systemd-logind: connection closed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := &fakeLogind{t: t, refused: c.refused}
			a, err := inhibitSleep(!c.old, l.inhibit)
			if !slices.Equal(l.asked, c.asked) {
				t.Errorf("asked for %q, want %q", l.asked, c.asked)
			}
			if c.err != "" {
				if err == nil || err.Error() != c.err {
					t.Fatalf("error = %v, want %q", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if a.Partial() != c.partial {
				t.Errorf("partial = %v, want %v", a.Partial(), c.partial)
			}
			a.Release()
			if err := l.file.Close(); err == nil || !strings.Contains(err.Error(), "already closed") {
				t.Errorf("Release left the lock open: %v", err)
			}
		})
	}
}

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

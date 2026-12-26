//go:build !js && !android

package power

import (
	"context"
	"errors"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

const assertionSupported = true

// acquireAssertion holds a logind idle and sleep inhibitor through `systemd-inhibit ... sleep infinity`; the helper gets SIGKILL when the daemon dies, which drops the inhibitor.
func acquireAssertion(lost func(error)) (Assertion, error) {
	return startHelper("systemd-inhibit", []string{"--what=idle:sleep", "--mode=block", "--who=Kaji", "--why=Kaji sessions are running", "sleep", "infinity"}, lost)
}

// displayAssertionTimeout bounds the wait for a desktop that does not answer.
const displayAssertionTimeout = 5 * time.Second

// displayAssertion is an inhibitor of the desktop's screen saver, which the desktop drops when the connection that asked for it closes.
type displayAssertion struct {
	conn     *dbus.Conn
	released atomic.Bool
}

// acquireDisplayAssertion asks the desktop over D-Bus not to blank or lock the screen for idleness. GNOME, KDE Plasma, Xfce and Cinnamon answer to this name.
func acquireDisplayAssertion(lost func(error)) (Assertion, error) {
	// A computer without a desktop has no session bus, and none is started for it.
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), displayAssertionTimeout)
	defer cancel()
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if err == nil {
		err = conn.Object("org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver").CallWithContext(ctx, "org.freedesktop.ScreenSaver.Inhibit", 0, "Kaji", "The screen is being watched remotely").Err
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	a := &displayAssertion{conn: conn}
	go func() {
		<-conn.Context().Done()
		if !a.released.Load() {
			lost(errors.New("the connection to the desktop ended"))
		}
	}()
	return a, nil
}

func (a *displayAssertion) Release() {
	a.released.Store(true)
	_ = a.conn.Close()
}

func helperSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

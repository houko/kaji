//go:build !js && !android

package power

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const assertionSupported = true

// inhibitTimeout bounds the wait for logind, which answers in milliseconds. The Holder waits for it, so a bus that hangs must not hold up the sessions.
const inhibitTimeout = 2 * time.Second

// inhibitLock is a logind inhibitor, held for as long as its file is open: also a daemon that crashes lets go of it.
type inhibitLock struct {
	f       *os.File
	partial bool
}

func (l inhibitLock) Release() { _ = l.f.Close() }

func (l inhibitLock) Partial() bool { return l.partial }

// acquireAssertion holds a logind inhibitor. It asks logind itself instead of running systemd-inhibit, which starts before it knows whether logind agrees: a refused lock looked held until the helper had exited.
func acquireAssertion(func(error)) (Assertion, error) {
	ctx, cancel := context.WithTimeout(context.Background(), inhibitTimeout)
	defer cancel()
	conn, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("systemd-logind cannot be reached: %w", err)
	}
	defer conn.Close()
	logind := conn.Object("org.freedesktop.login1", "/org/freedesktop/login1")
	// Before systemd 257, which added this property, logind let a user suspend the computer against that user's own locks, and the desktop runs as the same user.
	bindsOwner := logind.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.freedesktop.login1.Manager", "BlockWeakInhibited").Err == nil
	return inhibitSleep(bindsOwner, func(what string) (*os.File, error) {
		var fd dbus.UnixFD
		if err := logind.CallWithContext(ctx, "org.freedesktop.login1.Manager.Inhibit", 0, what, "Kaji", "Kaji sessions are running", "block").Store(&fd); err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), "kaji-inhibitor"), nil
	})
}

// inhibitSleep takes the strongest lock that inhibit grants. Desktops suspend an idle computer by themselves, and only a lock on sleep stops them, provided that it binds the user who owns it too. logind grants that lock only to somebody who sits at the computer. A daemon on a server, started over SSH or as a service, may block just the idle suspend of logind, which is the only one there is without a desktop, so its lock is partial.
func inhibitSleep(bindsOwner bool, inhibit func(what string) (*os.File, error)) (Assertion, error) {
	partial := !bindsOwner
	f, err := inhibit("idle:sleep")
	if inhibitDenied(err) {
		slog.Debug("keep awake: logind does not let this user block sleep, blocking only idle", "err", err)
		partial = true
		f, err = inhibit("idle")
	}
	if inhibitDenied(err) {
		return nil, fmt.Errorf("the system does not let this user keep the computer awake: %w", err)
	}
	if err != nil {
		return nil, fmt.Errorf("systemd-logind: %w", err)
	}
	return inhibitLock{f: f, partial: partial}, nil
}

// inhibitDenied reports whether logind refused a lock for lack of a permission.
func inhibitDenied(err error) bool {
	var e dbus.Error
	return errors.As(err, &e) && (e.Name == "org.freedesktop.DBus.Error.AccessDenied" || e.Name == "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired")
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

func (a *displayAssertion) Partial() bool { return false }

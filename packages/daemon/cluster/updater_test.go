//go:build !js && !ios && !android

package cluster

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type fakeReleases struct {
	latest     string
	latestErr  error
	replaceErr error
	fetched    []string
	replaced   []string
	// failed are the reports of releases that do not run here.
	failed []string
}

func (f *fakeReleases) updater(home, version string) *Updater {
	return &Updater{
		Home: home, Version: version,
		Config: func() protocol.AutoUpdateConfig { return protocol.AutoUpdateConfig{Enabled: true} },
		Latest: func(context.Context) (string, error) { return f.latest, f.latestErr },
		Fetch: func(_ context.Context, v string) (devrelease.DaemonTarget, error) {
			f.fetched = append(f.fetched, v)
			return devrelease.DaemonTarget{Binary: "/kaji-" + v, Version: v, Repo: backendrelease.Repository}, nil
		},
		Replace: func(_ context.Context, target devrelease.DaemonTarget) error {
			f.replaced = append(f.replaced, target.Version)
			return f.replaceErr
		},
		Failed: func(version, reason string, rolledBack bool) {
			f.failed = append(f.failed, fmt.Sprintf("%s %s %v", version, reason, rolledBack))
		},
		Log: slog.New(slog.DiscardHandler),
	}
}

func expect(t *testing.T, u *Updater, f *fakeReleases, state string, fetched, replaced int) {
	t.Helper()
	if st := u.Status(); st.State != state || len(f.fetched) != fetched || len(f.replaced) != replaced {
		t.Fatalf("status %+v, fetched %v, replaced %v; want %s, %d, %d", st, f.fetched, f.replaced, state, fetched, replaced)
	}
}

func TestUpdaterOnlyInstallsNewerReleases(t *testing.T) {
	for _, latest := range []string{"0.1.0.5", "0.1.0.4"} {
		f := &fakeReleases{latest: latest}
		u := f.updater(t.TempDir(), "0.1.0.5")
		u.Step(t.Context())
		expect(t, u, f, protocol.AutoUpdateCurrent, 0, 0)
	}
	f := &fakeReleases{latest: "0.1.0.10"}
	u := f.updater(t.TempDir(), "0.1.0.9")
	u.Step(t.Context())
	if len(f.replaced) != 1 {
		t.Fatalf("replaced %v", f.replaced)
	}
	if a, ok := u.lastAttempt(); !ok || a.Version != "0.1.0.10" {
		t.Fatalf("attempt %+v, %v", a, ok)
	}
}

func TestUpdaterObeysConfigAndPin(t *testing.T) {
	f := &fakeReleases{latest: "0.2.0.0"}
	u := f.updater(t.TempDir(), "0.1.0.9")
	u.Config = func() protocol.AutoUpdateConfig { return protocol.AutoUpdateConfig{} }
	u.Step(t.Context())
	expect(t, u, f, protocol.AutoUpdateOff, 0, 0)

	home := t.TempDir()
	if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{Binary: "/src/kaji", Version: "0.1.0.9"}); err != nil {
		t.Fatal(err)
	}
	u = f.updater(home, "0.1.0.9")
	u.Step(t.Context())
	expect(t, u, f, protocol.AutoUpdatePinned, 0, 0)
}

func TestUpdaterWaitsForABusyDaemon(t *testing.T) {
	f := &fakeReleases{latest: "0.1.0.6", replaceErr: &BusyError{Reasons: []string{"1 kiln job"}}}
	u := f.updater(t.TempDir(), "0.1.0.5")
	for range 2 {
		if wait := u.Step(t.Context()); wait != busyRetry {
			t.Fatalf("asks again in %s", wait)
		}
	}
	// The download is kept, and being busy is no failure.
	expect(t, u, f, protocol.AutoUpdateWaiting, 1, 2)
	if _, ok := u.lastAttempt(); ok {
		t.Fatal("a busy daemon was recorded as a failed attempt")
	}
	// A release published meanwhile is taken instead.
	f.latest, f.replaceErr = "0.1.0.7", nil
	u.Step(t.Context())
	if f.replaced[2] != "0.1.0.7" {
		t.Fatalf("replaced %v", f.replaced)
	}
}

func TestUpdaterDoesNotRepeatAFailedRelease(t *testing.T) {
	home := t.TempDir()
	f := &fakeReleases{latest: "0.1.0.6", replaceErr: errors.New("not healthy")}
	u := f.updater(home, "0.1.0.5")
	u.Step(t.Context())
	expect(t, u, f, protocol.AutoUpdateFailed, 1, 1)
	u.Step(t.Context())
	expect(t, u, f, protocol.AutoUpdateFailed, 1, 1)
	// Nor does the daemon that comes back after it, whatever became of the record's writer.
	u = f.updater(home, "0.1.0.5")
	u.Step(t.Context())
	expect(t, u, f, protocol.AutoUpdateFailed, 1, 1)
	if want := []string{"0.1.0.6 not healthy false"}; !slices.Equal(f.failed, want) {
		t.Fatalf("reported %q, want %q", f.failed, want)
	}
	f.latest, f.replaceErr = "0.1.0.7", nil
	u.Step(t.Context())
	if f.replaced[len(f.replaced)-1] != "0.1.0.7" {
		t.Fatalf("a newer release was not tried: %v", f.replaced)
	}
}

// A release that took over and crashed is found by the daemon that comes back.
func TestUpdaterReportsAReleaseThatDidNotStay(t *testing.T) {
	home := t.TempDir()
	f := &fakeReleases{latest: "0.1.0.6"}
	f.updater(home, "0.1.0.5").Step(t.Context())
	for range 2 {
		u := f.updater(home, "0.1.0.5")
		u.Step(t.Context())
		u.Step(t.Context())
	}
	if want := []string{"0.1.0.6 it took over and did not keep running true"}; !slices.Equal(f.failed, want) {
		t.Fatalf("reported %q, want %q", f.failed, want)
	}
}

func TestUpdaterCheckErrorIsNoFailure(t *testing.T) {
	f := &fakeReleases{latestErr: errors.New("offline")}
	u := f.updater(t.TempDir(), "0.1.0.5")
	u.Step(t.Context())
	expect(t, u, f, protocol.AutoUpdateError, 0, 0)
	f.latest, f.latestErr = "0.1.0.6", nil
	u.Step(t.Context())
	if len(f.replaced) != 1 {
		t.Fatalf("replaced %v", f.replaced)
	}
}

func TestUpdaterSaysWhatItDoes(t *testing.T) {
	f := &fakeReleases{latest: "0.1.0.6", replaceErr: errors.New("bad signature")}
	u := f.updater(t.TempDir(), "0.1.0.5")
	var got []string
	u.Changed = func(st protocol.AutoUpdateStatus) { got = append(got, st.State+" "+st.Latest) }
	u.Step(t.Context())
	if !slices.Equal(got, []string{protocol.AutoUpdateInstalling + " 0.1.0.6", protocol.AutoUpdateFailed + " 0.1.0.6"}) {
		t.Fatalf("changes = %q", got)
	}
}

func TestUpdaterConfirmsOnlyTheRunningVersion(t *testing.T) {
	home := t.TempDir()
	f := &fakeReleases{latest: "0.1.0.6"}
	f.updater(home, "0.1.0.5").Step(t.Context())
	f.updater(home, "0.1.0.5").confirm()
	if _, err := os.Stat(f.updater(home, "").recordPath()); err != nil {
		t.Fatalf("the old version cleared the attempt: %v", err)
	}
	f.updater(home, "0.1.0.6").confirm()
	if _, err := os.Stat(f.updater(home, "").recordPath()); !os.IsNotExist(err) {
		t.Fatalf("the attempt is still recorded: %v", err)
	}
}

func TestCheckInstallsWhatAutoUpdateWouldNot(t *testing.T) {
	f := &fakeReleases{latest: "0.1.0.10", replaceErr: &BusyError{Reasons: []string{"1 kiln job"}}}
	home := t.TempDir()
	u := NewUpdater(f.updater(home, "0.1.0.9"))
	u.Config = func() protocol.AutoUpdateConfig { return protocol.AutoUpdateConfig{} }
	undo, err := Skip(home, "0.1.0.10", "it was rolled back")
	if err != nil {
		t.Fatal(err)
	}
	u.Step(t.Context())
	expect(t, u, f, protocol.AutoUpdateOff, 0, 0)
	if err := u.Check(); err != nil {
		t.Fatal(err)
	}
	u.Step(t.Context())
	expect(t, u, f, protocol.AutoUpdateWaiting, 1, 1)
	// The request stands until the daemon is idle.
	f.replaceErr = nil
	u.Step(t.Context())
	if len(f.replaced) != 2 {
		t.Fatalf("replaced %v", f.replaced)
	}
	undo()
	if _, ok := u.lastAttempt(); ok {
		t.Fatal("undo keeps the record")
	}

	if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{Binary: "/src/kaji", Version: "0.1.0.9"}); err != nil {
		t.Fatal(err)
	}
	if err := u.Check(); err == nil {
		t.Fatal("a pinned build would be replaced")
	}
}

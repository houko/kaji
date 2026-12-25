//go:build unix && !ios && !android

package state

import (
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/control"
)

// A daemon of this computer that did not start says why, and is started again when the user tries again.
func TestLocalDaemonStartsAgainOnRetry(t *testing.T) {
	cli, _ := makeStateTestCLIs(t)
	home := t.TempDir()
	t.Setenv("KAJI_CLI_PATH", cli)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	if err := os.Rename(cli, cli+".away"); err != nil {
		t.Fatal(err)
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{AutoStartLocal: true, LocalHomeDir: home, LocalListenAddr: "127.0.0.1:0", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" && s.ConnError.GetUntracked() != "" })
	if s.ActiveHostID.GetUntracked() != "local" {
		t.Fatalf("the failure is about host %q", s.ActiveHostID.GetUntracked())
	}

	if err := os.Rename(cli+".away", cli); err != nil {
		t.Fatal(err)
	}
	app.Post(s.Reconnect)
	app.WaitUntil(40*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	if got := s.ConnError.GetUntracked(); got != "" {
		t.Fatalf("a connected daemon still shows %q", got)
	}
	if hosts := s.Hosts.GetUntracked(); len(hosts) == 0 || hosts[0].URL == "" {
		t.Fatalf("the address of the started daemon was not kept: %+v", hosts)
	}
}

// A daemon that came up after its start failed is taken over when the user comes back to the app, so the app can still stop and update it.
func TestLocalDaemonIsTakenOverOnReturn(t *testing.T) {
	cli, _ := makeStateTestCLIs(t)
	home := t.TempDir()
	t.Setenv("KAJI_CLI_PATH", cli)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	if err := os.Rename(cli, cli+".away"); err != nil {
		t.Fatal(err)
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{AutoStartLocal: true, LocalHomeDir: home, LocalListenAddr: "127.0.0.1:0", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "error" })

	if err := os.Rename(cli+".away", cli); err != nil {
		t.Fatal(err)
	}
	if _, err := localdaemon.StartManaged(home, "127.0.0.1:0", 0); err != nil {
		t.Fatal(err)
	}
	app.SetEnvironment(core.Environment{Lifecycle: core.LifecycleInactive})
	app.SetEnvironment(core.Environment{})
	app.WaitUntil(40*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	if s.localHandle() == nil {
		t.Fatal("the app does not manage the daemon it connected to")
	}
}

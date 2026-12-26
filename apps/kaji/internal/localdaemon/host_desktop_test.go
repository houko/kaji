//go:build !js && !ios && !android

package localdaemon

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/service"
)

// hostWithService makes a computer of its own for the test: a user without a chosen Kaji home, whose installed service keeps its daemon in svc.
func hostWithService(t *testing.T) (standard, svc string) {
	t.Helper()
	if !service.Supported() {
		t.Skip("no user services on this system")
	}
	user := t.TempDir()
	svc = filepath.Join(t.TempDir(), "service home")
	t.Setenv("HOME", user)
	for _, name := range []string{"KAJI_HOME", "PASEO_HOME", "KAJI_CLI_PATH"} {
		t.Setenv(name, "")
	}
	spec := service.Spec{Binary: "/bin/kaji", Home: svc}
	content := service.RenderUnit(spec)
	if runtime.GOOS == "darwin" {
		content = service.RenderPlist(spec)
	}
	path := service.FilePath(runtime.GOOS, user)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	was := serviceRunning
	serviceRunning = func() bool { return false }
	t.Cleanup(func() { serviceRunning = was })
	return filepath.Join(user, ".kaji"), svc
}

func startIn(t *testing.T, bin, home string) control.Instance {
	t.Helper()
	res, err := control.Start(control.StartOptions{Home: home, Binary: bin, Args: []string{"--desktop-managed"}, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 3 * time.Second, Force: true}) })
	return res.Instance
}

func wantDaemon(t *testing.T, h *Handle, home string, inst control.Instance, foreign bool) {
	t.Helper()
	if h.Home() != home || h.PID() != inst.PID || h.Addr() != inst.ListenAddr || h.Foreign() != foreign {
		t.Fatalf("attached to home %q, PID %d, %s, foreign %v; want %q, PID %d, %s, foreign %v", h.Home(), h.PID(), h.Addr(), h.Foreign(), home, inst.PID, inst.ListenAddr, foreign)
	}
}

// The app shows the daemon of the computer's service, even beside one an earlier app started in the default home, and treats it as someone else's.
func TestLaunchAttachesToTheServiceDaemon(t *testing.T) {
	previous, _, _ := fakeCLIs(t)
	standard, svc := hostWithService(t)
	startIn(t, previous, standard)
	inst := startIn(t, previous, svc)
	mgr, err := config.Open(svc)
	if err != nil {
		t.Fatal(err)
	}
	token, err := mgr.WriteLocalCredential()
	if err != nil {
		t.Fatal(err)
	}

	h, err := Launch(LaunchOptions{AppVersion: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	wantDaemon(t, h, svc, inst, true)
	if h.Mode() != ModeExternal || h.PendingUpdate() != nil {
		t.Fatalf("the app would manage the service's daemon: mode %q, update %+v", h.Mode(), h.PendingUpdate())
	}
	if err := h.Refresh(); err != nil || h.Mode() != ModeExternal {
		t.Fatalf("after a refresh: mode %q, %v", h.Mode(), err)
	}
	if got := LocalCredential(h.Home(), h.WSURL()); got != token {
		t.Fatalf("the credential of the service's daemon was read as %q", got)
	}
	if got := Elsewhere(h.Home()); got != "" {
		t.Fatalf("the app shows this computer's daemon, yet it is said to be in %q", got)
	}
	if !ServiceElsewhere("") || ServiceElsewhere(svc) {
		t.Fatal("the service is not told apart from one of the app's own home")
	}
	h.Close()
	if !control.Alive(svc) {
		t.Fatal("quitting the app stopped the service's daemon")
	}
}

// An app variant with a home of its own, such as Kaji Studio, shows the computer's daemon too, even beside a daemon of its own. It turns to its own only when the user chose that, or when the computer's is gone.
func TestLaunchPrefersTheComputersDaemonToTheAppsOwn(t *testing.T) {
	previous, _, _ := fakeCLIs(t)
	_, svc := hostWithService(t)
	own := t.TempDir()
	t.Setenv("KAJI_HOME", own)
	ownInst, svcInst := startIn(t, previous, own), startIn(t, previous, svc)

	h, err := Launch(LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wantDaemon(t, h, svc, svcInst, true)
	PublishShown(h)
	if got := service.ShownHome(own, os.Getpid()); got != svc {
		t.Fatalf("kaji --app would use %q, the app shows %q", got, svc)
	}

	h, err = Launch(LaunchOptions{OwnHome: true})
	if err != nil {
		t.Fatal(err)
	}
	wantDaemon(t, h, "", ownInst, false)
	PublishShown(h)
	if got := service.ShownHome(own, os.Getpid()); got != own {
		t.Fatalf("kaji --app would use %q, the app shows %q", got, own)
	}
	if got := Elsewhere(h.Home()); got != svc {
		t.Fatalf("this computer's daemon is said to be in %q, want %q", got, svc)
	}

	// Nothing to switch to once the computer's daemon is gone.
	if _, err := control.Stop(svc, control.StopOptions{Timeout: 3 * time.Second, Force: true}); err != nil {
		t.Fatal(err)
	}
	if got := Elsewhere(""); got != "" {
		t.Fatalf("a stopped daemon is offered in %q", got)
	}
	h, err = Launch(LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wantDaemon(t, h, "", ownInst, false)
}

// Only an app that has a home of its own can choose it over the computer's daemon: the saved choice of a variant means nothing to the plain app.
func TestLaunchIgnoresOwnHomeWithoutOne(t *testing.T) {
	previous, _, _ := fakeCLIs(t)
	_, svc := hostWithService(t)
	inst := startIn(t, previous, svc)
	h, err := Launch(LaunchOptions{OwnHome: true})
	if err != nil {
		t.Fatal(err)
	}
	wantDaemon(t, h, svc, inst, true)
}

// The app and the service both start at login. The app waits for the service instead of running a second daemon.
func TestLaunchWaitsForAServiceThatIsStarting(t *testing.T) {
	previous, _, _ := fakeCLIs(t)
	_, svc := hostWithService(t)
	serviceRunning = func() bool { return true }
	started := make(chan control.Instance, 1)
	go func() {
		time.Sleep(700 * time.Millisecond)
		res, _ := control.Start(control.StartOptions{Home: svc, Binary: previous, Timeout: 20 * time.Second})
		started <- res.Instance
	}()
	t.Cleanup(func() { _, _ = control.Stop(svc, control.StopOptions{Timeout: 3 * time.Second, Force: true}) })
	h, err := Launch(LaunchOptions{})
	inst := <-started
	if err != nil {
		t.Fatal(err)
	}
	wantDaemon(t, h, svc, inst, true)
}

// A daemon on a computer full of building sessions can take longer than a second to answer, and is still the one to show.
func TestLaunchAttachesToABusyDaemon(t *testing.T) {
	previous, _, _ := fakeCLIs(t)
	t.Setenv("KAJI_TEST_SLOW_HEALTH", "1500ms")
	_, svc := hostWithService(t)
	inst := startIn(t, previous, svc)
	if err := os.WriteFile(filepath.Join(svc, "busy"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := Launch(LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wantDaemon(t, h, svc, inst, true)
}

func TestLaunchConnectOnlyTakesTheDaemonOfItsHome(t *testing.T) {
	previous, _, _ := fakeCLIs(t)
	hostWithService(t)
	home := t.TempDir()
	inst := startIn(t, previous, home)
	h, err := Launch(LaunchOptions{Home: home, ConnectOnly: true, AppVersion: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	wantDaemon(t, h, home, inst, false)
	if h.Mode() != ModeExternal || h.PendingUpdate() != nil {
		t.Fatalf("mode %q, update %+v", h.Mode(), h.PendingUpdate())
	}
}

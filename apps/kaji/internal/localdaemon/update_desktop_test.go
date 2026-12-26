//go:build !js && !ios && !android

package localdaemon

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The tests run this test binary as a stand-in kaji CLI: started as `<name> daemon run --home <home> ...` with fakeDaemonEnv set, it serves /health for the version its file name carries (kaji-<version>) and records itself in the home's PID file, as `kaji daemon run` does. kaji-broken exits at once, like a new version that cannot start.
const fakeDaemonEnv = "KAJI_LOCALDAEMON_FAKE_DAEMON"

func TestMain(m *testing.M) {
	if os.Getenv(fakeDaemonEnv) == "1" && len(os.Args) > 3 && os.Args[1] == "daemon" && os.Args[2] == "run" {
		runFakeDaemon()
		return
	}
	os.Exit(m.Run())
}

func runFakeDaemon() {
	version := strings.TrimPrefix(filepath.Base(os.Args[0]), "kaji-")
	if version == "broken" {
		os.Exit(3)
	}
	home := ""
	listen := "127.0.0.1:0"
	for i, a := range os.Args {
		if a == "--home" && i+1 < len(os.Args) {
			home = os.Args[i+1]
		}
		if a == "--listen" && i+1 < len(os.Args) {
			listen = os.Args[i+1]
		}
	}
	mgr, err := config.Open(home)
	if err != nil {
		os.Exit(4)
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		os.Exit(5)
	}
	mux := http.NewServeMux()
	slow, _ := time.ParseDuration(os.Getenv("KAJI_TEST_SLOW_HEALTH"))
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := os.Stat(filepath.Join(home, "busy")); err == nil {
			time.Sleep(slow)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "serverId": mgr.ServerID()})
	})
	go func() { _ = http.Serve(ln, mux) }()
	exe, _ := filepath.Abs(os.Args[0])
	if override := os.Getenv("KAJI_TEST_EXECUTABLE"); override != "" {
		exe = override
	}
	buildSHA := os.Getenv("KAJI_TEST_BUILD_SHA256")
	if buildSHA == "" {
		buildSHA, _ = devrelease.Digest(exe)
	}
	revision := protocol.StudioProtocolRevision
	if os.Getenv("KAJI_TEST_LEGACY_STUDIO") == "1" {
		revision = 0
	}
	_ = mgr.WritePID(config.PIDRecord{StudioRevision: revision, PID: os.Getpid(), ListenAddr: ln.Addr().String(), ServerID: mgr.ServerID(), Version: version, BuildSHA256: buildSHA, DesktopManaged: true, StartedAt: time.Now(), Executable: exe})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	os.Exit(0)
}

// fakeCLIs lays out stand-in CLIs: a copy of the test binary for the previous version (a separate file, as the CLI of an app bundle that was replaced) and links for the new and the broken one.
func fakeCLIs(t *testing.T) (previous, current, broken string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	previous = filepath.Join(dir, "kaji-0.9.0")
	src, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.OpenFile(previous, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	current = filepath.Join(dir, "kaji-1.0.0")
	broken = filepath.Join(dir, "kaji-broken")
	for _, link := range []string{current, broken} {
		if err := os.Symlink(self, link); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(fakeDaemonEnv, "1")
	return previous, current, broken
}

// startPrevious starts the previous version as the app-managed daemon of a new home and stops whatever serves it when the test ends.
func startPrevious(t *testing.T, previous string) (string, control.Instance) {
	t.Helper()
	home := t.TempDir()
	res, err := control.Start(control.StartOptions{Home: home, Binary: previous, Args: []string{"--desktop-managed"}, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 3 * time.Second, Force: true}) })
	return home, res.Instance
}

func running(t *testing.T, home string) control.Instance {
	t.Helper()
	inst, ok, err := control.Find(home)
	if err != nil || !ok || !inst.Healthy {
		t.Fatalf("no healthy daemon for the home: %+v, %v, %v", inst, ok, err)
	}
	return inst
}

func TestLaunchAdoptsDaemonOfAnotherVersionAndReplacesIt(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", current)
	home, old := startPrevious(t, previous)

	// The busy old daemon is adopted, not stopped: the update waits for the app to replace it.
	h, err := Launch(LaunchOptions{Home: home, PreferManaged: true, AppVersion: "1.0.0", StartTimeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if h.Mode() != ModeManaged || h.PID() != old.PID || h.Addr() != old.ListenAddr {
		t.Fatalf("launch: mode %s pid %d addr %s; want the old daemon %d at %s", h.Mode(), h.PID(), h.Addr(), old.PID, old.ListenAddr)
	}
	p := h.PendingUpdate()
	if p == nil || p.From != "0.9.0" || p.To != "1.0.0" || filepath.Base(p.Executable) != "kaji-0.9.0" {
		t.Fatalf("pending update = %+v", p)
	}
	if inst := running(t, home); inst.PID != old.PID {
		t.Fatalf("the old daemon was replaced at launch: %+v", inst)
	}

	// The same version is adopted without an update.
	same, err := Launch(LaunchOptions{Home: home, PreferManaged: true, AppVersion: "0.9.0"})
	if err != nil || same.PendingUpdate() != nil {
		t.Fatalf("same-version launch: %+v, %v", same.PendingUpdate(), err)
	}

	res, err := h.Replace()
	if err != nil {
		t.Fatal(err)
	}
	if res.RolledBack || res.Version != "1.0.0" || res.LogPath == "" {
		t.Fatalf("replace = %+v", res)
	}
	inst := running(t, home)
	if inst.Version != "1.0.0" || inst.PID == old.PID || h.PID() != inst.PID || h.Addr() != inst.ListenAddr || h.PendingUpdate() != nil {
		t.Fatalf("after replace: daemon %+v, handle pid %d addr %s pending %+v", inst, h.PID(), h.Addr(), h.PendingUpdate())
	}
}

func TestReplaceRollsBackWhenTheNewVersionDoesNotStart(t *testing.T) {
	previous, _, broken := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", broken)
	home, old := startPrevious(t, previous)
	h, err := Launch(LaunchOptions{Home: home, PreferManaged: true, AppVersion: "1.0.0", StartTimeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.Replace()
	if err != nil {
		t.Fatal(err)
	}
	if !res.RolledBack || res.Version != "0.9.0" || res.LogPath == "" {
		t.Fatalf("replace = %+v", res)
	}
	inst := running(t, home)
	if inst.Version != "0.9.0" || inst.PID == old.PID || h.PID() != inst.PID {
		t.Fatalf("after rollback: daemon %+v, handle pid %d", inst, h.PID())
	}
}

func TestReplaceLeavesTheDaemonOnAHomeWhoseConfigIsRefused(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", current)
	home, old := startPrevious(t, previous)
	h, err := Launch(LaunchOptions{Home: home, PreferManaged: true, AppVersion: "1.0.0", StartTimeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("session_max_cost_usd: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Replace(); err == nil || !strings.Contains(err.Error(), "config.yaml") {
		t.Fatalf("replace = %v", err)
	}
	if inst := running(t, home); inst.PID != old.PID {
		t.Fatalf("daemon %+v, want the old one, pid %d", inst, old.PID)
	}
}

func TestReplaceFailsWithTheLogWhenThePreviousBinaryIsGone(t *testing.T) {
	previous, _, broken := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", broken)
	home, _ := startPrevious(t, previous)
	h, err := Launch(LaunchOptions{Home: home, PreferManaged: true, AppVersion: "1.0.0", StartTimeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	// The previous version's file was replaced (an app bundle updated in place).
	if err := os.Remove(previous); err != nil {
		t.Fatal(err)
	}
	res, err := h.Replace()
	if !errors.Is(err, ErrReplaceFailed) || res.RolledBack || res.LogPath == "" || !strings.Contains(err.Error(), res.LogPath) {
		t.Fatalf("replace = %+v, %v", res, err)
	}
	if _, ok, _ := control.Find(home); ok {
		t.Fatal("a daemon still serves the home after a failed update")
	}
}

func TestUpdateRestartAllowedCapsRestartsPerDay(t *testing.T) {
	loc := time.FixedZone("test", 9*3600)
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, loc)
	yesterday := now.Add(-20 * time.Hour)
	morning := time.Date(2026, 12, 3, 8, 0, 0, 0, loc)
	noon := time.Date(2026, 12, 3, 12, 0, 0, 0, loc)
	if ok, _ := UpdateRestartAllowed([]time.Time{yesterday, yesterday, morning}, 2, now); !ok {
		t.Fatal("yesterday's restarts counted against today")
	}
	ok, retryAt := UpdateRestartAllowed([]time.Time{morning, noon}, 2, now)
	if ok || !retryAt.Equal(time.Date(2026, 12, 4, 0, 0, 0, 0, loc)) {
		t.Fatalf("at the cap: allowed %v, retry %v", ok, retryAt)
	}
	if ok, _ := UpdateRestartAllowed([]time.Time{morning, noon}, 3, now); !ok {
		t.Fatal("a raised cap still refused")
	}
	if got := PruneRestartHistory([]time.Time{yesterday, morning, noon}, now); len(got) != 2 {
		t.Fatalf("pruned history = %v", got)
	}
}

func TestStudioDetectsMissingRPCsAtSameVersion(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", current)
	t.Setenv("KAJI_TEST_LEGACY_STUDIO", "1")
	home, old := startPrevious(t, previous)
	h, err := Launch(LaunchOptions{Home: home, PreferManaged: true, AppVersion: "0.9.0"})
	if err != nil || h.PendingUpdate() == nil || h.PID() != old.PID {
		t.Fatalf("expected a deferred update, got %v %v", h, err)
	}
}

// selectCLI makes binary the selected backend of home, as the app does for a downloaded release and the user for a build of theirs.
func selectCLI(t *testing.T, home, binary, version, repo string) {
	t.Helper()
	sum, err := devrelease.Digest(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := devrelease.SaveDaemonSelection(home, devrelease.DaemonSelection{Current: devrelease.DaemonTarget{Binary: binary, SHA256: sum, Version: version, Repo: repo, Protocol: protocol.ProtocolVersion}}); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchKeepsANewerDaemonUnlessTheUserPickedAnother(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", "")
	home := t.TempDir()
	// The daemon that runs is the one of a local build of the whole app.
	left := devrelease.Binary(filepath.Join(home, "desktop-builds", "versions", "left"), "kaji-cli")
	if err := os.MkdirAll(filepath.Dir(left), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(previous, left); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_TEST_EXECUTABLE", left)
	if _, err := control.Start(control.StartOptions{Home: home, Binary: previous, Args: []string{"--desktop-managed"}, Timeout: 20 * time.Second}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 3 * time.Second, Force: true}) })

	const released = backendrelease.Repository
	for _, tc := range []struct {
		name, version, repo string
		env                 string // $KAJI_CLI_PATH
		app                 string // desktop-builds/selected.json, the local build of the whole app
		want                bool
	}{
		{name: "older release", version: "0.8.0", repo: released, app: "{}"},
		{name: "newer release", version: "1.0.0", repo: released, app: "{}", want: true},
		{name: "version without an order", version: "custom", repo: released, app: "{}", want: true},
		{name: "backend the user selected", version: "0.8.0", app: "{}", want: true},
		{name: "KAJI_CLI_PATH", version: "0.8.0", repo: released, env: current, app: "{}", want: true},
		{name: "local build of the app", version: "0.8.0", repo: released, app: `{"Current":{"ID":"other"}}`, want: true},
		{name: "back from the build that runs", version: "0.8.0", repo: released, app: `{"Previous":{"ID":"left"}}`, want: true},
		{name: "back from another build", version: "0.8.0", repo: released, app: `{"Previous":{"ID":"other"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selectCLI(t, home, current, tc.version, tc.repo)
			t.Setenv("KAJI_CLI_PATH", tc.env)
			if err := os.WriteFile(filepath.Join(home, "desktop-builds", "selected.json"), []byte(tc.app), 0o600); err != nil {
				t.Fatal(err)
			}
			h, err := Launch(LaunchOptions{Home: home, AppVersion: "0.8.0", StartTimeout: 20 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			if p := h.PendingUpdate(); (p != nil) != tc.want {
				t.Fatalf("daemon 0.9.0, app wants %s: pending update %+v", tc.version, p)
			}
		})
	}
}

func TestLaunchReplacesANewerDaemonThatLacksRPCs(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", "")
	t.Setenv("KAJI_TEST_LEGACY_STUDIO", "1")
	home, _ := startPrevious(t, previous)
	selectCLI(t, home, current, "0.8.0", backendrelease.Repository)
	h, err := Launch(LaunchOptions{Home: home, AppVersion: "0.8.0"})
	if err != nil || h.PendingUpdate() == nil {
		t.Fatalf("pending update %+v, %v", h.PendingUpdate(), err)
	}
}

func TestRefreshDropsAnUpdateTheDaemonIsPast(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", "")
	home, old := startPrevious(t, previous)
	launch := func(repo string) *Handle {
		t.Helper()
		selectCLI(t, home, current, "1.0.0", repo)
		h, err := Launch(LaunchOptions{Home: home, AppVersion: "0.9.0", StartTimeout: 20 * time.Second})
		if err != nil || h.PendingUpdate() == nil {
			t.Fatalf("pending update %+v, %v", h.PendingUpdate(), err)
		}
		return h
	}
	offered, picked := launch(backendrelease.Repository), launch("")

	// Another version of the app replaces the daemon first.
	newer := filepath.Join(t.TempDir(), "kaji-1.1.0")
	if err := os.Symlink(current, newer); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Start(control.StartOptions{Home: home, Binary: newer, Args: []string{"--listen", old.ListenAddr, "--desktop-managed"}, Timeout: 20 * time.Second}); err != nil {
		t.Fatal(err)
	}
	for _, h := range []*Handle{offered, picked} {
		if err := h.Refresh(); err != nil {
			t.Fatal(err)
		}
	}
	if p := offered.PendingUpdate(); p != nil {
		t.Fatalf("daemon 1.1.0 would be replaced: %+v", p)
	}
	// The user can still go back to an older build.
	res, err := picked.Replace()
	if err != nil || res.RolledBack || running(t, home).Version != "1.0.0" {
		t.Fatalf("replace = %+v, %v", res, err)
	}
}

func TestLaunchReturnsErrNoDaemonBinaryWithoutCLI(t *testing.T) {
	t.Setenv("KAJI_CLI_PATH", filepath.Join(t.TempDir(), "does-not-exist"))
	home := t.TempDir()
	_, err := Launch(LaunchOptions{Home: home, Listen: "127.0.0.1:0"})
	if !errors.Is(err, ErrNoDaemonBinary) {
		t.Fatalf("Launch without CLI = %v, want ErrNoDaemonBinary", err)
	}
}

func TestActiveCLISelectionPrecedence(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	home := t.TempDir()

	// Without KAJI_CLI_PATH, verified selected.json wins.
	t.Setenv("KAJI_CLI_PATH", "")
	sum, err := devrelease.Digest(current)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{
		Binary:   current,
		SHA256:   sum,
		Version:  "1.0.0",
		Protocol: protocol.ProtocolVersion,
	}); err != nil {
		t.Fatal(err)
	}
	if got := ActiveCLI(home); got != current {
		t.Fatalf("ActiveCLI(home) = %q, want %q", got, current)
	}
	for app, want := range map[string]string{"0.9.0.4": current, "1.0.0": current, "1.0.0.1-dev.3": previous, "1.1.0": previous, "unknown": current} {
		if got, _ := selectedCLI(home, app, previous); got != want {
			t.Errorf("app %s with a local 1.0.0 selected runs %q, want %q", app, got, want)
		}
	}
	if got, _ := selectedCLI(home, "1.1.0", ""); got != current {
		t.Fatal("dropped the selection without a bundled CLI to run")
	}
	if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{Binary: current, Repo: backendrelease.Repository, SHA256: sum, Version: "1.0.0", Protocol: protocol.ProtocolVersion}); err != nil {
		t.Fatal(err)
	}
	if got, _ := selectedCLI(home, "0.9.0", previous); got != current {
		t.Fatal("lost a newer downloaded backend")
	}
	if got, _ := selectedCLI(home, "1.0.0", previous); got != previous {
		t.Fatal("download still shadows the updated bundle")
	}

	// $KAJI_CLI_PATH takes precedence over selected.json.
	t.Setenv("KAJI_CLI_PATH", previous)
	if got := ActiveCLI(home); got != previous {
		t.Fatalf("ActiveCLI with KAJI_CLI_PATH = %q, want %q", got, previous)
	}
}

func TestReplaceWithHotSwapSameAddressAndRollback(t *testing.T) {
	previous, _, broken := fakeCLIs(t)
	// Use a distinct file copy for current (separate inode from broken, which is a symlink to self).
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(t.TempDir(), "kaji-1.0.0")
	src, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.OpenFile(current, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		src.Close()
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		src.Close()
		dst.Close()
		t.Fatal(err)
	}
	src.Close()
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("KAJI_CLI_PATH", previous)
	home, old := startPrevious(t, previous)

	// Adopted at same version (no PendingUpdate).
	h, err := Launch(LaunchOptions{Home: home, AppVersion: "0.9.0", StartTimeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if h.PendingUpdate() != nil {
		t.Fatalf("unexpected pending update: %+v", h.PendingUpdate())
	}

	// Hot-swap directly via ReplaceWith keeping the same listen address.
	res, err := h.ReplaceWith(current, "1.0.0")
	if err != nil {
		t.Fatalf("ReplaceWith current: %v", err)
	}
	if res.RolledBack || res.Version != "1.0.0" {
		t.Fatalf("ReplaceWith result = %+v", res)
	}
	inst := running(t, home)
	if inst.Version != "1.0.0" || inst.PID == old.PID || inst.ListenAddr != old.ListenAddr || h.PID() != inst.PID || h.Addr() != old.ListenAddr {
		t.Fatalf("after ReplaceWith: inst=%+v old=%+v handle=(pid=%d addr=%s)", inst, old, h.PID(), h.Addr())
	}

	// ReplaceWith broken binary rolls back automatically to 1.0.0 on the same address.
	rb, err := h.ReplaceWith(broken, "2.0.0")
	if err != nil {
		t.Fatalf("ReplaceWith broken: %v", err)
	}
	if !rb.RolledBack || rb.Version != "1.0.0" {
		t.Fatalf("rollback result = %+v", rb)
	}
	afterRB := running(t, home)
	if afterRB.Version != "1.0.0" || afterRB.ListenAddr != old.ListenAddr || h.PID() != afterRB.PID {
		t.Fatalf("after rollback: inst=%+v handle=(pid=%d addr=%s)", afterRB, h.PID(), h.Addr())
	}
}

func TestHandleRefreshAfterOutOfBandSwap(t *testing.T) {
	previous, current, _ := fakeCLIs(t)
	t.Setenv("KAJI_CLI_PATH", previous)
	home, old := startPrevious(t, previous)

	h, err := Launch(LaunchOptions{Home: home, AppVersion: "0.9.0", StartTimeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}

	// Swap out-of-band (as `kaji daemon swap` would).
	if _, err := control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}); err != nil {
		t.Fatal(err)
	}
	next, err := control.Start(control.StartOptions{Home: home, Binary: current, Args: []string{"--listen", old.ListenAddr, "--desktop-managed"}, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}

	if err := h.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if h.PID() != next.Instance.PID || h.Addr() != next.Instance.ListenAddr || h.Mode() != ModeManaged {
		t.Fatalf("after Refresh: pid=%d addr=%s mode=%s; want pid=%d addr=%s", h.PID(), h.Addr(), h.Mode(), next.Instance.PID, next.Instance.ListenAddr)
	}
}

func TestLaunchDetectsSameVersionDifferentBuildSHA256(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeDaemonEnv, "1")

	oldDir := t.TempDir()
	oldBin := filepath.Join(oldDir, "kaji-0.1.0")
	src, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.OpenFile(oldBin, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		src.Close()
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		src.Close()
		dst.Close()
		t.Fatal(err)
	}
	src.Close()
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}

	// Build a second executable with the same marketing version (0.1.0) and a distinct SHA-256 digest.
	newDir := t.TempDir()
	newBin := filepath.Join(newDir, "kaji-0.1.0")
	wrapper := "#!/bin/sh\nKAJI_TEST_EXECUTABLE=\"" + newBin + "\" exec \"" + oldBin + "\" \"$@\"\n"
	if err := os.WriteFile(newBin, []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	oldSHA, err := devrelease.Digest(oldBin)
	if err != nil {
		t.Fatal(err)
	}
	newSHA, err := devrelease.Digest(newBin)
	if err != nil {
		t.Fatal(err)
	}
	if oldSHA == newSHA {
		t.Fatal("expected distinct SHA-256 digests for old and new binaries")
	}

	home, old := startPrevious(t, oldBin)
	if old.Version != "0.1.0" || old.BuildSHA256 != oldSHA {
		t.Fatalf("old daemon = %+v, want version 0.1.0 sha %s", old, oldSHA)
	}

	// Point KAJI_CLI_PATH at the new 0.1.0 binary; Launch must offer a PendingUpdate even though Version is identical.
	t.Setenv("KAJI_CLI_PATH", newBin)
	h, err := Launch(LaunchOptions{Home: home, PreferManaged: true, AppVersion: "0.1.0", StartTimeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	p := h.PendingUpdate()
	if p == nil || p.From != "0.1.0" || p.To != "0.1.0" || p.TargetSHA256 != newSHA {
		t.Fatalf("expected same-version PendingUpdate with TargetSHA256=%s, got %+v", newSHA, p)
	}

	// Refresh before replacing must keep PendingUpdate because the running daemon still has oldSHA.
	if err := h.Refresh(); err != nil {
		t.Fatalf("Refresh before replace: %v", err)
	}
	if h.PendingUpdate() == nil {
		t.Fatal("Refresh cleared PendingUpdate while running daemon still had old BuildSHA256")
	}

	// Replace swaps to newBin and clears PendingUpdate.
	res, err := h.Replace()
	if err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if res.RolledBack || res.Version != "0.1.0" {
		t.Fatalf("Replace = %+v", res)
	}
	inst := running(t, home)
	if inst.PID == old.PID || inst.BuildSHA256 != newSHA || h.PendingUpdate() != nil {
		t.Fatalf("after Replace: inst=%+v pending=%+v", inst, h.PendingUpdate())
	}

	// Launching again against the already-replaced binary offers no PendingUpdate.
	again, err := Launch(LaunchOptions{Home: home, PreferManaged: true, AppVersion: "0.1.0"})
	if err != nil || again.PendingUpdate() != nil {
		t.Fatalf("launch after replace: pending=%+v err=%v", again.PendingUpdate(), err)
	}
}

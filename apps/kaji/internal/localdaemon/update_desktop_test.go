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
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "serverId": mgr.ServerID()})
	})
	go func() { _ = http.Serve(ln, mux) }()
	exe, _ := filepath.Abs(os.Args[0])
	revision := protocol.StudioProtocolRevision
	if os.Getenv("KAJI_TEST_LEGACY_STUDIO") == "1" {
		revision = 0
	}
	_ = mgr.WritePID(config.PIDRecord{StudioRevision: revision, PID: os.Getpid(), ListenAddr: ln.Addr().String(), ServerID: mgr.ServerID(), Version: version, DesktopManaged: true, StartedAt: time.Now(), Executable: exe})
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

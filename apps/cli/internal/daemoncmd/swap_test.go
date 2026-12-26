//go:build unix && !ios && !android

package daemoncmd

import (
	"context"
	"flag"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const swapHelperEnv = "SWAP_TEST_HELPER_DAEMON"

func TestMain(m *testing.M) {
	if os.Getenv(clusterHelperEnv) == "1" && len(os.Args) > 2 {
		os.Exit(runClusterHelper(os.Args[1:]))
	}
	if filepath.Base(os.Args[0]) == "launchctl" && len(os.Args) > 1 {
		os.Exit(runFakeLaunchctl(os.Args[1:]))
	}
	if os.Getenv(launchdDirEnv) != "" && len(os.Args) > 2 && os.Args[1] == "daemon" && os.Args[2] == "start" {
		os.Exit(runDaemonStartHelper(os.Args[3:]))
	}
	if os.Getenv(swapHelperEnv) == "1" && len(os.Args) > 2 && os.Args[1] == "daemon" && os.Args[2] == "run" {
		os.Exit(runSwapHelperDaemon(os.Args[3:]))
	}
	if version := os.Getenv(forwardHelperEnv); version != "" {
		os.Exit(runForwardHelper(version, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runSwapHelperDaemon(args []string) int {
	ver := strings.TrimPrefix(filepath.Base(os.Args[0]), "kaji-")
	if ver == "broken" {
		return 3
	}
	server.Version = ver
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	home := fs.String("home", "", "")
	listen := fs.String("listen", "127.0.0.1:0", "")
	desktopManaged := fs.Bool("desktop-managed", false, "")
	serviceManaged := fs.Bool("service-managed", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if session := os.Getenv(launchdSessionEnv); session != "" {
		_ = os.WriteFile(filepath.Join(*home, "started-in"), []byte(session+"|"+os.Getenv("SSH_AUTH_SOCK")+"|"+os.Getenv("SHOP_NAME")), 0o600)
	}
	intents := make(chan server.LifecycleIntent, 1)
	d, err := server.Start(server.Options{
		HomeDir:        *home,
		ListenAddr:     *listen,
		DesktopManaged: *desktopManaged,
		ServiceManaged: *serviceManaged,
		OnLifecycle: func(in server.LifecycleIntent) {
			select {
			case intents <- in:
			default:
			}
		},
	})
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	select {
	case <-sig:
		d.Close()
	case <-intents:
	}
	return 0
}

func makeSwapTestBinaries(t *testing.T) (v1, v2, broken string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	copyBin := func(name string) string {
		dstPath := filepath.Join(dir, name)
		src, err := os.Open(self)
		if err != nil {
			t.Fatal(err)
		}
		defer src.Close()
		dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY, 0o755)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(dst, src); err != nil {
			t.Fatal(err)
		}
		// Distinct bytes give every version its own build hash.
		if _, err := dst.WriteString(name); err != nil {
			t.Fatal(err)
		}
		if err := dst.Close(); err != nil {
			t.Fatal(err)
		}
		return dstPath
	}
	t.Setenv(swapHelperEnv, "1")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	return copyBin("kaji-0.1.0"), copyBin("kaji-0.2.0"), copyBin("kaji-broken")
}

func TestSwapDaemonHotSwapAndRollback(t *testing.T) {
	v1, v2, broken := makeSwapTestBinaries(t)
	home := t.TempDir()
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })

	start1, err := control.Start(control.StartOptions{
		Home:    home,
		Binary:  v1,
		Args:    []string{"--listen", "127.0.0.1:0", "--desktop-managed"},
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatalf("start v1: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Hot-swap v1 -> v2 (runs ProbeBinary + Freeze + keepTerminals shutdown + same-addr restart).
	res, err := SwapDaemon(ctx, SwapOptions{
		Home:    home,
		Binary:  v2,
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatalf("SwapDaemon v2: %v", err)
	}
	if res.Action != "swapped" || res.Version != "0.2.0" || res.Listen != start1.Instance.ListenAddr || res.PID == start1.Instance.PID {
		t.Fatalf("unexpected swap result: %+v (v1=%+v)", res, start1.Instance)
	}
	if active := devrelease.ActiveDaemonBinary(home); active != v2 {
		t.Fatalf("ActiveDaemonBinary = %q, want %q", active, v2)
	}
	inst, ok, err := control.Find(home)
	if err != nil || !ok || !inst.Healthy || !inst.DesktopManaged || inst.Version != "0.2.0" {
		t.Fatalf("running after swap: %+v ok=%v err=%v", inst, ok, err)
	}

	// Swap to broken binary with SkipProbe=true triggers automatic rollback to v2 and reverts selected.json.
	rbRes, rbErr := SwapDaemon(ctx, SwapOptions{
		Home:      home,
		Binary:    broken,
		SkipProbe: true,
		Timeout:   20 * time.Second,
	})
	if rbErr == nil || !rbRes.RolledBack || rbRes.Version != "0.2.0" {
		t.Fatalf("expected rollback error, got res=%+v err=%v", rbRes, rbErr)
	}
	afterRB, ok, err := control.Find(home)
	if err != nil || !ok || !afterRB.Healthy || afterRB.Version != "0.2.0" || afterRB.ListenAddr != start1.Instance.ListenAddr {
		t.Fatalf("after rollback: %+v ok=%v err=%v", afterRB, ok, err)
	}
	if active := devrelease.ActiveDaemonBinary(home); active != v2 {
		t.Fatalf("selected.json not reverted on rollback: got %q, want %q", active, v2)
	}
	if got := pinnedBinary(home, afterRB); got != v2 {
		t.Fatalf("pinned binary %q, want %q", got, v2)
	}
	if b, ok := HomeBuild(ctx, home); !ok || b.Version != "0.2.0" {
		t.Fatalf("home build = %+v, %v", b, ok)
	}

	// The CLI of the desktop app replaces a pinned one without being pinned, and a failed start brings the pin back.
	if res, err := SwapDaemon(ctx, SwapOptions{Home: home, Binary: broken, Bundled: true, SkipProbe: true, Timeout: 20 * time.Second}); err == nil || !res.RolledBack {
		t.Fatalf("broken bundled CLI: %+v, %v", res, err)
	}
	if active := devrelease.ActiveDaemonBinary(home); active != v2 {
		t.Fatalf("pin after a failed return to the bundled CLI: %q, want %q", active, v2)
	}
	bundled, err := SwapDaemon(ctx, SwapOptions{Home: home, Binary: v1, Bundled: true, Timeout: 20 * time.Second})
	if err != nil || bundled.Action != "swapped" || bundled.Version != "0.1.0" || bundled.Listen != start1.Instance.ListenAddr {
		t.Fatalf("bundled swap: %+v, %v", bundled, err)
	}
	if sel, err := devrelease.LoadDaemonSelection(home); err != nil || sel != (devrelease.DaemonSelection{}) {
		t.Fatalf("selection after a bundled swap: %+v, %v", sel, err)
	}

	// A pin on the bundled CLI itself is cleared without a restart.
	sum, err := devrelease.Digest(v1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{Binary: v1, SHA256: sum, Version: "0.1.0"}); err != nil {
		t.Fatal(err)
	}
	same, err := SwapDaemon(ctx, SwapOptions{Home: home, Binary: v1, Bundled: true, Timeout: 20 * time.Second})
	if err != nil || same.Action != "already_running" || same.PID != bundled.PID {
		t.Fatalf("bundled swap to the running CLI: %+v, %v", same, err)
	}
	if sel, err := devrelease.LoadDaemonSelection(home); err != nil || sel != (devrelease.DaemonSelection{}) {
		t.Fatalf("selection after clearing: %+v, %v", sel, err)
	}
}

func TestStopWhenIdleLeavesABusyDaemonAlone(t *testing.T) {
	v1, _, _ := makeSwapTestBinaries(t)
	home := t.TempDir()
	prev := cmdutil.FlagHome
	cmdutil.FlagHome = home
	t.Cleanup(func() {
		cmdutil.FlagHome = prev
		_, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true})
	})
	started, err := control.Start(control.StartOptions{Home: home, Binary: v1, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl, err := devrelease.Connect(ctx, started.Instance)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// The demo provider's turn runs in the daemon and waits at its permission prompt.
	a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	stop := func() error {
		cmd := newDaemonStopCmd()
		cmd.SetArgs([]string{"--when-idle", "--keep-terminals"})
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		return cmd.ExecuteContext(ctx)
	}
	for {
		b, err := cl.DaemonBusy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if b.Busy {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The SSH bootstrap script looks for these words.
	if err := stop(); err == nil || !strings.Contains(err.Error(), "daemon is busy") {
		t.Fatalf("stop while busy: %v", err)
	}
	if b, err := cl.DaemonBusy(ctx); err != nil || b.PreparingRestart {
		t.Fatalf("the daemon still holds new work: %+v, %v", b, err)
	}
	if err := cl.DeleteSession(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := control.Find(home); ok || err != nil {
		t.Fatalf("still running: %v, %v", ok, err)
	}
}

// $KAJI_HOST names the daemon a command acts on, so stop must not wait for this computer's instead, nor send the request of one to the other.
func TestStopReachesTheDaemonItMeans(t *testing.T) {
	v1, _, _ := makeSwapTestBinaries(t)
	home := t.TempDir()
	prevHome, prevChanged := cmdutil.FlagHome, cmdutil.RootFlagChanged
	cmdutil.FlagHome = home
	t.Cleanup(func() {
		cmdutil.FlagHome, cmdutil.RootFlagChanged = prevHome, prevChanged
		_, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true})
	})
	local, err := control.Start(control.StartOptions{Home: home, Binary: v1, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan server.LifecycleIntent, 1)
	remote, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", OnLifecycle: func(in server.LifecycleIntent) { asked <- in }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_HOST", remote.Addr())
	stop := func(args ...string) error {
		cmd := newDaemonStopCmd()
		cmd.SetArgs(args)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		return cmd.ExecuteContext(t.Context())
	}

	// The connection the local path makes is to the daemon it found, whatever the environment says.
	cl, err := dialInstance(t.Context(), local.Instance)
	if err != nil {
		t.Fatal(err)
	}
	if id := cl.ServerInfo().ServerID; id != local.Instance.ServerID {
		t.Fatalf("connected to %s instead of the local daemon %s", id, local.Instance.ServerID)
	}
	cl.Close()

	for _, flag := range []string{"--force", "--when-idle"} {
		if err := stop(flag); err == nil || !strings.Contains(err.Error(), "local daemon") {
			t.Fatalf("stop %s with $KAJI_HOST: %v", flag, err)
		}
	}
	if err := stop(); err != nil {
		t.Fatalf("stop with $KAJI_HOST: %v", err)
	}
	select {
	case <-asked:
	case <-time.After(20 * time.Second):
		t.Fatal("the daemon of $KAJI_HOST was not asked to stop")
	}
	if inst, ok, err := control.Find(home); err != nil || !ok || inst.PID != local.Instance.PID {
		t.Fatalf("the local daemon was stopped: %+v %v %v", inst, ok, err)
	}

	cmdutil.RootFlagChanged = func(name string) bool { return name == "home" }
	if err := stop("--when-idle"); err != nil {
		t.Fatalf("stop --home with $KAJI_HOST: %v", err)
	}
	if _, ok, err := control.Find(home); ok || err != nil {
		t.Fatalf("the daemon of --home still runs: %v, %v", ok, err)
	}
}

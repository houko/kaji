//go:build unix && !ios && !android

// The package is external because the server depends on control.
package control_test

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

const helperEnv = "KAJI_CONTROL_TEST_DAEMON"

// TestMain lets the test binary stand in for `kaji daemon run --home <home>`.
func TestMain(m *testing.M) {
	// The helper daemons inherit these, so they neither probe the coding agent CLIs installed on this machine for model catalogs nor pick one to name workspaces and sessions.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	if os.Getenv(helperEnv) == "1" {
		os.Exit(runHelperDaemon(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runHelperDaemon(args []string) int {
	if len(args) < 2 || args[0] != "daemon" || args[1] != "run" {
		return 2
	}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	home := fs.String("home", "", "")
	listen := fs.String("listen", "127.0.0.1:0", "")
	if err := fs.Parse(args[2:]); err != nil {
		return 2
	}
	d, err := server.Start(server.Options{HomeDir: *home, ListenAddr: *listen})
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	d.Close()
	return 0
}

func helperStart(t *testing.T, home string, extra ...string) control.StartResult {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	res, err := control.Start(control.StartOptions{
		Home:    home,
		Binary:  exe,
		Args:    append([]string{"--listen", "127.0.0.1:0"}, extra...),
		Env:     append(os.Environ(), helperEnv+"=1"),
		Timeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestStartFindStop(t *testing.T) {
	home := t.TempDir()
	if _, ok, err := control.Find(home); err != nil || ok {
		t.Fatalf("fresh home should have no daemon: ok=%v err=%v", ok, err)
	}

	res := helperStart(t, home)
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Force: true}) })
	if !res.Spawned || !res.Instance.Healthy || res.Instance.PID == os.Getpid() {
		t.Fatalf("unexpected start result %+v", res)
	}

	again := helperStart(t, home)
	if again.Spawned || again.Instance.PID != res.Instance.PID {
		t.Fatalf("second start should reuse the running daemon: %+v", again)
	}

	inst, ok, err := control.Find(home)
	if err != nil || !ok || !inst.Healthy || inst.PID != res.Instance.PID {
		t.Fatalf("find = %+v %v %v", inst, ok, err)
	}

	// A failing shutdown RPC falls back to SIGTERM.
	stopped, err := control.Stop(home, control.StopOptions{
		Timeout: 10 * time.Second,
		RequestShutdown: func(context.Context, control.Instance) error {
			return errors.New("rpc unavailable")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Action != "stopped" || stopped.PID != res.Instance.PID {
		t.Fatalf("unexpected stop result %+v", stopped)
	}
	if control.ProcessAlive(res.Instance.PID) {
		t.Fatal("daemon process still alive after stop")
	}
	if notRunning, err := control.Stop(home, control.StopOptions{}); err != nil || notRunning.Action != "not_running" {
		t.Fatalf("second stop = %+v %v", notRunning, err)
	}
}

func TestStopOnAHomeWhoseConfigIsRefused(t *testing.T) {
	home := t.TempDir()
	res := helperStart(t, home)
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Force: true}) })
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("session_max_cost_usd: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Start(control.StartOptions{Home: home, Binary: os.Args[0]}); err == nil {
		t.Fatal("start accepted a config that cannot be read")
	}
	if inst, ok, err := control.Find(home); err != nil || !ok || inst.PID != res.Instance.PID {
		t.Fatalf("find = %+v %v %v", inst, ok, err)
	}
	if stopped, err := control.Stop(home, control.StopOptions{Timeout: 10 * time.Second}); err != nil || stopped.Action != "stopped" {
		t.Fatalf("stop = %+v %v", stopped, err)
	}
}

func TestDaemonSavesTheConfigOfAnEarlierVersionWithPresentNames(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("agent_computer_use: false\nagent_max_cost_usd: 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Force: true}) })
	helperStart(t, home)
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), "agent_max_cost_usd") || !strings.Contains(string(b), "session_max_cost_usd: 5") {
		t.Fatalf("config = %q, %v", b, err)
	}
}

func TestStartReportsEarlyExit(t *testing.T) {
	home := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, err = control.Start(control.StartOptions{
		Home:    home,
		Binary:  exe,
		Args:    []string{"--bogus-flag"},
		Env:     append(os.Environ(), helperEnv+"=1"),
		Timeout: 10 * time.Second,
	})
	if err == nil {
		t.Fatal("expected a startup failure")
	}
}

func TestStopWillNotSignalUnresponsivePIDWithoutForce(t *testing.T) {
	home := t.TempDir()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	// An unrelated process that happens to hold the PID of a crashed daemon.
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = other.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = other.Process.Kill()
		<-exited
	})
	if err := mgr.WritePID(config.PIDRecord{PID: other.Process.Pid, ListenAddr: "127.0.0.1:1", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Stop(home, control.StopOptions{Timeout: time.Second}); !errors.Is(err, control.ErrUnresponsive) {
		t.Fatalf("expected control.ErrUnresponsive, got %v", err)
	}
	select {
	case <-exited:
		t.Fatal("Stop signalled a process that never answered /health")
	case <-time.After(300 * time.Millisecond):
	}
}

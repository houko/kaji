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

	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

const swapHelperEnv = "SWAP_TEST_HELPER_DAEMON"

func TestMain(m *testing.M) {
	_ = os.Setenv("KAJI_DISABLE_DEFAULT_RELAY", "1")
	if os.Getenv(swapHelperEnv) == "1" && len(os.Args) > 2 && os.Args[1] == "daemon" && os.Args[2] == "run" {
		os.Exit(runSwapHelperDaemon(os.Args[3:]))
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
}

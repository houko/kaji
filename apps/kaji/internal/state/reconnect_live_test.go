//go:build unix && !ios && !android

package state

import (
	"context"
	"flag"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	nsterminal "github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/terminal"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const stateTestHelperEnv = "STATE_RECONNECT_TEST_HELPER"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "_pty-worker" {
		os.Exit(runStateTestPTYWorker(os.Args[2:]))
	}
	if os.Getenv(stateTestHelperEnv) == "1" && len(os.Args) > 2 && os.Args[1] == "daemon" && os.Args[2] == "run" {
		os.Exit(runStateTestHelperDaemon(os.Args[3:]))
	}
	os.Exit(m.Run())
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func runStateTestPTYWorker(args []string) int {
	var opts terminal.WorkerOptions
	var shellArgs stringSliceFlag
	fs := flag.NewFlagSet("_pty-worker", flag.ContinueOnError)
	fs.StringVar(&opts.SocketPath, "socket", "", "")
	fs.StringVar(&opts.MetaPath, "meta", "", "")
	fs.StringVar(&opts.Shell, "shell", "", "")
	fs.Var(&shellArgs, "arg", "")
	fs.StringVar(&opts.Cwd, "cwd", "", "")
	fs.IntVar(&opts.Rows, "rows", 24, "")
	fs.IntVar(&opts.Cols, "cols", 80, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	opts.Args = shellArgs
	if err := terminal.RunWorker(opts); err != nil {
		return 1
	}
	return 0
}

func runStateTestHelperDaemon(args []string) int {
	ver := strings.TrimPrefix(filepath.Base(os.Args[0]), "kaji-")
	if ver == "cli" {
		ver = strings.TrimPrefix(filepath.Base(filepath.Dir(os.Args[0])), "v")
	}
	server.Version = ver
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	home := fs.String("home", "", "")
	listen := fs.String("listen", "127.0.0.1:0", "")
	desktopManaged := fs.Bool("desktop-managed", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	exe, _ := os.Executable()
	intents := make(chan server.LifecycleIntent, 1)
	d, err := server.Start(server.Options{
		HomeDir:        *home,
		ListenAddr:     *listen,
		DesktopManaged: *desktopManaged,
		WorkerBinary:   exe,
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

func makeStateTestCLIs(t *testing.T) (v1, v2 string) {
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
	t.Setenv(stateTestHelperEnv, "1")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("TERM", "xterm-256color")
	return copyBin("kaji-0.1.0.0"), copyBin("kaji-0.2.0.0")
}

func TestLiveReconnectHotSwapKeepsTerminalAndIncrementsConnGen(t *testing.T) {
	testLiveReconnect(t, false)
}

func TestReleasedBackendKeepsTerminalAndSelection(t *testing.T) {
	testLiveReconnect(t, true)
}

func testLiveReconnect(t *testing.T, published bool) {
	v1, v2 := makeStateTestCLIs(t)
	home := t.TempDir()
	t.Setenv("KAJI_CLI_PATH", v1)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
	if published {
		t.Setenv("KAJI_CLI_PATH", "")
		t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "")
	}
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })

	// Pre-start v1 on an ephemeral port so AppState adopts it as ModeManaged.
	start1, err := control.Start(control.StartOptions{
		Home:    home,
		Binary:  v1,
		Args:    []string{"--listen", "127.0.0.1:0", "--desktop-managed"},
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatalf("start v1: %v", err)
	}

	// Drive a dedicated UI goroutine for Scope.Post, just like NSGo's runtime loop.
	posts := make(chan func(), 256)
	doneUI := make(chan struct{})
	go func() {
		defer close(doneUI)
		for fn := range posts {
			fn()
		}
	}()
	runOnUI := func(fn func()) {
		ch := make(chan struct{})
		posts <- func() {
			fn()
			close(ch)
		}
		<-ch
	}

	var cx *core.Scope
	var s *AppState
	runOnUI(func() {
		cx = core.NewRoot(core.RootOptions{Updater: core.UpdaterState{Managed: core.UpdaterSelf, NativePreferences: true, AutomaticChecks: true, AutomaticDownloads: true, Releases: []core.UpdateRelease{{Version: "0.2.0.0"}}}, Post: func(fn func()) {
			select {
			case posts <- fn:
			default:
				go func() { posts <- fn }()
			}
		}})
		tree := core.NewTree(cx, nil)
		tree.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})
		s = NewAppState(cx, BootOptions{
			AutoStartLocal: true,
			LocalHomeDir:   home,
		})
	})
	t.Cleanup(func() {
		runOnUI(func() { cx.Dispose() })
		close(posts)
		<-doneUI
	})

	waitFor := func(desc string, timeout time.Duration, pred func() bool) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			var ok bool
			runOnUI(func() { ok = pred() })
			if ok {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s (status=%q err=%q gen=%d ver=%q mode=%q pid=%d)",
			desc,
			s.ConnStatus.GetUntracked(),
			s.ConnError.GetUntracked(),
			s.ConnGen.GetUntracked(),
			s.ServerInfo.GetUntracked().Version,
			s.Lifecycle.Mode.GetUntracked(),
			s.Lifecycle.PID.GetUntracked(),
		)
	}

	waitFor("initial connect to v1", 15*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && s.ConnGen.GetUntracked() == 1 && s.ServerInfo.GetUntracked().Version == "0.1.0.0"
	})

	// Create a workspace and a live terminal on v1.
	wsDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsDir, "hello.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cl1 := s.Client()
	if cl1 == nil {
		t.Fatal("expected connected client")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	wsResp, err := cl1.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: wsDir})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID := wsResp.Workspace.ID
	waitFor("workspace hydrated", 5*time.Second, func() bool {
		return s.workspaceByID(wsID) != nil
	})
	runOnUI(func() {
		s.SelectWorkspace(wsID)
		s.CreateAndAttachTerminal()
	})

	var termID string
	waitFor("terminal started on v1", 10*time.Second, func() bool {
		terms := s.Terminals.GetUntracked()
		if len(terms) == 0 {
			return false
		}
		termID = terms[0].ID
		return true
	})
	attach := func() (*client.TerminalConn, *nsterminal.Terminal) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conn, err := s.Client().OpenTerminalConn(ctx, termID)
		if err != nil {
			t.Fatalf("attach terminal: %v", err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		shell, err := nsterminal.New(nsterminal.Options{Conn: conn})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = shell.Close() })
		return conn, shell
	}

	// Keep PTY workers alive on the same listen address and let the client reconnect without a manual reconnect call.
	ld := s.localHandle()
	if ld == nil {
		t.Fatal("expected local daemon handle")
	}
	if published {
		conn, shell := attach()
		// The expected marker never appears in the echoed command. Only the original shell can expand the variable after the daemon switches.
		if _, err := io.WriteString(conn, "export KAJI_TEST_SHELL=survived; printf 'before-%s\\n' \"$KAJI_TEST_SHELL\"\r"); err != nil {
			t.Fatal(err)
		}
		waitFor("shell variable set on v1", 10*time.Second, func() bool {
			return strings.Contains(shell.Text(), "before-survived")
		})
		store, err := devrelease.DaemonStore(home)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(store.Root, "downloads", "v0.2.0.0")
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		bin := devrelease.Binary(dir, "kaji-cli")
		if err = os.Rename(v2, bin); err != nil {
			t.Fatal(err)
		}
		digest, err := devrelease.Digest(bin)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(bin)
		if err != nil {
			t.Fatal(err)
		}
		release := &backendrelease.Release{Tag: "v0.2.0.0", Size: info.Size(), SHA256: digest}
		runOnUI(func() {
			s.WatchDaemonUpdate(cx)
			s.Lifecycle.Updates.Current.Set(DaemonUpdate{From: "0.1.0.0", To: "0.2.0.0", Phase: UpdateWaiting, release: release})
		})
		waitFor("released daemon selected", 45*time.Second, func() bool {
			update := s.Lifecycle.Updates.Current.GetUntracked()
			if update.Phase == UpdateFailed || update.Phase == UpdateRolledBack {
				t.Errorf("backend update: %+v", update)
				return true
			}
			return update.Phase == ""
		})
		if version, path, ok := devrelease.SelectedDaemon(home); !ok || version != "0.2.0.0" || path != bin {
			t.Fatalf("selected daemon %q at %q", version, path)
		}
	} else {
		// The notice of an update this daemon has no use for goes away with the reconnect.
		runOnUI(func() {
			s.Lifecycle.Updates.Current.Set(DaemonUpdate{From: "0.1.0.0", To: "0.1.5.0", Phase: UpdateWaiting})
		})
		res, err := ld.ReplaceWith(v2, "0.2.0.0")
		if err != nil {
			t.Fatalf("ReplaceWith v2: %v", err)
		}
		if res.RolledBack || res.Version != "0.2.0.0" {
			t.Fatalf("unexpected ReplaceWith result: %+v", res)
		}
	}

	// Verify the new connection generation, version, PID and workspace refresh, including the surviving terminal.
	waitFor("automatic reconnect to v2 with the terminal", 20*time.Second, func() bool {
		if s.ConnStatus.GetUntracked() != "connected" {
			return false
		}
		if s.ConnGen.GetUntracked() < 2 {
			return false
		}
		if s.ServerInfo.GetUntracked().Version != "0.2.0.0" {
			return false
		}
		if s.Lifecycle.PID.GetUntracked() == start1.Instance.PID || s.Lifecycle.PID.GetUntracked() == 0 {
			return false
		}
		if !slices.ContainsFunc(s.Terminals.GetUntracked(), func(ti protocol.TerminalInfo) bool { return ti.ID == termID }) {
			return false
		}
		return len(s.WorkspaceFiles.GetUntracked()) > 0
	})
	waitFor("no update notice", 5*time.Second, func() bool {
		return s.Lifecycle.Updates.Current.GetUntracked().Phase == ""
	})
	if published {
		conn, shell := attach()
		if _, err := io.WriteString(conn, "printf 'after-%s\\n' \"$KAJI_TEST_SHELL\"\r"); err != nil {
			t.Fatal(err)
		}
		waitFor("shell variable retained on v2", 10*time.Second, func() bool {
			return strings.Contains(shell.Text(), "after-survived")
		})
	}
}

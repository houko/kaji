//go:build unix && !ios && !android

package state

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

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/daemon/control"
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
	return copyBin("kaji-0.1.0"), copyBin("kaji-0.2.0")
}

func TestLiveReconnectHotSwapKeepsTerminalAndIncrementsConnGen(t *testing.T) {
	v1, v2 := makeStateTestCLIs(t)
	home := t.TempDir()
	t.Setenv("KAJI_CLI_PATH", v1)
	t.Setenv("KAJI_DISABLE_LOCAL_UPDATE", "1")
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
		cx = core.NewRoot(core.RootOptions{Post: func(fn func()) {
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
		return s.ConnStatus.GetUntracked() == "connected" && s.ConnGen.GetUntracked() == 1 && s.ServerInfo.GetUntracked().Version == "0.1.0"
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
	var oldLT *LiveTerminal
	waitFor("terminal attached on v1", 10*time.Second, func() bool {
		terms := s.Terminals.GetUntracked()
		if len(terms) == 0 {
			return false
		}
		termID = terms[0].ID
		oldLT = s.LiveTerminal(termID)
		return oldLT != nil && oldLT.Conn != nil && oldLT.Session != nil
	})

	// Hot-swap the daemon v1 -> v2 keeping PTY workers alive on the same listen address.
	// Do NOT manually call reconnectLocalDaemon: verify automatic live reconnect works end-to-end.
	ld := s.localHandle()
	if ld == nil {
		t.Fatal("expected local daemon handle")
	}
	res, err := ld.ReplaceWith(v2, "0.2.0")
	if err != nil {
		t.Fatalf("ReplaceWith v2: %v", err)
	}
	if res.RolledBack || res.Version != "0.2.0" {
		t.Fatalf("unexpected ReplaceWith result: %+v", res)
	}

	// Verify client reconnects automatically, ConnGen increments, new version & PID appear,
	// workspace surface refreshes, and the surviving terminal re-attaches with a fresh LiveTerminal.
	waitFor("automatic reconnect to v2 with re-attached terminal", 20*time.Second, func() bool {
		if s.ConnStatus.GetUntracked() != "connected" {
			return false
		}
		if s.ConnGen.GetUntracked() < 2 {
			return false
		}
		if s.ServerInfo.GetUntracked().Version != "0.2.0" {
			return false
		}
		if s.Lifecycle.PID.GetUntracked() == start1.Instance.PID || s.Lifecycle.PID.GetUntracked() == 0 {
			return false
		}
		newLT := s.LiveTerminal(termID)
		if newLT == nil || newLT == oldLT || newLT.Conn == nil || newLT.Session == nil {
			return false
		}
		return len(s.WorkspaceFiles.GetUntracked()) > 0
	})
}

//go:build unix && !ios && !android

package terminal

import (
	"flag"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPTYWorkerHelperProcess runs the detached PTY worker when spawned by TestDetachedPTYWorkerSurvivesManagerRestart.
func TestPTYWorkerHelperProcess(t *testing.T) {
	if os.Getenv("KAJI_PTY_WORKER_TEST_HELPER") != "1" {
		return
	}
	// Strip Go test flags before "--"
	var rawArgs []string
	for i, a := range os.Args {
		if a == "--" {
			rawArgs = os.Args[i+1:]
			break
		}
	}
	fs := flag.NewFlagSet("pty-worker", flag.ContinueOnError)
	var opts WorkerOptions
	fs.StringVar(&opts.SocketPath, "socket", "", "")
	fs.StringVar(&opts.MetaPath, "meta", "", "")
	fs.StringVar(&opts.Shell, "shell", "/bin/sh", "")
	fs.StringVar(&opts.Cwd, "cwd", "", "")
	fs.IntVar(&opts.Rows, "rows", 24, "")
	fs.IntVar(&opts.Cols, "cols", 80, "")
	_ = fs.Parse(rawArgs)
	if err := RunWorker(opts); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestDetachedPTYWorkerSurvivesManagerRestart(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	stateDir := t.TempDir()
	workDir := t.TempDir()

	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	baseArgs := []string{"-test.run=TestPTYWorkerHelperProcess", "--"}

	// 1. Start Manager 1 with detached PTY worker launcher.
	mgr1 := NewManager(nil)
	mgr1.SetWorkerLauncher(exe, baseArgs, stateDir)

	info, err := mgr1.Create(protocol.CreateTerminalRequest{
		WorkspaceID: "ws-1",
		Title:       "Persistent Shell",
		Cwd:         workDir,
		Rows:        24,
		Cols:        80,
	}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatalf("mgr1.Create: %v", err)
	}

	// Set a shell environment variable inside the live PTY.
	if err := mgr1.WriteInput(info.ID, []byte("export KAJI_SURVIVED=yes_42\necho READY_ONE\n")); err != nil {
		t.Fatalf("WriteInput: %v", err)
	}
	waitForCapture(t, mgr1, info.ID, "READY_ONE", 5*time.Second)
	if err := mgr1.Resize(info.ID, 30, 120); err != nil {
		t.Fatalf("Resize: %v", err)
	}

	// 2. Detach Manager 1 (simulates Daemon restart without killing terminals!).
	mgr1.DetachAll()

	// 3. Start brand-new Manager 2 and restore surviving detached terminals!
	announced := make(chan protocol.TerminalInfo, 1)
	mgr2 := NewManager(func(info protocol.TerminalInfo) {
		select {
		case announced <- info:
		default:
		}
	})
	mgr2.SetWorkerLauncher(exe, baseArgs, stateDir)
	// Without a way to the workers, the terminals stay for a daemon that has one.
	mgr2.SetWorkerLink(func(string) (net.Conn, error) { return nil, workerlink.ErrDown })
	if n := mgr2.RestoreDetached(); n != 0 {
		t.Fatalf("restored %d terminals without a way to them", n)
	}
	mgr2.SetWorkerLink(nil)
	restored := mgr2.RestoreDetached()
	if restored != 1 {
		t.Fatalf("expected 1 restored detached terminal, got %d", restored)
	}
	if got := <-announced; got.Title != "Persistent Shell" || !got.Named {
		t.Fatalf("the restored terminal was announced as %+v, without its given name", got)
	}

	// The restored terminal keeps the size it had, which its emulator needs to take the worker's screen snapshot.
	if got, ok := mgr2.Get(info.ID); !ok || got.Rows != 30 || got.Cols != 120 {
		t.Fatalf("restored size = %dx%d, want 30x120", got.Rows, got.Cols)
	}

	// Verify scrollback snapshot survived AND shell state (KAJI_SURVIVED) survived!
	waitForCapture(t, mgr2, info.ID, "READY_ONE", 3*time.Second)
	if err := mgr2.WriteInput(info.ID, []byte("echo CHECK:$KAJI_SURVIVED\n")); err != nil {
		t.Fatalf("mgr2.WriteInput: %v", err)
	}
	waitForCapture(t, mgr2, info.ID, "CHECK:yes_42", 5*time.Second)

	// 4. Explicit Kill terminates the detached worker cleanly.
	if err := mgr2.Kill(info.ID); err != nil {
		t.Fatalf("mgr2.Kill: %v", err)
	}
}

func waitForCapture(t *testing.T, mgr *Manager, id, substr string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		out, err := mgr.Capture(id)
		if err == nil && strings.Contains(out, substr) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	out, _ := mgr.Capture(id)
	t.Fatalf("timed out waiting for %q in terminal capture; got:\n%s", substr, out)
}

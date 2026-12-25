//go:build unix && !ios && !android

package agentworker_test

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agentworker"
)

// silentWorker leaves a socket that accepts and never answers, and a process recorded as its worker. named puts the socket on the process's command line, as a worker has it. ended closes when the process is gone.
func silentWorker(t *testing.T, named bool) (host *agentworker.Host, meta string, ended chan struct{}) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kaji-silent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	// The second command keeps the shell, and with it the command line, in place of the first.
	args := []string{"-c", "sleep 60; true", "worker"}
	if named {
		args = append(args, "--socket", socket)
	}
	cmd := exec.Command("/bin/sh", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended = make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-ended
	})
	meta = filepath.Join(dir, "a.json")
	b, _ := json.Marshal(obj{"sessionId": "a", "socketPath": socket, "build": "old", "pid": cmd.Process.Pid})
	if err := os.WriteFile(meta, b, 0o600); err != nil {
		t.Fatal(err)
	}
	host, err = agentworker.NewHost(agentworker.HostOptions{Command: []string{"/usr/bin/false"}, Dir: dir, AttachTimeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.Detach)
	return host, meta, ended
}

func TestRestoreEndsAWorkerThatDoesNotAnswer(t *testing.T) {
	host, meta, ended := silentWorker(t, true)
	host.Restore()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker still runs with nobody to stop it")
	}
	if _, err := os.Stat(meta); !os.IsNotExist(err) {
		t.Fatalf("its metadata is still there: %v", err)
	}
	if _, ok := host.LiveTurns("a"); ok {
		t.Fatal("a worker that does not answer was taken up")
	}
}

func TestRestoreLeavesAnotherProcessWithTheSamePIDAlone(t *testing.T) {
	host, meta, ended := silentWorker(t, false)
	host.Restore()
	select {
	case <-ended:
		t.Fatal("a process that is not the worker was ended")
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := os.Stat(meta); !os.IsNotExist(err) {
		t.Fatalf("the metadata of the lost worker is still there: %v", err)
	}
}

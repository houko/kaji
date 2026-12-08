//go:build (darwin || linux) && !js && !ios && !android

package power

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
)

// procAssertion is a sleep assertion held by a helper process (caffeinate, systemd-inhibit) for as long as it runs.
type procAssertion struct {
	cmd      *exec.Cmd
	done     chan struct{}
	released atomic.Bool
	once     sync.Once
}

// startHelper runs name with args in its own process group and reports through lost when it exits on its own.
func startHelper(name string, args []string, lost func(error)) (Assertion, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, fmt.Errorf("%s not found", name)
	}
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = helperSysProcAttr()
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buf: &stderr, max: 512}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	a := &procAssertion{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		close(a.done)
		if a.released.Load() {
			return
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = errors.New(name + ": " + msg)
		} else if err == nil {
			err = errors.New(name + " exited")
		} else {
			err = fmt.Errorf("%s: %w", name, err)
		}
		lost(err)
	}()
	return a, nil
}

// Release kills the helper's process group (systemd-inhibit's sleep child included) and waits for it to exit.
func (a *procAssertion) Release() {
	a.once.Do(func() {
		a.released.Store(true)
		if pgid, err := syscall.Getpgid(a.cmd.Process.Pid); err == nil && pgid == a.cmd.Process.Pid {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		} else {
			_ = a.cmd.Process.Kill()
		}
		<-a.done
	})
}

// limitedWriter keeps the first max bytes a helper writes to stderr, for the error it reports when it exits.
type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		w.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

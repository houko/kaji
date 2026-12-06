//go:build !js && !ios && !android

package sshtunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"sync"
	"time"
)

// DialContext opens one stdio-forwarded `ssh -W` connection to the target's daemon port, for callers that speak HTTP or WebSocket over a net.Conn (the daemon hub's links to SSH hosts).
func DialContext(ctx context.Context, t Target) (net.Conn, error) {
	args, err := t.Args()
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("ssh")
	if err != nil {
		return nil, errors.New("ssh client not found on PATH")
	}
	cmd := exec.Command(bin, args...)
	stderr := &limitedBuffer{}
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// An os.Pipe rather than StdoutPipe: Wait runs concurrently with reads here and must not close the read end under them.
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = pw
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return nil, err
	}
	_ = pw.Close()
	c := &stdioConn{cmd: cmd, w: stdin, r: pr, stderr: stderr, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(c.done)
	}()
	select {
	case <-ctx.Done():
		_ = c.Close()
		return nil, ctx.Err()
	default:
	}
	return c, nil
}

// stdioConn is a net.Conn over an ssh process's stdin and stdout; deadlines are not supported and are ignored.
type stdioConn struct {
	cmd    *exec.Cmd
	w      io.WriteCloser
	r      io.ReadCloser
	stderr *limitedBuffer
	done   chan struct{}
	once   sync.Once
}

func (c *stdioConn) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if err == io.EOF && n == 0 {
		<-c.done
		if code, ok := ClassifySSHFailure(c.stderr.String()); ok {
			return 0, &BootstrapError{Code: code, Detail: lastLine(c.stderr.String())}
		}
	}
	return n, err
}

func (c *stdioConn) Write(p []byte) (int, error) { return c.w.Write(p) }

func (c *stdioConn) Close() error {
	c.once.Do(func() {
		_ = c.w.Close()
		_ = c.r.Close()
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	})
	return nil
}

type sshAddr struct{}

func (sshAddr) Network() string { return "ssh" }
func (sshAddr) String() string  { return "ssh" }

func (c *stdioConn) LocalAddr() net.Addr              { return sshAddr{} }
func (c *stdioConn) RemoteAddr() net.Addr             { return sshAddr{} }
func (c *stdioConn) SetDeadline(time.Time) error      { return nil }
func (c *stdioConn) SetReadDeadline(time.Time) error  { return nil }
func (c *stdioConn) SetWriteDeadline(time.Time) error { return nil }

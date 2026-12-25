//go:build !js && !ios && !android

package sshtunnel

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
)

const (
	stderrLimit    = 8192
	proxyCopyBytes = 128 * 1024
)

var proxyCopyBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, proxyCopyBytes)
		return &b
	},
}

// Proxy is a loopback WebSocket endpoint whose every accepted connection runs its own `ssh -W` process to the remote daemon.
type Proxy struct {
	target Target
	args   []string
	ln     net.Listener
	sshBin string

	mu      sync.Mutex
	failure string
	procs   map[*exec.Cmd]struct{}
	closed  bool
}

// Start opens the loopback listener; ssh runs lazily when a connection arrives, so failures surface as connection errors with FailureDetail explaining them.
func Start(t Target) (*Proxy, error) {
	args, err := t.Args()
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("ssh")
	if err != nil {
		return nil, errors.New("ssh client not found on PATH")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("allocate SSH proxy port: %w", err)
	}
	p := &Proxy{target: t, args: args, ln: ln, sshBin: bin, procs: make(map[*exec.Cmd]struct{})}
	go p.accept()
	return p, nil
}

// URL is the WebSocket endpoint that reaches the remote daemon.
func (p *Proxy) URL() string { return "ws://" + p.ln.Addr().String() + "/ws" }

// FailureDetail returns the last ssh failure (its stderr or exit status), if any.
func (p *Proxy) FailureDetail() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failure
}

// Close stops the listener and every running ssh process.
func (p *Proxy) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	procs := make([]*exec.Cmd, 0, len(p.procs))
	for c := range p.procs {
		procs = append(procs, c)
	}
	p.mu.Unlock()
	_ = p.ln.Close()
	for _, c := range procs {
		if c.Process != nil {
			_ = c.Process.Kill()
		}
	}
}

func (p *Proxy) accept() {
	for {
		conn, err := p.ln.Accept()
		if err != nil {
			return
		}
		go p.serve(conn)
	}
}

type limitedBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *limitedBuffer) Write(d []byte) (int, error) {
	b.mu.Lock()
	if len(d) >= stderrLimit {
		if cap(b.buf) < stderrLimit {
			b.buf = make([]byte, stderrLimit, 2*stderrLimit)
		} else {
			b.buf = b.buf[:stderrLimit]
		}
		copy(b.buf, d[len(d)-stderrLimit:])
		b.mu.Unlock()
		return len(d), nil
	}
	if len(b.buf)+len(d) > 2*stderrLimit {
		keep := stderrLimit - len(d)
		copy(b.buf[:keep], b.buf[len(b.buf)-keep:])
		b.buf = b.buf[:keep]
	} else if cap(b.buf) == 0 {
		b.buf = make([]byte, 0, min(max(len(d)*2, 1024), 2*stderrLimit))
	}
	b.buf = append(b.buf, d...)
	b.mu.Unlock()
	return len(d), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	tail := b.buf
	if len(tail) > stderrLimit {
		tail = tail[len(tail)-stderrLimit:]
	}
	return strings.TrimSpace(string(tail))
}

func copyProxyStream(dst io.Writer, src io.Reader) (int64, error) {
	bp := proxyCopyBufPool.Get().(*[]byte)
	buf := *bp
	var written int64
	for {
		nr, er := src.Read(buf)
		if nr > 0 {
			nw, ew := dst.Write(buf[:nr])
			if nw > 0 {
				written += int64(nw)
			}
			if ew != nil {
				proxyCopyBufPool.Put(bp)
				return written, ew
			}
			if nr != nw {
				proxyCopyBufPool.Put(bp)
				return written, io.ErrShortWrite
			}
		}
		if er != nil {
			proxyCopyBufPool.Put(bp)
			if er == io.EOF {
				return written, nil
			}
			return written, er
		}
	}
}

func (p *Proxy) serve(conn net.Conn) {
	defer conn.Close()
	cmd := exec.Command(p.sshBin, p.args...)
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		p.setFailure(err.Error())
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		p.setFailure(err.Error())
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	if err := cmd.Start(); err != nil {
		p.mu.Unlock()
		p.setFailure(err.Error())
		return
	}
	p.procs[cmd] = struct{}{}
	p.failure = ""
	p.mu.Unlock()

	go func() {
		_, _ = copyProxyStream(stdin, conn)
		_ = stdin.Close()
	}()
	_, _ = copyProxyStream(conn, stdout)
	werr := cmd.Wait()
	p.mu.Lock()
	delete(p.procs, cmd)
	closed := p.closed
	p.mu.Unlock()
	if werr != nil && !closed {
		detail := withoutKnownHostsNotices(stderr.String())
		if detail == "" {
			detail = "ssh exited: " + werr.Error()
		}
		p.setFailure(detail)
	}
}

func (p *Proxy) setFailure(msg string) {
	p.mu.Lock()
	p.failure = msg
	p.mu.Unlock()
}

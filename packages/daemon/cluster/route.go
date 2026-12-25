//go:build !js && !ios && !android

package cluster

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
)

// A daemon has no connection to a worker of its own. It names the worker's socket to the balancer, which connects the two for as long as it sends that daemon work. So a worker never has two daemons, and a daemon that drained cannot hold on to one.
//
// The daemon sends the path and a newline. The balancer answers with a line, one of the answers below and a text, and passes everything on after routeOK.
const (
	routeOK      = "ok"
	routeRefused = "refused" // the daemon gets no work
	routeTimeout = "timeout" // the worker did not answer
	routeFailed  = "failed"  // the worker cannot be reached

	routeDialTimeout  = 2 * time.Second
	routeReplyTimeout = 5 * time.Second
)

var (
	replyOK          = []byte("ok \n")
	replyRefused     = []byte("refused \n")
	replyEmptyFailed = []byte("failed empty socket\n")
	routeOKBytes     = []byte(routeOK)
	routeTimeoutB    = []byte(routeTimeout)
	routeFailedB     = []byte(routeFailed)
	emptySocketB     = []byte("empty socket")
	errEmptySocket   = &workerError{text: "empty socket"}
	errNoWork        = fmt.Errorf("%w: the load balancer sends this daemon no work", workerlink.ErrDown)
	routeCopyPool    = sync.Pool{New: func() any { return new([32 * 1024]byte) }}
)

// WorkerSocket is where the balancer takes the requests of the member with the given base path for connections to workers.
func WorkerSocket(base string) string { return base + ".wrk" }

// workerRoutes are the connections between one member and the workers.
type workerRoutes struct {
	ln net.Listener

	open      atomic.Bool
	connCount atomic.Int32

	mu    sync.Mutex
	conns map[net.Conn]net.Conn // the member's end to the worker's
}

func newWorkerRoutes(base string) (*workerRoutes, error) {
	ln, err := net.Listen("unix", WorkerSocket(base))
	if err != nil {
		return nil, err
	}
	r := &workerRoutes{ln: ln, conns: make(map[net.Conn]net.Conn)}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go r.serve(c)
		}
	}()
	return r, nil
}

// allow lets the member reach workers, or cuts it off from them: when it returns, both ends of its connections are closed.
func (r *workerRoutes) allow(open bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.open.Store(open)
	if !open {
		for c, worker := range r.conns {
			_ = c.Close()
			_ = worker.Close()
		}
	}
}

func (r *workerRoutes) close() {
	_ = r.ln.Close()
	r.allow(false)
}

func (r *workerRoutes) count() int {
	return int(r.connCount.Load())
}

func (r *workerRoutes) allowed() bool {
	return r.open.Load()
}

// add registers a connection, unless the member was cut off meanwhile.
func (r *workerRoutes) add(c, worker net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.open.Load() {
		r.conns[c] = worker
		r.connCount.Store(int32(len(r.conns)))
		return true
	}
	return false
}

func (r *workerRoutes) remove(c net.Conn) {
	r.mu.Lock()
	delete(r.conns, c)
	r.connCount.Store(int32(len(r.conns)))
	r.mu.Unlock()
}

// readRouteLine reads one newline-terminated socket path from c using a stack buffer in the common case.
// The member sends nothing more before the balancer answers, so reading ahead cannot consume worker payload.
func readRouteLine(c net.Conn) (string, error) {
	var stack [256]byte
	n := 0
	for n < len(stack) {
		k, err := c.Read(stack[n:])
		if k > 0 {
			if idx := bytes.IndexByte(stack[n:n+k], '\n'); idx >= 0 {
				end := n + idx
				if end == 0 {
					return "", nil
				}
				return string(stack[:end]), nil
			}
			n += k
		}
		if err != nil {
			return "", err
		}
	}
	buf := make([]byte, n, n*2)
	copy(buf, stack[:n])
	var chunk [256]byte
	for {
		k, err := c.Read(chunk[:])
		if k > 0 {
			if idx := bytes.IndexByte(chunk[:k], '\n'); idx >= 0 {
				buf = append(buf, chunk[:idx]...)
				return string(buf), nil
			}
			buf = append(buf, chunk[:k]...)
		}
		if err != nil {
			return "", err
		}
	}
}

func writeRouteError(c net.Conn, kind, text string) {
	var stack [256]byte
	need := len(kind) + 1 + len(text) + 1
	var buf []byte
	if need <= len(stack) {
		buf = stack[:0]
	} else {
		buf = make([]byte, 0, need)
	}
	buf = append(buf, kind...)
	buf = append(buf, ' ')
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			buf = append(buf, ' ')
		} else {
			buf = append(buf, text[i])
		}
	}
	buf = append(buf, '\n')
	_, _ = c.Write(buf)
}

func (r *workerRoutes) serve(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(routeReplyTimeout))
	path, err := readRouteLine(c)
	if err != nil {
		return
	}
	if !r.allowed() {
		_, _ = c.Write(replyRefused)
		return
	}
	if path == "" {
		_, _ = c.Write(replyEmptyFailed)
		return
	}
	worker, err := net.DialTimeout("unix", path, routeDialTimeout)
	if err != nil {
		kind := routeFailed
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			kind = routeTimeout
		}
		writeRouteError(c, kind, err.Error())
		return
	}
	defer worker.Close()
	if !r.add(c, worker) {
		_, _ = c.Write(replyRefused)
		return
	}
	defer r.remove(c)
	if _, err := c.Write(replyOK); err != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	// Whichever side ends first ends the other one, as on a connection between the two.
	bufToWorker := routeCopyPool.Get().(*[32 * 1024]byte)
	bufToMember := routeCopyPool.Get().(*[32 * 1024]byte)
	defer routeCopyPool.Put(bufToMember)
	go func() {
		defer routeCopyPool.Put(bufToWorker)
		_, _ = io.CopyBuffer(worker, c, bufToWorker[:])
		_ = worker.Close()
		_ = c.Close()
	}()
	_, _ = io.CopyBuffer(c, worker, bufToMember[:])
}

// workerError is a worker the balancer could not connect.
type workerError struct {
	text    string
	timeout bool
}

func (e *workerError) Error() string   { return e.text }
func (e *workerError) Timeout() bool   { return e.timeout }
func (e *workerError) Temporary() bool { return e.timeout }

// prefixConn replays bytes already read past the route reply header before reading from the underlying connection.
type prefixConn struct {
	net.Conn
	rest []byte
}

func (p *prefixConn) Read(b []byte) (int, error) {
	if len(p.rest) > 0 {
		n := copy(b, p.rest)
		p.rest = p.rest[n:]
		return n, nil
	}
	return p.Conn.Read(b)
}

func workerLinkDown(err error) (net.Conn, error) {
	return nil, fmt.Errorf("%w: %v", workerlink.ErrDown, err)
}

// WorkerLink connects the member with the given base path to workers, through its balancer.
func WorkerLink(base string) workerlink.Dialer {
	wrkSock := WorkerSocket(base)
	dialer := net.Dialer{Timeout: routeDialTimeout}
	return func(socket string) (net.Conn, error) {
		c, err := dialer.Dial("unix", wrkSock)
		if err != nil {
			return workerLinkDown(err)
		}
		_ = c.SetDeadline(time.Now().Add(routeReplyTimeout))
		var wbuf [128]byte
		if len(socket)+1 <= len(wbuf) {
			n := copy(wbuf[:], socket)
			wbuf[n] = '\n'
			_, err = c.Write(wbuf[:n+1])
		} else {
			_, err = c.Write(append([]byte(socket), '\n'))
		}
		if err != nil {
			_ = c.Close()
			return workerLinkDown(err)
		}
		// Read reply in one syscall when it fits in stack buffer; any worker bytes coalesced after '\n' are preserved via prefixConn.
		var rbuf [256]byte
		n := 0
		nl := -1
		var overflow []byte
		for {
			if overflow == nil {
				k, rerr := c.Read(rbuf[n:])
				if k > 0 {
					if idx := bytes.IndexByte(rbuf[n:n+k], '\n'); idx >= 0 {
						nl = n + idx
						n += k
						break
					}
					n += k
					if n == len(rbuf) {
						overflow = make([]byte, n, n*2)
						copy(overflow, rbuf[:n])
					}
				}
				if rerr != nil {
					_ = c.Close()
					return workerLinkDown(rerr)
				}
			} else {
				var chunk [256]byte
				k, rerr := c.Read(chunk[:])
				if k > 0 {
					if idx := bytes.IndexByte(chunk[:k], '\n'); idx >= 0 {
						nl = len(overflow) + idx
						overflow = append(overflow, chunk[:k]...)
						break
					}
					overflow = append(overflow, chunk[:k]...)
				}
				if rerr != nil {
					_ = c.Close()
					return workerLinkDown(rerr)
				}
			}
		}
		var lineBytes, extra []byte
		if overflow == nil {
			lineBytes = rbuf[:nl]
			extra = rbuf[nl+1 : n]
		} else {
			lineBytes = overflow[:nl]
			extra = overflow[nl+1:]
		}
		var kindBytes, textBytes []byte
		if sp := bytes.IndexByte(lineBytes, ' '); sp >= 0 {
			kindBytes = lineBytes[:sp]
			textBytes = lineBytes[sp+1:]
		} else {
			kindBytes = lineBytes
		}
		switch {
		case bytes.Equal(kindBytes, routeOKBytes):
			_ = c.SetDeadline(time.Time{})
			if len(extra) > 0 {
				rest := make([]byte, len(extra))
				copy(rest, extra)
				return &prefixConn{Conn: c, rest: rest}, nil
			}
			return c, nil
		case bytes.Equal(kindBytes, routeFailedB):
			_ = c.Close()
			if bytes.Equal(textBytes, emptySocketB) {
				return nil, errEmptySocket
			}
			return nil, &workerError{text: string(textBytes)}
		case bytes.Equal(kindBytes, routeTimeoutB):
			_ = c.Close()
			return nil, &workerError{text: string(textBytes), timeout: true}
		}
		_ = c.Close()
		return nil, errNoWork
	}
}

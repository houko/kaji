//go:build !js && !ios && !android

package cluster

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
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

// WorkerSocket is where the balancer takes the requests of the member with the given base path for connections to workers.
func WorkerSocket(base string) string { return base + ".wrk" }

// workerRoutes are the connections between one member and the workers.
type workerRoutes struct {
	ln net.Listener

	mu    sync.Mutex
	open  bool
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
	r.open = open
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
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.conns)
}

func (r *workerRoutes) allowed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.open
}

// add registers a connection, unless the member was cut off meanwhile.
func (r *workerRoutes) add(c, worker net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.open {
		r.conns[c] = worker
	}
	return r.open
}

func (r *workerRoutes) serve(c net.Conn) {
	defer c.Close()
	answer := func(kind, text string) bool {
		_, err := fmt.Fprintf(c, "%s %s\n", kind, strings.ReplaceAll(text, "\n", " "))
		return err == nil
	}
	_ = c.SetDeadline(time.Now().Add(routeReplyTimeout))
	// The member sends nothing more before the answer, so the reader takes nothing that belongs to the worker.
	path, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return
	}
	if !r.allowed() {
		answer(routeRefused, "")
		return
	}
	worker, err := net.DialTimeout("unix", strings.TrimSuffix(path, "\n"), routeDialTimeout)
	if err != nil {
		kind := routeFailed
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			kind = routeTimeout
		}
		answer(kind, err.Error())
		return
	}
	defer worker.Close()
	if !r.add(c, worker) {
		answer(routeRefused, "")
		return
	}
	defer func() {
		r.mu.Lock()
		delete(r.conns, c)
		r.mu.Unlock()
	}()
	if !answer(routeOK, "") {
		return
	}
	_ = c.SetDeadline(time.Time{})
	// Whichever side ends first ends the other one, as on a connection between the two.
	done := make(chan struct{}, 2)
	pass := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go pass(worker, c)
	go pass(c, worker)
	<-done
}

// workerError is a worker the balancer could not connect.
type workerError struct {
	text    string
	timeout bool
}

func (e *workerError) Error() string   { return e.text }
func (e *workerError) Timeout() bool   { return e.timeout }
func (e *workerError) Temporary() bool { return e.timeout }

// WorkerLink connects the member with the given base path to workers, through its balancer.
func WorkerLink(base string) workerlink.Dialer {
	return func(socket string) (net.Conn, error) {
		down := func(err error) (net.Conn, error) { return nil, fmt.Errorf("%w: %v", workerlink.ErrDown, err) }
		c, err := net.DialTimeout("unix", WorkerSocket(base), routeDialTimeout)
		if err != nil {
			return down(err)
		}
		_ = c.SetDeadline(time.Now().Add(routeReplyTimeout))
		if _, err = fmt.Fprintln(c, socket); err != nil {
			_ = c.Close()
			return down(err)
		}
		// Byte by byte: what follows the line comes from the worker.
		var line []byte
		for b := make([]byte, 1); b[0] != '\n'; line = append(line, b[0]) {
			if _, err = io.ReadFull(c, b); err != nil {
				_ = c.Close()
				return down(err)
			}
		}
		kind, text, _ := strings.Cut(strings.TrimSuffix(string(line), "\n"), " ")
		switch kind {
		case routeOK:
			_ = c.SetDeadline(time.Time{})
			return c, nil
		case routeTimeout, routeFailed:
			_ = c.Close()
			return nil, &workerError{text: text, timeout: kind == routeTimeout}
		}
		_ = c.Close()
		return down(errors.New("the load balancer sends this daemon no work"))
	}
}

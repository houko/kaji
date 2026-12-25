// Package workerlink is how a daemon reaches its worker processes, which run sessions and terminals and outlive it.
package workerlink

import (
	"errors"
	"net"
	"time"
)

const dialTimeout = 2 * time.Second

// ErrDown reports that the way to the workers is gone, which says nothing about the workers: they go on for the next daemon.
var ErrDown = errors.New("the daemon is cut off from its workers")

// Dialer connects to the worker that listens on socket. Behind a load balancer it is the balancer that connects them, for the daemon it sends work to (see cluster.WorkerLink); nil connects directly, for a daemon that runs alone.
type Dialer func(socket string) (net.Conn, error)

func (d Dialer) Dial(socket string) (net.Conn, error) {
	if d == nil {
		return net.DialTimeout("unix", socket, dialTimeout)
	}
	return d(socket)
}

// Down reports whether a connection failed or ended because the way to the workers is gone, rather than the worker.
func (d Dialer) Down() bool {
	if d == nil {
		return false
	}
	c, err := d("")
	if err == nil {
		_ = c.Close()
		return false
	}
	if err == ErrDown {
		return true
	}
	return errors.Is(err, ErrDown)
}

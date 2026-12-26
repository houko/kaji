//go:build !js

package terminal

import (
	"errors"
	"io"
	"os"
	"sync"
)

// maxPendingInput bounds the input that waits for a terminal's program to read it.
const maxPendingInput = 8 << 20

var errInputNotRead = errors.New("the program in the terminal does not read its input")

// queuedInput is a PTY whose writes never wait. A program that reads nothing, such as sleep, leaves the kernel's small input buffer full, and a write that waited there would hold up everything behind it, closing the terminal included.
type queuedInput struct {
	io.ReadWriteCloser

	mu      sync.Mutex
	pending []byte
	writing bool
	err     error
}

func queueInput(rw io.ReadWriteCloser) *queuedInput { return &queuedInput{ReadWriteCloser: rw} }

func (q *queuedInput) Write(p []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.err != nil {
		return 0, q.err
	}
	if len(q.pending) > 0 && len(q.pending)+len(p) > maxPendingInput {
		return 0, errInputNotRead
	}
	q.pending = append(q.pending, p...)
	if !q.writing && len(q.pending) > 0 {
		q.writing = true
		go q.flush()
	}
	return len(p), nil
}

// flush writes what is pending, in order, and ends once nothing is.
func (q *queuedInput) flush() {
	for {
		q.mu.Lock()
		data := q.pending
		q.pending = nil
		if len(data) == 0 || q.err != nil {
			q.writing = false
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
		if _, err := q.ReadWriteCloser.Write(data); err != nil {
			q.mu.Lock()
			q.err = err
			q.mu.Unlock()
		}
	}
}

func (q *queuedInput) Close() error {
	q.mu.Lock()
	if q.err == nil {
		q.err = os.ErrClosed
	}
	q.mu.Unlock()
	return q.ReadWriteCloser.Close()
}

//go:build !js

// Package remotevideo has a worker process serve remote desktop video sessions: they call the system's encoders and FFmpeg, whose crash must not take the daemon's sessions down. The two talk over the worker's stdin and stdout, which carry one smux stream per session and, as the first one, a stream of what the sessions ended with.
package remotevideo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/xtaci/smux"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// These are variables for the tests.
var (
	// stopWait is how long a session gets to let go of held keys, and a worker to end, before it is given up.
	stopWait = 2 * time.Second
	// restartAfter is how long a worker must have run for its end to pass as an accident that a new one makes up for: one that ends sooner would do so again.
	restartAfter = 10 * time.Second
	// linger is how long a worker without a session waits for the next one, as of a client that connects again.
	linger = 15 * time.Second
)

// ended is what a session ended with.
type ended struct {
	Session uint32 `json:"session"`
	Reason  string `json:"reason,omitempty"`
}

func muxConfig() *smux.Config {
	c := smux.DefaultConfig()
	// In version 2 each session has a window of its own, so that a slow client holds up nobody else. It is small, since what waits in it is late.
	c.Version = 2
	c.MaxStreamBuffer = 128 << 10
	c.KeepAliveDisabled = true // the end of a process closes its pipes
	return c
}

// Serve is the worker's side: it runs session for each stream that comes over conn, all at once, until conn closes. Those still running have their context ended and are waited for.
func Serve(conn io.ReadWriteCloser, session func(context.Context, io.ReadWriteCloser) error) error {
	mux, err := smux.Server(conn, muxConfig())
	if err != nil {
		return err
	}
	defer mux.Close()
	results, err := mux.AcceptStream()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	var (
		running sync.WaitGroup
		mu      sync.Mutex
	)
	defer running.Wait()
	defer cancel()
	for {
		st, err := mux.AcceptStream()
		if err != nil {
			return nil // the daemon has no more use for this process
		}
		running.Go(func() {
			end := ended{Session: st.ID()}
			if err := session(ctx, st); err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
				end.Reason = err.Error()
			}
			mu.Lock()
			_ = json.NewEncoder(results).Encode(end)
			mu.Unlock()
			_ = st.Close()
		})
	}
}

// Host is the daemon's side, which starts workers as sessions need them.
type Host struct {
	// Command makes the worker's command, which ends when ctx does.
	Command func(ctx context.Context) *exec.Cmd
	// Share has one worker serve all sessions, as macOS needs: while two processes of one program live, the older one may get no picture from a capture it starts.
	Share bool

	mu     sync.Mutex
	shared *worker
	closed bool
}

// Serve carries stream to a session in a worker until either end closes or ctx ends, and returns why the session failed.
func (h *Host) Serve(ctx context.Context, stream io.ReadWriteCloser) error {
	w, st, result, err := h.open()
	if err != nil {
		_ = stream.Close()
		return err
	}
	over := make(chan struct{}, 2)
	copying := func(to io.Writer, from io.Reader) {
		_, _ = io.Copy(to, from)
		over <- struct{}{}
	}
	go copying(st, stream)
	go copying(stream, st)
	select {
	case <-over:
	case <-ctx.Done():
	}
	// The session ends, releasing held keys, once its stream closes.
	_ = st.Close()
	_ = stream.Close()
	reason, answered := "", true
	select {
	case reason = <-result:
	case <-w.done:
		select {
		case reason = <-result:
		default:
			err = w.lost()
		}
	case <-time.After(stopWait):
		answered = false
		log.Printf("remote desktop video: a session does not end")
	}
	h.leave(w, st.ID(), answered && reason == "" && err == nil)
	switch {
	case ctx.Err() != nil:
		return nil
	case reason != "":
		return errors.New(reason)
	}
	return err
}

// Close ends the shared worker, and its sessions with it.
func (h *Host) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.shared != nil {
		h.shared.cancel()
		h.shared = nil
	}
}

// open starts a session in the shared worker, or in a new one.
func (h *Host) open() (*worker, *smux.Stream, <-chan string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, nil, nil, errors.New("the daemon is stopping")
	}
	if w := h.shared; w != nil {
		if st, result, err := w.open(); err == nil {
			return w, st, result, nil
		}
		h.shared = nil // it is ending
	}
	w, err := startWorker(h.Command)
	if err != nil {
		return nil, nil, nil, err
	}
	st, result, err := w.open()
	if err != nil {
		w.cancel()
		return nil, nil, nil, err
	}
	if h.Share {
		h.shared = w
	}
	return w, st, result, nil
}

// leave ends w once it has no session left: at once unless it may serve another, as after one that ended well. A session that failed may need a new process, as one does that was given the permission to capture the screen meanwhile.
func (h *Host) leave(w *worker, id uint32, well bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w.forget(id)
	if !well {
		w.spent = true
	}
	switch {
	case h.shared != w:
		if w.sessions() == 0 {
			w.cancel()
		}
	case w.spent:
		h.shared = nil // the next session gets a new one
		if w.sessions() == 0 {
			w.cancel()
		}
	case w.sessions() == 0:
		served := w.served
		time.AfterFunc(linger, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.shared == w && w.served == served {
				h.shared = nil
				w.cancel()
			}
		})
	}
}

// worker is one process.
type worker struct {
	mux     *smux.Session
	started time.Time
	cancel  context.CancelFunc
	done    chan struct{} // closed once the process ended, with err and stderr
	err     error
	stderr  tail

	// served counts the sessions it was given, and spent says that it gets no more. Host.mu guards both.
	served int
	spent  bool

	mu      sync.Mutex
	results map[uint32]chan string
}

func startWorker(command func(context.Context) *exec.Cmd) (*worker, error) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &worker{started: time.Now(), cancel: cancel, done: make(chan struct{}), results: map[uint32]chan string{}}
	cmd := command(ctx)
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	cmd.Stderr = &w.stderr
	// The worker ends its sessions and itself once its input closes.
	cmd.Cancel = in.Close
	cmd.WaitDelay = stopWait
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	pipes := &pipes{in: in, out: out, eof: make(chan struct{})}
	mux, err := smux.Client(pipes, muxConfig())
	if err != nil {
		cancel()
		_ = cmd.Wait()
		return nil, err
	}
	w.mux = mux
	go func() {
		// Reading must end before Wait, which closes the pipe.
		select {
		case <-pipes.eof:
		case <-ctx.Done():
			select {
			case <-pipes.eof:
			case <-time.After(stopWait):
			}
		}
		cancel()
		w.err = cmd.Wait()
		close(w.done)
		_ = mux.Close()
	}()
	results, err := mux.OpenStream()
	if err != nil {
		cancel()
		return nil, err
	}
	go w.readResults(results)
	return w, nil
}

func (w *worker) open() (*smux.Stream, <-chan string, error) {
	st, err := w.mux.OpenStream()
	if err != nil {
		return nil, nil, err
	}
	result := make(chan string, 1)
	w.mu.Lock()
	w.results[st.ID()] = result
	w.mu.Unlock()
	w.served++
	return st, result, nil
}

func (w *worker) forget(id uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.results, id)
}

func (w *worker) sessions() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.results)
}

func (w *worker) readResults(r io.Reader) {
	dec := json.NewDecoder(r)
	for {
		var end ended
		if dec.Decode(&end) != nil {
			return
		}
		w.mu.Lock()
		if c := w.results[end.Session]; c != nil {
			select {
			case c <- end.Reason:
			default:
			}
		}
		w.mu.Unlock()
	}
}

// lost says why the process is gone with sessions in it.
func (w *worker) lost() error {
	why := w.stderr.last()
	if why == "" {
		why = fmt.Sprint(w.err)
	}
	if time.Since(w.started) < restartAfter {
		return errors.New(why)
	}
	log.Printf("remote desktop video: the process ended with its sessions: %s", why)
	return errors.New(protocol.RemoteDesktopRestarts)
}

// pipes is a worker's stdin and stdout as one connection. It closes eof once there is no more to read.
type pipes struct {
	in   io.WriteCloser
	out  io.Reader
	once sync.Once
	eof  chan struct{}
}

func (p *pipes) Read(b []byte) (int, error) {
	n, err := p.out.Read(b)
	if err != nil {
		p.once.Do(func() { close(p.eof) })
	}
	return n, err
}

func (p *pipes) Write(b []byte) (int, error) { return p.in.Write(b) }
func (p *pipes) Close() error                { return p.in.Close() }

// tail keeps the end of a worker's error output.
type tail struct{ buf []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - 4096; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(p), nil
}

// last is the last line written.
func (t *tail) last() string {
	s := strings.TrimSpace(string(t.buf))
	return strings.TrimSpace(s[strings.LastIndexByte(s, '\n')+1:])
}

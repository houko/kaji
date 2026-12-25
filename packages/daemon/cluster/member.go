//go:build !js && !ios && !android

// Package cluster runs the daemons of one home behind a balancer, so a newer daemon can take over from an older one without interrupting sessions, terminals or scripts.
//
// Versions roll in one after the other, as in a Kubernetes rolling update: the new daemon starts beside the old one, proves that it is ready, gets all new connections once the old one has let go of the home, and the old one drains and is removed.
//
// The Balancer is a small process that everything else talks to: it holds the daemon's public address, and the daemons (its members) reach workers and each other's scripts only through it. It alone decides which member gets what. Exactly one member is active, the newest healthy one. It owns the home's database, and the balancer passes every connection of a client on to it and connects it with the workers, the processes in which session turns and terminals run and which outlive any daemon. A script ends with the member that started it, so that member drains: it gets no work, the active one shows its scripts, and it leaves the cluster when the last one ends.
//
// The balancer keeps running while its members change, so members of later versions must keep understanding it: the hidden --cluster-* flags of `kaji daemon run`, the sockets and the requests in this file and in route.go only ever grow.
package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	proxyproto "github.com/pires/go-proxyproto"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/scripts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Member states.
const (
	StateStandby  = protocol.ClusterStandby
	StateActive   = protocol.ClusterActive
	StateDraining = protocol.ClusterDraining
)

// ExitRestart is the exit code of a member that asks the balancer to start it again.
const ExitRestart = 75

const (
	// settleWait is how long a member holds new work while it looks whether it can hand over. A busy member goes on at once and is asked again later.
	settleWait = 2 * time.Second
	drainPoll  = 200 * time.Millisecond
	// lastWords is how long a drained member waits for its successor to read how its last script ended.
	lastWords = 15 * time.Second
)

// Requests on a control socket. Only processes of the same user reach it: its directory is private, and connections from the network arrive on the member's public socket.
const (
	pathStatus   = "/status"
	pathReady    = "/ready"
	pathActivate = "/activate"
	pathDrain    = "/drain"
	pathScripts  = "/scripts" // of a member; the balancer answers with those of all draining members
	pathEnd      = "/end"     // a member ends its scripts
	pathAction   = "/action"  // balancer
	pathReplace  = "/replace" // balancer
	pathLeaving  = "/leaving" // balancer
)

// PublicSocket is where the member with the given base path takes the connections the balancer passes on, and ControlSocket where it takes requests of the balancer.
func PublicSocket(base string) string  { return base + ".sock" }
func ControlSocket(base string) string { return base + ".ctl" }

// BusyError says what keeps a daemon from handing over.
type BusyError struct{ Reasons []string }

func (e *BusyError) Error() string { return "busy: " + strings.Join(e.Reasons, ", ") }

// Daemon is the part of server.Daemon a member needs.
type Daemon interface {
	Drain(wait time.Duration) protocol.DaemonPrepareRestartResponse
	OwnScripts() []scripts.Snapshot
	StopScripts()
	Close()
}

// MemberOptions configures a Member.
type MemberOptions struct {
	// Base is the path of the member's sockets without their extension.
	Base    string
	Version string
	// Ready checks on standby, while the previous daemon still works, whether this one could take over the home.
	Ready func() error
	// Start starts the daemon on ln, once the previous one has let go of the home.
	Start func(ln net.Listener) (Daemon, error)
}

// Member is a daemon process behind a balancer. It stands by until the balancer activates it.
type Member struct {
	opts MemberOptions

	mu     sync.Mutex
	state  string
	daemon Daemon
	// told is set once another daemon read that no script runs any more.
	told    bool
	drained chan struct{}
}

func NewMember(opts MemberOptions) *Member {
	return &Member{opts: opts, state: StateStandby, drained: make(chan struct{})}
}

type memberStatus struct {
	State   string `json:"state"`
	Version string `json:"version"`
	Scripts int    `json:"scripts"`
}

// Run answers the balancer until ctx ends or the member has drained. Either way nothing of the daemon runs any more when it returns.
func (m *Member) Run(ctx context.Context) error {
	ln, err := net.Listen("unix", ControlSocket(m.opts.Base))
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+pathStatus, func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		st := memberStatus{State: m.state, Version: m.opts.Version}
		m.mu.Unlock()
		st.Scripts = running(m.scripts())
		reply(w, st, nil)
	})
	mux.HandleFunc("POST "+pathReady, func(w http.ResponseWriter, _ *http.Request) {
		var err error
		if m.opts.Ready != nil {
			err = m.opts.Ready()
		}
		reply(w, struct{}{}, err)
	})
	mux.HandleFunc("POST "+pathActivate, func(w http.ResponseWriter, _ *http.Request) { reply(w, struct{}{}, m.activate()) })
	mux.HandleFunc("POST "+pathDrain, func(w http.ResponseWriter, _ *http.Request) { reply(w, struct{}{}, m.drain()) })
	mux.HandleFunc("POST "+pathEnd, func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		d, state := m.daemon, m.state
		m.mu.Unlock()
		if state != StateDraining {
			reply(w, nil, fmt.Errorf("the daemon is %s", state))
			return
		}
		d.StopScripts()
		reply(w, struct{}{}, nil)
	})
	mux.HandleFunc("GET "+pathScripts, func(w http.ResponseWriter, _ *http.Request) {
		list := m.scripts()
		reply(w, list, nil)
		if running(list) == 0 {
			m.mu.Lock()
			m.told = true
			m.mu.Unlock()
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		// The answer to a drain request may still be on its way.
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	select {
	case <-ctx.Done():
	case <-m.drained:
		m.linger(ctx)
	}
	m.mu.Lock()
	d := m.daemon
	m.mu.Unlock()
	if d != nil {
		d.Close()
		d.StopScripts()
	}
	return nil
}

func (m *Member) activate() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != StateStandby {
		return fmt.Errorf("the daemon is %s", m.state)
	}
	ln, err := net.Listen("unix", PublicSocket(m.opts.Base))
	if err != nil {
		return err
	}
	// The balancer names the client in a PROXY header, which the listener requires. Without it every client would look like a local one.
	d, err := m.opts.Start(&proxyproto.Listener{Listener: ln, ReadHeaderTimeout: 10 * time.Second})
	if err != nil {
		_ = ln.Close()
		return err
	}
	m.daemon, m.state = d, StateActive
	return nil
}

func (m *Member) drain() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != StateActive {
		return fmt.Errorf("the daemon is %s", m.state)
	}
	resp := m.daemon.Drain(settleWait)
	if !resp.Ready {
		return &BusyError{Reasons: resp.Busy.Reasons}
	}
	m.state = StateDraining
	close(m.drained)
	return nil
}

func (m *Member) scripts() []scripts.Snapshot {
	m.mu.Lock()
	d := m.daemon
	m.mu.Unlock()
	if d == nil {
		return []scripts.Snapshot{}
	}
	return d.OwnScripts()
}

func running(list []scripts.Snapshot) int {
	n := 0
	for _, s := range list {
		if s.Status.Running {
			n++
		}
	}
	return n
}

// linger keeps a drained member until its last script ended and its successor knows how.
func (m *Member) linger(ctx context.Context) {
	if running(m.scripts()) == 0 {
		return
	}
	tick := time.NewTicker(drainPoll)
	defer tick.Stop()
	var ended time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if running(m.scripts()) > 0 {
			continue
		}
		if ended.IsZero() {
			ended = time.Now()
		}
		m.mu.Lock()
		told := m.told
		m.mu.Unlock()
		if told || time.Since(ended) > lastWords {
			return
		}
	}
}

var emptyJSONReply = []byte("{}\n")

type errorReply struct {
	Error string `json:"error"`
}

type pooledJSONEncoder struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var replyEncoderPool = sync.Pool{
	New: func() any {
		p := &pooledJSONEncoder{}
		p.buf.Grow(512)
		p.enc = json.NewEncoder(&p.buf)
		return p
	},
}

var clientBufPool = sync.Pool{
	New: func() any {
		b := new(bytes.Buffer)
		b.Grow(512)
		return b
	},
}

// reply writes a control response: busy daemons answer 409 with their reasons, other errors 500 with their text.
func reply(w http.ResponseWriter, value any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err == nil {
		if _, ok := value.(struct{}); ok {
			_, _ = w.Write(emptyJSONReply)
			return
		}
		p := replyEncoderPool.Get().(*pooledJSONEncoder)
		p.buf.Reset()
		if p.enc.Encode(value) == nil {
			_, _ = w.Write(p.buf.Bytes())
		}
		if p.buf.Cap() <= 64*1024 {
			replyEncoderPool.Put(p)
		}
		return
	}
	var busy *BusyError
	if errors.As(err, &busy) {
		w.WriteHeader(http.StatusConflict)
		value = busy
	} else {
		w.WriteHeader(http.StatusInternalServerError)
		value = errorReply{Error: err.Error()}
	}
	p := replyEncoderPool.Get().(*pooledJSONEncoder)
	p.buf.Reset()
	if p.enc.Encode(value) == nil {
		_, _ = w.Write(p.buf.Bytes())
	}
	if p.buf.Cap() <= 64*1024 {
		replyEncoderPool.Put(p)
	}
}

// Client sends requests to a control socket.
type Client struct{ http *http.Client }

func NewClient(socket string) *Client {
	var d net.Dialer
	return &Client{&http.Client{Transport: &http.Transport{
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "unix", socket)
		},
	}}}
}

func (c *Client) do(ctx context.Context, timeout time.Duration, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var reqBody io.Reader
	if in != nil {
		body, err := json.Marshal(in)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "", reqBody)
	if err != nil {
		return err
	}
	// Pre-constructed URL avoids url.Parse and IDNA host normalization on every control request.
	req.URL = &url.URL{Scheme: "http", Host: "127.0.0.1", Path: path}
	req.Host = "127.0.0.1"
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	buf := clientBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer func() {
		if buf.Cap() <= 64*1024 {
			clientBufPool.Put(buf)
		}
	}()
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return err
	}
	data := buf.Bytes()
	if resp.StatusCode == http.StatusOK {
		if out == nil {
			return nil
		}
		return json.Unmarshal(data, out)
	}
	if resp.StatusCode == http.StatusConflict {
		busy := &BusyError{}
		if err := json.Unmarshal(data, busy); err != nil {
			return err
		}
		return busy
	}
	var failed struct{ Error string }
	if json.Unmarshal(data, &failed) == nil && failed.Error != "" {
		return errors.New(failed.Error)
	}
	return fmt.Errorf("%s: %s", path, resp.Status)
}

// Scripts asks the balancer for the scripts of the draining members, which the active one adopts (see scripts.Source).
func (c *Client) Scripts(ctx context.Context) ([]scripts.Snapshot, error) {
	var list []scripts.Snapshot
	err := c.do(ctx, 5*time.Second, http.MethodGet, pathScripts, nil, &list)
	return list, err
}

type replaceRequest struct {
	Action string                  `json:"action"`
	Target devrelease.DaemonTarget `json:"target"`
}

// Replace offers the balancer a target to take over from the active member, for one of the protocol.Cluster* actions. It returns a *BusyError while that runs work the change would cut short. When the change succeeds the calling daemon has already closed.
func (c *Client) Replace(ctx context.Context, action string, target devrelease.DaemonTarget) error {
	return c.do(ctx, 5*time.Minute, http.MethodPost, pathReplace, replaceRequest{action, target}, nil)
}

// Act asks the balancer for a drain or a rollback (see Balancer.Act).
func (c *Client) Act(ctx context.Context, req protocol.ClusterActionRequest) error {
	return c.do(ctx, endTimeout+5*time.Second, http.MethodPost, pathAction, req, nil)
}

// Leaving tells the balancer that the whole daemon stops, so it frees the address before the caller exits.
func (c *Client) Leaving(ctx context.Context) error {
	return c.do(ctx, 3*time.Second, http.MethodPost, pathLeaving, nil, nil)
}

// Status asks the balancer for its members.
func (c *Client) Status(ctx context.Context) (protocol.ClusterStatus, error) {
	var st protocol.ClusterStatus
	err := c.do(ctx, 3*time.Second, http.MethodGet, pathStatus, nil, &st)
	return st, err
}

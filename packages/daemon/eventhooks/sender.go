//go:build !js

// Package eventhooks delivers the daemon's events to the webhook of its config.
package eventhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v5"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// queueSize bounds the events that wait for a slow or unreachable receiver; further ones are dropped.
	queueSize      = 1024
	attemptTimeout = 10 * time.Second
	// maxTries is for a receiver that answers with an error. One that does not answer is tried until the event is maxAge old.
	maxTries = 5
	maxAge   = 24 * time.Hour
	// maxRetryDelay is also about how long the events wait after an unreachable receiver is back.
	maxRetryDelay = 15 * time.Second
)

// errClosing ends the attempts of an event that the next run of the daemon delivers.
var errClosing = errors.New("the daemon is stopping")

type cachedUnixSec struct {
	sec int64
	str string
}

// Sender posts events one at a time, in the order they were emitted. An event that fails is retried before the next one is sent. What is not delivered when the daemon stops waits in a file for its next start.
type Sender struct {
	serverID   string
	config     func() protocol.EventWebhookConfig
	log        *slog.Logger
	client     *http.Client
	retryDelay time.Duration
	size       int
	// file keeps the waiting events; empty keeps them in memory only.
	file string

	mu     sync.Mutex
	seq    int64
	closed bool
	// queue holds the waiting events, and first the one being sent when sending is set.
	queue   []protocol.HookEvent
	sending bool
	// onDisk says that file has events, so it has to follow the queue.
	onDisk      bool
	deliveredAt time.Time
	lastError   string
	// wake tells run of a new event, and closing that Close was called.
	wake    chan struct{}
	closing chan struct{}

	reqTmpl atomic.Pointer[cachedReqTemplate]
	lastSec atomic.Pointer[cachedUnixSec]

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
}

type cachedReqTemplate struct {
	rawURL string
	req    *http.Request
}

type bytesReadCloser struct {
	bytes.Reader
}

func (*bytesReadCloser) Close() error { return nil }

var (
	hdrContentTypeJSON     = []string{"application/json"}
	hdrUserAgentKaji       = []string{"Kaji"}
	genericTimestampHeader = schedule.WebhookTimestampHeader(protocol.WebhookPresetGenericHMAC)
	postScratchPool        = sync.Pool{
		New: func() any {
			return &postScratch{
				hdr: make(http.Header, 6),
			}
		},
	}
)

type postScratch struct {
	req  http.Request
	body bytesReadCloser
	hdr  http.Header
	vals [4]string
}

type delivery struct {
	id, eventType string
	body          []byte
	// at is when the event happened; an unreachable receiver is tried until it is too long ago.
	at time.Time
}

// New starts a sender, which first sends what file has from the last run. read is called for every event, so a changed config applies at once.
func New(serverID, file string, read func() protocol.EventWebhookConfig, log *slog.Logger) *Sender {
	return newSender(serverID, file, read, log, queueSize, time.Second)
}

func newSender(serverID, file string, read func() protocol.EventWebhookConfig, log *slog.Logger, size int, retryDelay time.Duration) *Sender {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Sender{
		serverID: serverID, file: file, config: read, log: log, size: size, retryDelay: retryDelay,
		// A redirect would turn the POST into a GET without the event, so it counts as a failure.
		client: &http.Client{Timeout: attemptTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		wake:   make(chan struct{}, 1), closing: make(chan struct{}), ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
	s.load()
	go s.run()
	return s
}

// load takes up the events that the last run did not deliver. They keep their IDs, and are numbered as the first ones of this run.
func (s *Sender) load() {
	if s.file == "" {
		return
	}
	b, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err == nil {
		err = json.Unmarshal(b, &s.queue)
	}
	if err != nil {
		s.log.Warn("event webhook: read the waiting events", "error", err)
		s.queue = nil
	}
	for i := range s.queue {
		s.seq++
		s.queue[i].Sequence = s.seq
	}
	s.onDisk = true
}

// saveLocked writes the waiting events down, or removes the file when there are none.
func (s *Sender) saveLocked() {
	if s.file == "" {
		return
	}
	var err error
	if len(s.queue) == 0 {
		if err = os.Remove(s.file); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	} else {
		var b []byte
		if b, err = json.Marshal(s.queue); err == nil {
			err = config.WriteFileAtomic(s.file, b, 0o600)
		}
	}
	if err != nil {
		s.log.Warn("event webhook: save the waiting events", "error", err)
		return
	}
	s.onDisk = len(s.queue) > 0
}

// Wants reports whether an event of this type would be sent, for callers whose events take work to build.
func (s *Sender) Wants(eventType string) bool { return s.config().Wants(eventType) }

// Sequence is the number of the last event that was queued.
func (s *Sender) Sequence() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// Emit queues ev and numbers it. It fills in the ID, the time and the server unless ev has them, as an event of another daemon does. It never blocks.
func (s *Sender) Emit(ev protocol.HookEvent) {
	if !s.Wants(ev.Type) {
		return
	}
	if ev.ID == "" {
		ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	}
	if ev.ServerID == "" {
		ev.ServerID = s.serverID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.seq++
	ev.Sequence = s.seq
	ev.Summary = ev.Describe()
	waiting := len(s.queue)
	if s.sending {
		waiting--
	}
	if waiting >= s.size {
		s.log.Warn("event webhook: event dropped, too many are waiting", "event", ev.Type, "id", ev.ID)
		return
	}
	s.queue = append(s.queue, ev)
	if s.onDisk {
		s.saveLocked()
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Delivery tells how the deliveries go.
func (s *Sender) Delivery() protocol.WebhookDelivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := protocol.WebhookDelivery{Waiting: len(s.queue), Error: s.lastError}
	if !s.deliveredAt.IsZero() {
		at := s.deliveredAt.UTC()
		out.DeliveredAt = &at
	}
	return out
}

// Test posts ev at once and once, past the waiting events and whether or not its type is one to send. It returns the event as sent and the HTTP status of the answer, 0 without one.
func (s *Sender) Test(ctx context.Context, ev protocol.HookEvent) (protocol.HookEvent, int, error) {
	ev.ID, ev.Time, ev.Test = uuid.NewString(), time.Now().UTC(), true
	if ev.ServerID == "" {
		ev.ServerID = s.serverID
	}
	ev.Summary = ev.Describe()
	body, err := json.Marshal(ev)
	if err != nil {
		return ev, 0, err
	}
	code, err := s.send(ctx, s.config(), delivery{id: ev.ID, eventType: ev.Type, body: body})
	if perm, ok := errors.AsType[*backoff.PermanentError](err); ok {
		err = perm.Err
	}
	return ev, code, err
}

// Close takes no more events and gives the queued ones grace to go out. The rest is kept for the next start.
func (s *Sender) Close(grace time.Duration) {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.closing)
	}
	s.mu.Unlock()
	t := time.AfterFunc(grace, s.cancel)
	<-s.done
	t.Stop()
	s.cancel()
}

// next waits for the first waiting event. It returns false once the sender is closed and nothing is left to try.
func (s *Sender) next() (protocol.HookEvent, bool) {
	for {
		s.mu.Lock()
		if len(s.queue) > 0 {
			ev := s.queue[0]
			s.sending = true
			s.mu.Unlock()
			return ev, s.ctx.Err() == nil
		}
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return protocol.HookEvent{}, false
		}
		select {
		case <-s.wake:
		case <-s.closing:
		}
	}
}

func (s *Sender) run() {
	defer close(s.done)
	defer s.keep()
	for {
		ev, ok := s.next()
		if !ok {
			return
		}
		body, err := json.Marshal(ev)
		if err == nil {
			err = s.deliver(delivery{id: ev.ID, eventType: ev.Type, body: body, at: ev.Time})
		}
		if err != nil && (errors.Is(err, errClosing) || s.ctx.Err() != nil) {
			return
		}
		if err != nil {
			s.log.Warn("event webhook: event not delivered", "event", ev.Type, "id", ev.ID, "error", err)
		}
		s.mu.Lock()
		s.queue[0] = protocol.HookEvent{}
		s.queue, s.sending = s.queue[1:], false
		if s.onDisk {
			s.saveLocked()
		}
		s.mu.Unlock()
	}
}

// keep saves what is left when the sender ends.
func (s *Sender) keep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) == 0 {
		return
	}
	s.saveLocked()
	if !s.onDisk {
		s.log.Warn("event webhook: events not delivered", "events", len(s.queue), "error", s.lastError)
	}
}

// deliver sends d until the receiver takes it, refuses it, answered maxTries times with an error or was out of reach for maxAge.
func (s *Sender) deliver(d delivery) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	var wait *backoff.ExponentialBackOff
	for answers := 0; ; {
		code, err := s.post(d)
		s.note(code, err)
		if err == nil {
			return nil
		}
		if perm, ok := errors.AsType[*backoff.PermanentError](err); ok {
			return perm.Err
		}
		if code != 0 {
			answers++
		}
		if answers >= maxTries || code == 0 && time.Since(d.at) > maxAge {
			return err
		}
		if wait == nil {
			// Most deliveries succeed at the first attempt and need none of this.
			wait = backoff.NewExponentialBackOff()
			wait.InitialInterval, wait.MaxInterval = s.retryDelay, maxRetryDelay
			s.mu.Lock()
			s.saveLocked()
			s.mu.Unlock()
			s.log.Info("event webhook: a delivery failed and is tried again", "event", d.eventType, "id", d.id, "error", err)
		}
		// A stopping daemon has no time for a receiver that is away. The next start tries again.
		closing := s.closing
		if code != 0 {
			closing = nil
		}
		t := time.NewTimer(wait.NextBackOff())
		select {
		case <-s.ctx.Done():
			t.Stop()
			return s.ctx.Err()
		case <-closing:
			t.Stop()
			return errClosing
		case <-t.C:
		}
	}
}

// note remembers how the last attempt went.
func (s *Sender) note(code int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil && s.ctx.Err() == nil:
		s.lastError = err.Error()
	case err == nil && code != 0:
		s.deliveredAt, s.lastError = time.Now(), ""
	}
}

func (s *Sender) requestTemplate(rawURL string) (*http.Request, error) {
	if tmpl := s.reqTmpl.Load(); tmpl != nil && tmpl.rawURL == rawURL {
		return tmpl.req, nil
	}
	req, err := http.NewRequest(http.MethodPost, rawURL, nil)
	if err != nil {
		return nil, err
	}
	s.reqTmpl.Store(&cachedReqTemplate{rawURL: rawURL, req: req})
	return req, nil
}

// post makes one attempt, unless the event was switched off while it waited.
func (s *Sender) post(d delivery) (int, error) {
	cfg := s.config()
	if !cfg.Wants(d.eventType) {
		return 0, nil
	}
	return s.send(s.ctx, cfg, d)
}

// send makes one request and returns the status of the answer, 0 without one. Its errors leave the URL out, which may hold a credential.
func (s *Sender) send(ctx context.Context, cfg protocol.EventWebhookConfig, d delivery) (int, error) {
	tmpl, err := s.requestTemplate(cfg.URL)
	if err != nil {
		return 0, backoff.Permanent(errors.New("invalid URL"))
	}
	sc := postScratchPool.Get().(*postScratch)
	defer func() {
		sc.body.Reset(nil)
		sc.req = http.Request{}
		clear(sc.hdr)
		clear(sc.vals[:])
		postScratchPool.Put(sc)
	}()

	sc.req = *tmpl.WithContext(ctx)
	sc.body.Reset(d.body)
	sc.req.Body = &sc.body
	sc.req.ContentLength = int64(len(d.body))

	hdr := sc.hdr
	hdr["Content-Type"] = hdrContentTypeJSON
	hdr["User-Agent"] = hdrUserAgentKaji
	// The names are those that the generic HMAC preset of Kaji's own webhooks reads.
	sc.vals[2], sc.vals[3] = d.id, d.eventType
	hdr["X-Webhook-Id"], hdr["X-Webhook-Event"] = sc.vals[2:3:3], sc.vals[3:4:4]
	if cfg.Secret != "" {
		const preset = protocol.WebhookPresetGenericHMAC
		ts := time.Now().Unix()
		name, sig := schedule.SignWebhook(preset, cfg.Secret, d.body, ts)
		sc.vals[0] = sig
		if c := s.lastSec.Load(); c != nil && c.sec == ts {
			sc.vals[1] = c.str
		} else {
			str := strconv.FormatInt(ts, 10)
			s.lastSec.Store(&cachedUnixSec{sec: ts, str: str})
			sc.vals[1] = str
		}
		hdr[name] = sc.vals[0:1:1]
		hdr[genericTimestampHeader] = sc.vals[1:2:2]
	}
	sc.req.Header = hdr
	resp, err := s.client.Do(&sc.req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return 0, err
	}
	defer resp.Body.Close()
	// Read a short answer to its end, so the connection is used again.
	if resp.Body != http.NoBody && resp.ContentLength != 0 {
		_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)
	}
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		return code, nil
	case code >= 500, code == http.StatusTooManyRequests, code == http.StatusRequestTimeout:
		return code, fmt.Errorf("the receiver answered %d", code)
	default:
		return code, backoff.Permanent(fmt.Errorf("the receiver answered %d", code))
	}
}

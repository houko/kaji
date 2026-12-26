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
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cenkalti/backoff/v5"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// queueSize bounds the events that wait for a slow or unreachable receiver; further ones are dropped.
	queueSize      = 1024
	attemptTimeout = 10 * time.Second
	maxTries       = 5
)

type cachedUnixSec struct {
	sec int64
	str string
}

// Sender posts events one at a time, in the order they were emitted. An event that fails is retried before the next one is sent, and given up after maxTries.
type Sender struct {
	serverID   string
	config     func() protocol.EventWebhookConfig
	log        *slog.Logger
	client     *http.Client
	retryDelay time.Duration

	mu     sync.Mutex
	seq    int64
	closed bool
	queue  chan delivery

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
				hdr: make(http.Header, 4),
			}
		},
	}
)

type postScratch struct {
	req     http.Request
	body    bytesReadCloser
	hdr     http.Header
	sigVals [2]string
}

type delivery struct {
	id, eventType string
	body          []byte
	ev            protocol.HookEvent
	hasEvent      bool
}

// New starts a sender. config is read for every event, so a changed config applies at once.
func New(serverID string, config func() protocol.EventWebhookConfig, log *slog.Logger) *Sender {
	return newSender(serverID, config, log, queueSize, time.Second)
}

func newSender(serverID string, config func() protocol.EventWebhookConfig, log *slog.Logger, size int, retryDelay time.Duration) *Sender {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Sender{
		serverID: serverID, config: config, log: log, retryDelay: retryDelay,
		// A redirect would turn the POST into a GET without the event, so it counts as a failure.
		client: &http.Client{Timeout: attemptTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		queue:  make(chan delivery, size), ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
	go s.run()
	return s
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
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.seq++
	ev.Sequence = s.seq
	d := delivery{id: ev.ID, eventType: ev.Type, ev: ev, hasEvent: true}
	select {
	case s.queue <- d:
		s.mu.Unlock()
	default:
		s.mu.Unlock()
		s.log.Warn("event webhook: event dropped, too many are waiting", "event", ev.Type, "id", ev.ID)
	}
}

// Close takes no more events and gives the queued ones grace to go out.
func (s *Sender) Close(grace time.Duration) {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	t := time.AfterFunc(grace, s.cancel)
	<-s.done
	t.Stop()
	s.cancel()
}

func (s *Sender) run() {
	defer close(s.done)
	var encBuf bytes.Buffer
	enc := json.NewEncoder(&encBuf)
	for d := range s.queue {
		if d.body == nil && d.hasEvent {
			encBuf.Reset()
			if err := enc.Encode(&d.ev); err != nil {
				s.log.Error("event webhook: encode event", "event", d.eventType, "error", err)
				continue
			}
			raw := encBuf.Bytes()
			if len(raw) > 0 && raw[len(raw)-1] == '\n' {
				raw = raw[:len(raw)-1]
			}
			d.body = raw
			d.hasEvent = false
		}
		if err := s.deliver(d); err != nil {
			s.log.Warn("event webhook: event not delivered", "event", d.eventType, "id", d.id, "error", err)
		}
	}
}

func (s *Sender) deliver(d delivery) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	// Fast path: most deliveries succeed on the first attempt without allocating backoff machinery.
	err := s.post(d)
	if err == nil {
		return nil
	}
	if perm, ok := errors.AsType[*backoff.PermanentError](err); ok {
		return perm.Err
	}
	b := backoff.NewExponentialBackOff()
	b.InitialInterval = s.retryDelay
	delay := b.NextBackOff()
	if delay == backoff.Stop {
		return err
	}
	timer := time.NewTimer(delay)
	select {
	case <-s.ctx.Done():
		timer.Stop()
		return s.ctx.Err()
	case <-timer.C:
	}
	_, err = backoff.Retry(s.ctx, func() (struct{}, error) { return struct{}{}, s.post(d) }, backoff.WithBackOff(b), backoff.WithMaxTries(maxTries-1))
	return err
}

func (s *Sender) requestTemplate(rawURL string) (*http.Request, error) {
	if tmpl := s.reqTmpl.Load(); tmpl != nil && tmpl.rawURL == rawURL {
		return tmpl.req, nil
	}
	req, err := http.NewRequestWithContext(s.ctx, http.MethodPost, rawURL, nil)
	if err != nil {
		return nil, err
	}
	s.reqTmpl.Store(&cachedReqTemplate{rawURL: rawURL, req: req})
	return req, nil
}

// post makes one attempt. Its errors leave the URL out, which may hold a credential.
func (s *Sender) post(d delivery) error {
	cfg := s.config()
	if !cfg.Wants(d.eventType) {
		// Switched off while the event waited.
		return nil
	}
	tmpl, err := s.requestTemplate(cfg.URL)
	if err != nil {
		return backoff.Permanent(errors.New("invalid URL"))
	}
	sc := postScratchPool.Get().(*postScratch)
	defer func() {
		sc.body.Reset(nil)
		sc.req = http.Request{}
		clear(sc.hdr)
		sc.sigVals[0], sc.sigVals[1] = "", ""
		postScratchPool.Put(sc)
	}()

	sc.req = *tmpl
	sc.body.Reset(d.body)
	sc.req.Body = &sc.body
	sc.req.ContentLength = int64(len(d.body))

	hdr := sc.hdr
	hdr["Content-Type"] = hdrContentTypeJSON
	hdr["User-Agent"] = hdrUserAgentKaji
	if cfg.Secret != "" {
		const preset = protocol.WebhookPresetGenericHMAC
		ts := time.Now().Unix()
		name, sig := schedule.SignWebhook(preset, cfg.Secret, d.body, ts)
		sc.sigVals[0] = sig
		if c := s.lastSec.Load(); c != nil && c.sec == ts {
			sc.sigVals[1] = c.str
		} else {
			str := strconv.FormatInt(ts, 10)
			s.lastSec.Store(&cachedUnixSec{sec: ts, str: str})
			sc.sigVals[1] = str
		}
		hdr[name] = sc.sigVals[0:1:1]
		hdr[genericTimestampHeader] = sc.sigVals[1:2:2]
	}
	sc.req.Header = hdr
	resp, err := s.client.Do(&sc.req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return err
	}
	defer resp.Body.Close()
	// Read a short answer to its end, so the connection is used again.
	if resp.Body != http.NoBody && resp.ContentLength != 0 {
		_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)
	}
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		return nil
	case code >= 500, code == http.StatusTooManyRequests, code == http.StatusRequestTimeout:
		return fmt.Errorf("the receiver answered %d", code)
	default:
		return backoff.Permanent(fmt.Errorf("the receiver answered %d", code))
	}
}

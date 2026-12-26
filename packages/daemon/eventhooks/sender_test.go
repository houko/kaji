//go:build !js

package eventhooks

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/schedule"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type received struct {
	header http.Header
	body   []byte
	ev     protocol.HookEvent
}

// receiver answers the n-th request (from 0) with status(n) and passes every request on.
func receiver(t *testing.T, status func(n int) int) (string, <-chan received) {
	t.Helper()
	got := make(chan received, 100)
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec := received{header: r.Header, body: body}
		_ = json.Unmarshal(body, &rec.ev)
		mu.Lock()
		code := status(n)
		n++
		mu.Unlock()
		if code >= 300 && code < 400 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(code)
		got <- rec
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

func next(t *testing.T, got <-chan received) received {
	t.Helper()
	select {
	case r := <-got:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("no delivery")
		return received{}
	}
}

func testSender(t *testing.T, cfg protocol.EventWebhookConfig, log io.Writer, size int) *Sender {
	t.Helper()
	s := newSender("srv", "", func() protocol.EventWebhookConfig { return cfg }, slog.New(slog.NewTextHandler(log, nil)), size, time.Millisecond)
	t.Cleanup(func() { s.Close(0) })
	return s
}

func TestSenderSignsAndFilters(t *testing.T) {
	url, got := receiver(t, func(int) int { return 204 })
	s := testSender(t, protocol.EventWebhookConfig{URL: url, Secret: "s3cret", Events: []string{protocol.HookSessionIdle}}, io.Discard, 10)
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionStarted})
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle, State: protocol.HookStateDone})
	r := next(t, got)
	if r.ev.Type != protocol.HookSessionIdle || r.ev.Sequence != 1 || r.ev.ServerID != "srv" || r.ev.ID == "" || r.ev.Time.IsZero() {
		t.Fatalf("event = %+v", r.ev)
	}
	if err := schedule.VerifyWebhook(protocol.WebhookPresetGenericHMAC, "s3cret", r.header, r.body, time.Now()); err != nil {
		t.Fatalf("a Kaji webhook endpoint would refuse the delivery: %v", err)
	}
	// Another daemon's webhook trigger reads the event type and the delivery ID.
	if in := schedule.ExtractWebhookEvent(protocol.WebhookPresetGenericHMAC, r.header, r.body, time.Now()); in.Event != protocol.HookSessionIdle || in.DeliveryID != r.ev.ID {
		t.Fatalf("received as %+v", in)
	}
}

func TestSenderRetriesInOrder(t *testing.T) {
	url, got := receiver(t, func(n int) int {
		if n < 2 {
			return 503
		}
		return 200
	})
	s := testSender(t, protocol.EventWebhookConfig{URL: url}, io.Discard, 10)
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionStarted})
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionFinished})
	first := next(t, got)
	for range 2 {
		if r := next(t, got); r.ev.ID != first.ev.ID {
			t.Fatalf("got %+v before the retry of %+v", r.ev, first.ev)
		}
	}
	if r := next(t, got); r.ev.Type != protocol.HookSessionFinished || r.ev.Sequence != 2 {
		t.Fatalf("event after the retries = %+v", r.ev)
	}
}

func TestSenderGivesUp(t *testing.T) {
	for name, tc := range map[string]struct{ status, tries int }{
		"refused":       {403, 1},
		"redirected":    {302, 1},
		"keeps failing": {500, maxTries},
	} {
		t.Run(name, func(t *testing.T) {
			url, got := receiver(t, func(int) int { return tc.status })
			var log bytes.Buffer
			s := testSender(t, protocol.EventWebhookConfig{URL: url + "/?token=hunter2"}, &log, 10)
			s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle})
			s.Close(10 * time.Second)
			if len(got) != tc.tries {
				t.Fatalf("%d attempts, want %d", len(got), tc.tries)
			}
			if !strings.Contains(log.String(), "not delivered") || strings.Contains(log.String(), "hunter2") {
				t.Fatalf("log = %q, want the failure without the URL", log.String())
			}
		})
	}
}

func TestSenderUnreachableLogsNoURL(t *testing.T) {
	var log bytes.Buffer
	s := testSender(t, protocol.EventWebhookConfig{URL: "http://127.0.0.1:1/?token=hunter2"}, &log, 10)
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle})
	s.Close(10 * time.Second)
	if !strings.Contains(log.String(), "not delivered") || strings.Contains(log.String(), "hunter2") {
		t.Fatalf("log = %q", log.String())
	}
	if d := s.Delivery(); d.Waiting != 1 || d.Error == "" || strings.Contains(d.Error, "hunter2") || d.DeliveredAt != nil {
		t.Fatalf("delivery = %+v", d)
	}
}

// An event waits for a receiver that is away, however often it was tried, and over a restart of the daemon. It arrives with the ID it had.
func TestSenderWaitsForAnAbsentReceiver(t *testing.T) {
	url, got := receiver(t, func(int) int { return 200 })
	var mu sync.Mutex
	cfg := protocol.EventWebhookConfig{URL: "http://127.0.0.1:1/"}
	read := func() protocol.EventWebhookConfig { mu.Lock(); defer mu.Unlock(); return cfg }
	file := filepath.Join(t.TempDir(), "queue.json")
	start := func() *Sender {
		return newSender("srv", file, read, slog.New(slog.DiscardHandler), 10, time.Millisecond)
	}
	s := start()
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionFinished})
	s.Emit(protocol.HookEvent{ID: "second", Type: protocol.HookSessionIdle, Time: time.Now()})
	time.Sleep(200 * time.Millisecond) // many more attempts than maxTries
	if d := s.Delivery(); d.Waiting != 2 || d.Error == "" {
		t.Fatalf("delivery = %+v, want both events waiting", d)
	}
	begin := time.Now()
	s.Close(10 * time.Second)
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("closing waited %s for a receiver that is away", took)
	}
	mu.Lock()
	cfg.URL = url
	mu.Unlock()
	s = start()
	defer s.Close(0)
	if r := next(t, got); r.ev.Type != protocol.HookSessionFinished || r.ev.Sequence != 1 || r.ev.ID == "" {
		t.Fatalf("first event = %+v", r.ev)
	}
	if r := next(t, got); r.ev.ID != "second" || r.header.Get("X-Webhook-Id") != "second" || r.header.Get("X-Webhook-Event") != protocol.HookSessionIdle {
		t.Fatalf("second event = %+v, headers %v", r.ev, r.header)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		_, err := os.Stat(file)
		if d := s.Delivery(); os.IsNotExist(err) && d.Waiting == 0 && d.DeliveredAt != nil && d.Error == "" {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("after the delivery: %+v, file %v", s.Delivery(), err)
		}
	}
}

func TestSenderTest(t *testing.T) {
	url, got := receiver(t, func(int) int { return 418 })
	s := testSender(t, protocol.EventWebhookConfig{URL: url, Secret: "s3cret", Events: []string{protocol.HookSessionIdle}}, io.Discard, 10)
	ev, code, err := s.Test(t.Context(), protocol.HookEvent{Type: protocol.HookPRMerged})
	if code != 418 || err == nil || s.Sequence() != 0 {
		t.Fatalf("test = %d, %v", code, err)
	}
	r := next(t, got)
	if !r.ev.Test || r.ev.ID != ev.ID || r.ev.Type != protocol.HookPRMerged {
		t.Fatalf("event = %+v", r.ev)
	}
	if err := schedule.VerifyWebhook(protocol.WebhookPresetGenericHMAC, "s3cret", r.header, r.body, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// A receiver that hangs must hold up neither the daemon's work nor its shutdown.
func TestSenderHangingReceiver(t *testing.T) {
	release := make(chan struct{})
	reached := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		reached <- struct{}{}
		<-release
	}))
	defer srv.Close()
	defer close(release)
	var log bytes.Buffer
	s := testSender(t, protocol.EventWebhookConfig{URL: srv.URL}, &log, 1)
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle})
	<-reached
	start := time.Now()
	for range 3 {
		s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle})
	}
	s.Close(50 * time.Millisecond)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("emitting and closing took %s", took)
	}
	if n := strings.Count(log.String(), "event dropped"); n != 2 {
		t.Fatalf("%d dropped events logged, want 2:\n%s", n, log.String())
	}
	s.Emit(protocol.HookEvent{Type: protocol.HookSessionIdle}) // after Close: ignored, no panic
}

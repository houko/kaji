//go:build !js

package eventhooks

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

func testSender(t *testing.T, cfg protocol.ControlCenterConfig, log io.Writer, size int) *Sender {
	t.Helper()
	s := newSender(func() protocol.ControlCenterConfig { return cfg }, slog.New(slog.NewTextHandler(log, nil)), size, time.Millisecond)
	t.Cleanup(func() { s.Close(0) })
	return s
}

func TestSenderSignsAndFilters(t *testing.T) {
	url, got := receiver(t, func(int) int { return 204 })
	s := testSender(t, protocol.ControlCenterConfig{WebhookURL: url, Secret: "s3cret", Events: []string{protocol.HookAgentIdle}}, io.Discard, 10)
	s.Emit(protocol.HookEvent{ID: "ev-1", Type: protocol.HookAgentStarted})
	s.Emit(protocol.HookEvent{ID: "ev-2", Type: protocol.HookAgentIdle, State: protocol.HookStateIdle})
	r := next(t, got)
	if r.ev.Type != protocol.HookAgentIdle || r.ev.Sequence != 1 {
		t.Fatalf("event = %+v", r.ev)
	}
	if err := schedule.VerifyWebhook(protocol.WebhookPresetGenericHMAC, "s3cret", r.header, r.body, time.Now()); err != nil {
		t.Fatalf("a Kaji webhook endpoint would refuse the delivery: %v", err)
	}
	// Another daemon's webhook trigger reads the event type and the delivery ID.
	if in := schedule.ExtractWebhookEvent(protocol.WebhookPresetGenericHMAC, r.header, r.body, time.Now()); in.Event != protocol.HookAgentIdle || in.DeliveryID != r.ev.ID {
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
	s := testSender(t, protocol.ControlCenterConfig{WebhookURL: url}, io.Discard, 10)
	s.Emit(protocol.HookEvent{ID: "ev-3", Type: protocol.HookAgentStarted})
	s.Emit(protocol.HookEvent{ID: "ev-4", Type: protocol.HookAgentFinished})
	first := next(t, got)
	for range 2 {
		if r := next(t, got); r.ev.ID != first.ev.ID {
			t.Fatalf("got %+v before the retry of %+v", r.ev, first.ev)
		}
	}
	if r := next(t, got); r.ev.Type != protocol.HookAgentFinished || r.ev.Sequence != 2 {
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
			s := testSender(t, protocol.ControlCenterConfig{WebhookURL: url + "/?token=hunter2"}, &log, 10)
			s.Emit(protocol.HookEvent{ID: "ev-5", Type: protocol.HookAgentIdle})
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
	s := testSender(t, protocol.ControlCenterConfig{WebhookURL: "http://127.0.0.1:1/?token=hunter2"}, &log, 10)
	s.Emit(protocol.HookEvent{ID: "ev-6", Type: protocol.HookAgentIdle})
	s.Close(10 * time.Second)
	if !strings.Contains(log.String(), "not delivered") || strings.Contains(log.String(), "hunter2") {
		t.Fatalf("log = %q", log.String())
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
	s := testSender(t, protocol.ControlCenterConfig{WebhookURL: srv.URL}, &log, 1)
	s.Emit(protocol.HookEvent{ID: "ev-7", Type: protocol.HookAgentIdle})
	<-reached
	start := time.Now()
	for range 3 {
		s.Emit(protocol.HookEvent{ID: "ev-8", Type: protocol.HookAgentIdle})
	}
	s.Close(50 * time.Millisecond)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("emitting and closing took %s", took)
	}
	if n := strings.Count(log.String(), "event dropped"); n != 2 {
		t.Fatalf("%d dropped events logged, want 2:\n%s", n, log.String())
	}
	s.Emit(protocol.HookEvent{ID: "ev-9", Type: protocol.HookAgentIdle}) // after Close: ignored, no panic
}

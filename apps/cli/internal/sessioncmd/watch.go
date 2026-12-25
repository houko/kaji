//go:build !js

package sessioncmd

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionWatch collects pushed session updates and stream events without ever blocking the client's read loop, so RPC replies keep flowing while a command is busy printing.
type sessionWatch struct {
	mu      sync.Mutex
	queue   []watchEvent
	notify  chan struct{}
	discErr error
}

type watchEvent struct {
	update *protocol.SessionSnapshot
	stream *protocol.SessionStreamEvent
}

func newSessionWatch() *sessionWatch {
	return &sessionWatch{notify: make(chan struct{}, 1)}
}

func (w *sessionWatch) push(ev watchEvent) {
	w.mu.Lock()
	w.queue = append(w.queue, ev)
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *sessionWatch) handlers() client.EventHandlers {
	return client.EventHandlers{
		OnSessionUpdate: func(s protocol.SessionSnapshot) {
			snap := s
			w.push(watchEvent{update: &snap})
		},
		OnStreamEvent: func(e protocol.SessionStreamEvent) {
			ev := e
			w.push(watchEvent{stream: &ev})
		},
		OnDisconnect: func(err error) {
			w.mu.Lock()
			if err == nil {
				err = errors.New("connection to daemon closed")
			}
			w.discErr = err
			w.mu.Unlock()
			select {
			case w.notify <- struct{}{}:
			default:
			}
		},
	}
}

// drain returns queued events and the disconnect error, if any.
func (w *sessionWatch) drain() ([]watchEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	q := w.queue
	w.queue = nil
	return q, w.discErr
}

// waitOutcome is the result of waiting for a session, using Paseo's run/wait status vocabulary.
type waitOutcome struct {
	Status      string // completed | timeout | permission | question | error | canceled
	Session     protocol.SessionSnapshot
	LastMessage string
}

// waitChunk is the per-RPC wait window; long or unlimited waits are split into chunks so no single request outlives the client's RPC deadline.
const waitChunk = 10 * time.Minute

// waitForSession blocks until the session's turn ends, it asks for permission or an answer, or the timeout expires (0 means no limit). onEvent, when set, receives every stream event for the session while waiting.
func waitForSession(ctx context.Context, cl *client.Client, w *sessionWatch, sessionID string, timeout time.Duration, onEvent func(protocol.SessionStreamEvent)) (waitOutcome, error) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	type rpcResult struct {
		res protocol.WaitForFinishResponse
		err error
	}
	resCh := make(chan rpcResult, 1)
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for {
			chunk := waitChunk
			if !deadline.IsZero() {
				remaining := time.Until(deadline)
				if remaining <= 0 {
					snap, err := cl.GetSession(wctx, sessionID)
					resCh <- rpcResult{res: protocol.WaitForFinishResponse{Session: snap, TimedOut: true}, err: err}
					return
				}
				if remaining < chunk {
					chunk = remaining
				}
			}
			cctx, ccancel := context.WithTimeout(wctx, chunk+30*time.Second)
			res, err := cl.WaitForFinish(cctx, sessionID, int(chunk/time.Millisecond))
			ccancel()
			if err != nil || !res.TimedOut {
				resCh <- rpcResult{res: res, err: err}
				return
			}
			if !deadline.IsZero() && !time.Now().Before(deadline) {
				resCh <- rpcResult{res: res}
				return
			}
		}
	}()

	for {
		select {
		case r := <-resCh:
			if r.err != nil {
				return waitOutcome{}, r.err
			}
			flushWatch(w, sessionID, onEvent)
			return classifyWait(r.res), nil
		case <-w.notify:
			evs, discErr := w.drain()
			for _, ev := range evs {
				if ev.stream != nil && ev.stream.SessionID == sessionID && onEvent != nil {
					onEvent(*ev.stream)
				}
				if ev.update != nil && ev.update.ID == sessionID {
					if status := blockedOn(*ev.update); status != "" {
						return waitOutcome{Status: status, Session: *ev.update}, nil
					}
				}
			}
			if discErr != nil {
				return waitOutcome{}, discErr
			}
		case <-ctx.Done():
			return waitOutcome{}, ctx.Err()
		}
	}
}

func flushWatch(w *sessionWatch, sessionID string, onEvent func(protocol.SessionStreamEvent)) {
	evs, _ := w.drain()
	if onEvent == nil {
		return
	}
	for _, ev := range evs {
		if ev.stream != nil && ev.stream.SessionID == sessionID {
			onEvent(*ev.stream)
		}
	}
}

func classifyWait(res protocol.WaitForFinishResponse) waitOutcome {
	out := waitOutcome{Session: res.Session, LastMessage: res.LastMessage}
	switch blocked := blockedOn(res.Session); {
	case blocked != "":
		out.Status = blocked
	case res.TimedOut:
		out.Status = "timeout"
	case res.Session.Status == protocol.SessionStatusError:
		out.Status = "error"
	default:
		out.Status = "completed"
	}
	return out
}

// parseKeyValues parses repeated key=value flags; comma-separated pairs are accepted too.
func parseKeyValues(flagName string, values []string) (map[string]string, error) {
	out := map[string]string{}
	for _, raw := range values {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			eq := strings.IndexByte(part, '=')
			if eq <= 0 {
				return nil, fmt.Errorf("invalid %s %q: expected key=value", flagName, part)
			}
			out[part[:eq]] = part[eq+1:]
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// parseEnvFlags parses repeated --env key=value flags. Values may contain commas, so pairs are never split.
func parseEnvFlags(values []string) (map[string]string, error) {
	out := map[string]string{}
	for _, raw := range values {
		eq := strings.IndexByte(raw, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("invalid --env %q: expected key=value", raw)
		}
		out[raw[:eq]] = raw[eq+1:]
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// loadImageAttachments reads image files into base64 prompt attachments.
func loadImageAttachments(paths []string) ([]protocol.SessionAttachment, error) {
	var out []protocol.SessionAttachment
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read image %s: %w", p, err)
		}
		mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(abs)))
		if mt == "" {
			mt = http.DetectContentType(data)
		}
		if i := strings.IndexByte(mt, ';'); i >= 0 {
			mt = strings.TrimSpace(mt[:i])
		}
		if !strings.HasPrefix(mt, "image/") {
			return nil, fmt.Errorf("file is not an image: %s (detected type: %s)", p, mt)
		}
		out = append(out, protocol.SessionAttachment{
			Type:     "image",
			Name:     filepath.Base(abs),
			MimeType: mt,
			Data:     base64.StdEncoding.EncodeToString(data),
		})
	}
	return out, nil
}

// fetchAllTimeline pages through a session's active timeline (the daemon caps pages at 1000 rows).
func fetchAllTimeline(ctx context.Context, cl *client.Client, sessionID string) ([]protocol.TimelineRow, error) {
	var rows []protocol.TimelineRow
	var after int64
	for {
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, AfterSequence: after, Limit: 1000})
		if err != nil {
			return nil, err
		}
		rows = append(rows, page.Rows...)
		if !page.HasMore || len(page.Rows) == 0 {
			return rows, nil
		}
		after = page.Rows[len(page.Rows)-1].Sequence
	}
}

// selectRows applies --since, --filter and --tail to persisted rows.
func selectRows(rows []protocol.TimelineRow, since time.Time, filter string, tail int) []protocol.TimelineRow {
	var out []protocol.TimelineRow
	for _, r := range rows {
		if !since.IsZero() && r.Timestamp.Before(since) {
			continue
		}
		if !matchesTimelineFilter(r.Item, filter) {
			continue
		}
		out = append(out, r)
	}
	if tail >= 0 && len(out) > tail {
		out = out[len(out)-tail:]
	}
	return out
}

// lastAssistantMessage returns the newest non-empty assistant message in a timeline.
func lastAssistantMessage(rows []protocol.TimelineRow) string {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineAssistantMessage {
			if t := strings.TrimSpace(rows[i].Item.Text); t != "" {
				return t
			}
		}
	}
	return ""
}

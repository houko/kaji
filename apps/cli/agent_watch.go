//go:build !js

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// agentWatch collects pushed agent updates and stream events without ever blocking the client's read loop, so RPC replies keep flowing while a command is busy printing.
type agentWatch struct {
	mu      sync.Mutex
	queue   []watchEvent
	notify  chan struct{}
	discErr error
}

type watchEvent struct {
	update *protocol.AgentSnapshot
	stream *protocol.AgentStreamEvent
}

func newAgentWatch() *agentWatch {
	return &agentWatch{notify: make(chan struct{}, 1)}
}

func (w *agentWatch) push(ev watchEvent) {
	w.mu.Lock()
	w.queue = append(w.queue, ev)
	w.mu.Unlock()
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

func (w *agentWatch) handlers() client.EventHandlers {
	return client.EventHandlers{
		OnAgentUpdate: func(s protocol.AgentSnapshot) {
			snap := s
			w.push(watchEvent{update: &snap})
		},
		OnStreamEvent: func(e protocol.AgentStreamEvent) {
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
func (w *agentWatch) drain() ([]watchEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	q := w.queue
	w.queue = nil
	return q, w.discErr
}

// waitOutcome is the result of waiting for an agent, using Paseo's run/wait status vocabulary.
type waitOutcome struct {
	Status      string // completed | timeout | permission | error | canceled
	Agent       protocol.AgentSnapshot
	LastMessage string
}

// waitChunk is the per-RPC wait window; long or unlimited waits are split into chunks so no single request outlives the client's RPC deadline.
const waitChunk = 10 * time.Minute

// waitForAgent blocks until the agent's turn ends, it asks for permission, or the timeout expires (0 means no limit). onEvent, when set, receives every stream event for the agent while waiting.
func waitForAgent(ctx context.Context, cl *client.Client, w *agentWatch, agentID string, timeout time.Duration, onEvent func(protocol.AgentStreamEvent)) (waitOutcome, error) {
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
					snap, err := cl.GetAgent(wctx, agentID)
					resCh <- rpcResult{res: protocol.WaitForFinishResponse{Agent: snap, TimedOut: true}, err: err}
					return
				}
				if remaining < chunk {
					chunk = remaining
				}
			}
			cctx, ccancel := context.WithTimeout(wctx, chunk+30*time.Second)
			res, err := cl.WaitForFinish(cctx, agentID, int(chunk/time.Millisecond))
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
			flushWatch(w, agentID, onEvent)
			return classifyWait(r.res), nil
		case <-w.notify:
			evs, discErr := w.drain()
			for _, ev := range evs {
				if ev.stream != nil && ev.stream.AgentID == agentID && onEvent != nil {
					onEvent(*ev.stream)
				}
				if ev.update != nil && ev.update.ID == agentID && len(ev.update.PendingPermissions) > 0 {
					return waitOutcome{Status: "permission", Agent: *ev.update}, nil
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

func flushWatch(w *agentWatch, agentID string, onEvent func(protocol.AgentStreamEvent)) {
	evs, _ := w.drain()
	if onEvent == nil {
		return
	}
	for _, ev := range evs {
		if ev.stream != nil && ev.stream.AgentID == agentID {
			onEvent(*ev.stream)
		}
	}
}

func classifyWait(res protocol.WaitForFinishResponse) waitOutcome {
	out := waitOutcome{Agent: res.Agent, LastMessage: res.LastMessage}
	switch {
	case len(res.Agent.PendingPermissions) > 0:
		out.Status = "permission"
	case res.TimedOut:
		out.Status = "timeout"
	case res.Agent.Status == protocol.AgentStatusError:
		out.Status = "error"
	default:
		out.Status = "completed"
	}
	return out
}

// resolveAgent accepts a full ID, an ID prefix (with or without the "ag-" prefix) or an exact title, like Paseo's agent lookup.
func resolveAgent(ctx context.Context, cl *client.Client, ref string) (protocol.AgentSnapshot, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.AgentSnapshot{}, errors.New("agent ID is required")
	}
	if snap, err := cl.GetAgent(ctx, ref); err == nil {
		return snap, nil
	}
	list, err := cl.ListAgents(ctx, "", true)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	return matchAgent(list, ref)
}

func matchAgent(list []protocol.AgentSnapshot, ref string) (protocol.AgentSnapshot, error) {
	var byPrefix, byTitle []protocol.AgentSnapshot
	for _, a := range list {
		if a.ID == ref {
			return a, nil
		}
		if strings.HasPrefix(a.ID, ref) || strings.HasPrefix(a.ID, "ag-"+ref) {
			byPrefix = append(byPrefix, a)
		}
		if strings.EqualFold(strings.TrimSpace(a.Title), ref) {
			byTitle = append(byTitle, a)
		}
	}
	for _, cands := range [][]protocol.AgentSnapshot{byPrefix, byTitle} {
		switch len(cands) {
		case 0:
			continue
		case 1:
			return cands[0], nil
		default:
			ids := make([]string, len(cands))
			for i, c := range cands {
				ids[i] = c.ID
			}
			sort.Strings(ids)
			return protocol.AgentSnapshot{}, fmt.Errorf("agent %q is ambiguous: %s", ref, strings.Join(ids, ", "))
		}
	}
	return protocol.AgentSnapshot{}, fmt.Errorf("agent not found: %s (use \"kaji ls -a\" to list agents)", ref)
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
func loadImageAttachments(paths []string) ([]protocol.AgentAttachment, error) {
	var out []protocol.AgentAttachment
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
		out = append(out, protocol.AgentAttachment{
			Type:     "image",
			Name:     filepath.Base(abs),
			MimeType: mt,
			Data:     base64.StdEncoding.EncodeToString(data),
		})
	}
	return out, nil
}

// fetchAllTimeline pages through an agent's active timeline (the daemon caps pages at 1000 rows).
func fetchAllTimeline(ctx context.Context, cl *client.Client, agentID string) ([]protocol.TimelineRow, error) {
	var rows []protocol.TimelineRow
	var after int64
	for {
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: agentID, AfterSequence: after, Limit: 1000})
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

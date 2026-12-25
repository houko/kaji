package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// clientSubscriptions is one socket's owned delivery state (Paseo docs/protocol-compatibility.md "Owned observations"). A socket that advertised ClientCapabilities.OwnedSubscriptions receives session_stream only for sessions in one of its timeline subscriptions and SubscribableSessionEvents only for kinds in one of its event subscriptions: connecting creates no timeline or event demand. Other sockets keep the broadcast delivery they were built for.
type clientSubscriptions struct {
	mu        sync.Mutex
	owned     bool
	timelines map[string]map[string]struct{} // subscription id -> session ids
	events    map[string]map[string]struct{} // subscription id -> event types
}

func (s *clientSubscriptions) setOwned(owned bool) {
	s.mu.Lock()
	s.owned = owned
	s.mu.Unlock()
}

func (s *clientSubscriptions) addTimeline(sessionIDs []string) string {
	id := "tl-" + uuid.NewString()[:12]
	set := make(map[string]struct{}, len(sessionIDs))
	for _, a := range sessionIDs {
		set[a] = struct{}{}
	}
	s.mu.Lock()
	if s.timelines == nil {
		s.timelines = make(map[string]map[string]struct{})
	}
	s.timelines[id] = set
	s.mu.Unlock()
	return id
}

func (s *clientSubscriptions) addEvents(events []string) string {
	id := "ev-" + uuid.NewString()[:12]
	set := make(map[string]struct{}, len(events))
	for _, e := range events {
		set[e] = struct{}{}
	}
	s.mu.Lock()
	if s.events == nil {
		s.events = make(map[string]map[string]struct{})
	}
	s.events[id] = set
	s.mu.Unlock()
	return id
}

func (s *clientSubscriptions) release(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.timelines[id]; ok {
		delete(s.timelines, id)
		return true
	}
	if _, ok := s.events[id]; ok {
		delete(s.events, id)
		return true
	}
	return false
}

// wants reports whether an event reaches this socket. sessionID is set for session_stream.
func (s *clientSubscriptions) wants(eventType, sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.owned {
		return true
	}
	if eventType == protocol.MsgSessionStreamEvent {
		for _, set := range s.timelines {
			if _, ok := set[sessionID]; ok {
				return true
			}
		}
		return false
	}
	if !protocol.IsSubscribableSessionEvent(eventType) {
		return true
	}
	for _, set := range s.events {
		if _, ok := set[eventType]; ok {
			return true
		}
	}
	return false
}

// sessionEventSessionID extracts the session a session_stream payload belongs to.
func sessionEventSessionID(eventType string, data any) string {
	if eventType != protocol.MsgSessionStreamEvent {
		return ""
	}
	switch ev := data.(type) {
	case protocol.SessionStreamEvent:
		return ev.SessionID
	case *protocol.SessionStreamEvent:
		return ev.SessionID
	}
	return ""
}

// handleTimelineSyncRPC serves the owned-subscription and paged-history RPCs. It returns false for other message types.
func (d *Daemon) handleTimelineSyncRPC(_ context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgTimelineSetSubscriptionReq:
		var req protocol.SetTimelineSubscriptionRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgTimelineSetSubscriptionResp, sm.RequestID, nil, err)
			return true
		}
		sessionIDs := slices.Compact(slices.Sorted(slices.Values(req.SessionIDs)))
		if sessionIDs == nil {
			sessionIDs = []string{}
		}
		// Attach before comparing cursors: a row committed in between arrives live or counts as behind.
		resp := protocol.SetTimelineSubscriptionResponse{SubscriptionID: client.subs.addTimeline(sessionIDs), SessionIDs: sessionIDs}
		if len(req.Cursors) > 0 {
			resp.Timelines = make(map[string]protocol.TimelineFreshness, len(req.Cursors))
			for _, id := range sessionIDs {
				cursor, ok := req.Cursors[id]
				if !ok {
					continue
				}
				fresh, snap := d.sessions.TimelineFreshness(id, cursor)
				resp.Timelines[id] = fresh
				if snap != nil {
					if resp.Sessions == nil {
						resp.Sessions = make(map[string]protocol.SessionSnapshot)
					}
					resp.Sessions[id] = *snap
				}
			}
		}
		d.sendSessionReply(client, protocol.MsgTimelineSetSubscriptionResp, sm.RequestID, resp, nil)
		return true

	case protocol.MsgSessionEventsSetSubscriptionReq:
		var req protocol.SetSessionEventsSubscriptionRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionEventsSetSubscriptionResp, sm.RequestID, nil, err)
			return true
		}
		for _, e := range req.Events {
			if !protocol.IsSubscribableSessionEvent(e) {
				d.sendSessionReply(client, protocol.MsgSessionEventsSetSubscriptionResp, sm.RequestID, nil, fmt.Errorf("unknown session event %q", e))
				return true
			}
		}
		id := client.subs.addEvents(req.Events)
		d.sendSessionReply(client, protocol.MsgSessionEventsSetSubscriptionResp, sm.RequestID, protocol.SetSessionEventsSubscriptionResponse{SubscriptionID: id}, nil)
		return true

	case protocol.MsgUnsubscribeReq:
		var req protocol.SubscriptionReleaseRequest
		_ = json.Unmarshal(sm.Data, &req)
		// Releasing an unknown id is not an error: the release is idempotent across reconnects.
		released := client.subs.release(req.SubscriptionID)
		d.sendSessionReply(client, protocol.MsgUnsubscribeResp, sm.RequestID, protocol.SubscriptionReleaseResponse{SubscriptionID: req.SubscriptionID, Released: released, OK: true}, nil)
		return true

	case protocol.MsgTimelineListPromptsReq:
		var req protocol.ListTimelinePromptsRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgTimelineListPromptsResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.sessions.ListTimelinePrompts(req.SessionID)
		d.sendSessionReply(client, protocol.MsgTimelineListPromptsResp, sm.RequestID, res, err)
		return true
	}
	return false
}

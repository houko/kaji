package server

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var subscribableSessionEventsSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(protocol.SubscribableSessionEvents))
	for _, e := range protocol.SubscribableSessionEvents {
		m[e] = struct{}{}
	}
	return m
}()

func isSubscribableSessionEvent(eventType string) bool {
	_, ok := subscribableSessionEventsSet[eventType]
	return ok
}

type subBucket struct {
	counts map[*wsClient]int
	snap   []*wsClient
}

func (b *subBucket) rebuild() {
	if len(b.counts) == 0 {
		b.snap = nil
		return
	}
	snap := make([]*wsClient, 0, len(b.counts))
	for c := range b.counts {
		snap = append(snap, c)
	}
	b.snap = snap
}

// subscriptionHub indexes connected clients by ownership mode, timeline session ID, and subscribable event type
// so broadcastSessionEvent fans out in O(K) over actual subscribers without acquiring locks on the hot read path.
type subscriptionHub struct {
	mu            sync.Mutex
	legacy        map[*wsClient]struct{}
	legacySnap    atomic.Pointer[[]*wsClient]
	timelines     map[string]*subBucket // sessionID -> subscribed owned clients
	timelinesSnap atomic.Pointer[map[string][]*wsClient]
	events        map[string]*subBucket // eventType -> subscribed owned clients
	eventsSnap    atomic.Pointer[map[string][]*wsClient]
}

func (h *subscriptionHub) rebuildLegacyLocked() {
	if len(h.legacy) == 0 {
		h.legacySnap.Store(nil)
		return
	}
	snap := make([]*wsClient, 0, len(h.legacy))
	for c := range h.legacy {
		snap = append(snap, c)
	}
	h.legacySnap.Store(&snap)
}

func publishBucketTableSnap(target *atomic.Pointer[map[string][]*wsClient], table map[string]*subBucket) {
	if len(table) == 0 {
		target.Store(nil)
		return
	}
	snap := make(map[string][]*wsClient, len(table))
	for k, b := range table {
		if len(b.snap) > 0 {
			snap[k] = b.snap
		}
	}
	if len(snap) == 0 {
		target.Store(nil)
		return
	}
	target.Store(&snap)
}

func (h *subscriptionHub) addBucketRefLocked(table *map[string]*subBucket, key string, c *wsClient) bool {
	if *table == nil {
		*table = make(map[string]*subBucket)
	}
	b := (*table)[key]
	if b == nil {
		b = &subBucket{counts: make(map[*wsClient]int)}
		(*table)[key] = b
	}
	b.counts[c]++
	if b.counts[c] == 1 {
		b.rebuild()
		return true
	}
	return false
}

func (h *subscriptionHub) removeBucketRefLocked(table map[string]*subBucket, key string, c *wsClient) bool {
	b := table[key]
	if b == nil {
		return false
	}
	n := b.counts[c]
	if n <= 1 {
		delete(b.counts, c)
		if len(b.counts) == 0 {
			delete(table, key)
		} else {
			b.rebuild()
		}
		return true
	}
	b.counts[c] = n - 1
	return false
}

func (h *subscriptionHub) addClient(c *wsClient, owned bool, timelines, events map[string]map[string]struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !owned {
		if h.legacy == nil {
			h.legacy = make(map[*wsClient]struct{})
		}
		h.legacy[c] = struct{}{}
		h.rebuildLegacyLocked()
		return
	}
	tlDirty := false
	for _, set := range timelines {
		for sessionID := range set {
			if h.addBucketRefLocked(&h.timelines, sessionID, c) {
				tlDirty = true
			}
		}
	}
	if tlDirty {
		publishBucketTableSnap(&h.timelinesSnap, h.timelines)
	}
	evDirty := false
	for _, set := range events {
		for ev := range set {
			if h.addBucketRefLocked(&h.events, ev, c) {
				evDirty = true
			}
		}
	}
	if evDirty {
		publishBucketTableSnap(&h.eventsSnap, h.events)
	}
}

func (h *subscriptionHub) removeClient(c *wsClient, owned bool, timelines, events map[string]map[string]struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !owned {
		if _, ok := h.legacy[c]; ok {
			delete(h.legacy, c)
			h.rebuildLegacyLocked()
		}
		return
	}
	tlDirty := false
	for _, set := range timelines {
		for sessionID := range set {
			if h.removeBucketRefLocked(h.timelines, sessionID, c) {
				tlDirty = true
			}
		}
	}
	if tlDirty {
		publishBucketTableSnap(&h.timelinesSnap, h.timelines)
	}
	evDirty := false
	for _, set := range events {
		for ev := range set {
			if h.removeBucketRefLocked(h.events, ev, c) {
				evDirty = true
			}
		}
	}
	if evDirty {
		publishBucketTableSnap(&h.eventsSnap, h.events)
	}
}

func (h *subscriptionHub) setOwned(c *wsClient, prevOwned, nextOwned bool, timelines, events map[string]map[string]struct{}) {
	if prevOwned == nextOwned {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if nextOwned {
		if _, ok := h.legacy[c]; ok {
			delete(h.legacy, c)
			h.rebuildLegacyLocked()
		}
		tlDirty := false
		for _, set := range timelines {
			for sessionID := range set {
				if h.addBucketRefLocked(&h.timelines, sessionID, c) {
					tlDirty = true
				}
			}
		}
		if tlDirty {
			publishBucketTableSnap(&h.timelinesSnap, h.timelines)
		}
		evDirty := false
		for _, set := range events {
			for ev := range set {
				if h.addBucketRefLocked(&h.events, ev, c) {
					evDirty = true
				}
			}
		}
		if evDirty {
			publishBucketTableSnap(&h.eventsSnap, h.events)
		}
		return
	}
	tlDirty := false
	for _, set := range timelines {
		for sessionID := range set {
			if h.removeBucketRefLocked(h.timelines, sessionID, c) {
				tlDirty = true
			}
		}
	}
	if tlDirty {
		publishBucketTableSnap(&h.timelinesSnap, h.timelines)
	}
	evDirty := false
	for _, set := range events {
		for ev := range set {
			if h.removeBucketRefLocked(h.events, ev, c) {
				evDirty = true
			}
		}
	}
	if evDirty {
		publishBucketTableSnap(&h.eventsSnap, h.events)
	}
	if h.legacy == nil {
		h.legacy = make(map[*wsClient]struct{})
	}
	h.legacy[c] = struct{}{}
	h.rebuildLegacyLocked()
}

func (h *subscriptionHub) addTimelineSet(c *wsClient, set map[string]struct{}) {
	if len(set) == 0 {
		return
	}
	h.mu.Lock()
	dirty := false
	for sessionID := range set {
		if h.addBucketRefLocked(&h.timelines, sessionID, c) {
			dirty = true
		}
	}
	if dirty {
		publishBucketTableSnap(&h.timelinesSnap, h.timelines)
	}
	h.mu.Unlock()
}

func (h *subscriptionHub) removeTimelineSet(c *wsClient, set map[string]struct{}) {
	if len(set) == 0 {
		return
	}
	h.mu.Lock()
	dirty := false
	for sessionID := range set {
		if h.removeBucketRefLocked(h.timelines, sessionID, c) {
			dirty = true
		}
	}
	if dirty {
		publishBucketTableSnap(&h.timelinesSnap, h.timelines)
	}
	h.mu.Unlock()
}

func (h *subscriptionHub) addEventSet(c *wsClient, set map[string]struct{}) {
	if len(set) == 0 {
		return
	}
	h.mu.Lock()
	dirty := false
	for ev := range set {
		if h.addBucketRefLocked(&h.events, ev, c) {
			dirty = true
		}
	}
	if dirty {
		publishBucketTableSnap(&h.eventsSnap, h.events)
	}
	h.mu.Unlock()
}

func (h *subscriptionHub) removeEventSet(c *wsClient, set map[string]struct{}) {
	if len(set) == 0 {
		return
	}
	h.mu.Lock()
	dirty := false
	for ev := range set {
		if h.removeBucketRefLocked(h.events, ev, c) {
			dirty = true
		}
	}
	if dirty {
		publishBucketTableSnap(&h.eventsSnap, h.events)
	}
	h.mu.Unlock()
}

func (h *subscriptionHub) legacySnapshot() []*wsClient {
	if p := h.legacySnap.Load(); p != nil {
		return *p
	}
	return nil
}

func (h *subscriptionHub) timelineSubscribers(sessionID string) []*wsClient {
	if p := h.timelinesSnap.Load(); p != nil {
		return (*p)[sessionID]
	}
	return nil
}

func (h *subscriptionHub) eventSubscribers(eventType string) []*wsClient {
	if p := h.eventsSnap.Load(); p != nil {
		return (*p)[eventType]
	}
	return nil
}

func (h *subscriptionHub) clear() {
	h.mu.Lock()
	h.legacy = nil
	h.legacySnap.Store(nil)
	h.timelines = nil
	h.timelinesSnap.Store(nil)
	h.events = nil
	h.eventsSnap.Store(nil)
	h.mu.Unlock()
}

// clientSubscriptions is one socket's owned delivery state (Paseo docs/protocol-compatibility.md "Owned observations"). A socket that advertised ClientCapabilities.OwnedSubscriptions receives session_stream only for sessions in one of its timeline subscriptions and SubscribableSessionEvents only for kinds in one of its event subscriptions: connecting creates no timeline or event demand. Other sockets keep the broadcast delivery they were built for.
type clientSubscriptions struct {
	mu        sync.Mutex
	hub       *subscriptionHub
	client    *wsClient
	owned     bool
	timelines map[string]map[string]struct{} // subscription id -> session ids
	events    map[string]map[string]struct{} // subscription id -> event types
}

func (s *clientSubscriptions) attach(hub *subscriptionHub, c *wsClient) {
	s.mu.Lock()
	s.hub = hub
	s.client = c
	hub.addClient(c, s.owned, s.timelines, s.events)
	s.mu.Unlock()
}

func (s *clientSubscriptions) detach() {
	s.mu.Lock()
	if s.hub != nil {
		s.hub.removeClient(s.client, s.owned, s.timelines, s.events)
		s.hub = nil
		s.client = nil
	}
	s.mu.Unlock()
}

func (s *clientSubscriptions) setOwned(owned bool) {
	s.mu.Lock()
	prev := s.owned
	s.owned = owned
	if s.hub != nil {
		s.hub.setOwned(s.client, prev, owned, s.timelines, s.events)
	}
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
	if s.hub != nil && s.owned {
		s.hub.addTimelineSet(s.client, set)
	}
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
	if s.hub != nil && s.owned {
		s.hub.addEventSet(s.client, set)
	}
	s.mu.Unlock()
	return id
}

func (s *clientSubscriptions) release(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set, ok := s.timelines[id]; ok {
		delete(s.timelines, id)
		if s.hub != nil && s.owned {
			s.hub.removeTimelineSet(s.client, set)
		}
		return true
	}
	if set, ok := s.events[id]; ok {
		delete(s.events, id)
		if s.hub != nil && s.owned {
			s.hub.removeEventSet(s.client, set)
		}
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
	if !isSubscribableSessionEvent(eventType) {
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

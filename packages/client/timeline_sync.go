package client

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Subscription is a client-owned delivery subscription: session timelines or opt-in session events. The client restores it with the same membership when Connect runs again after a disconnect, so callers keep one handle across reconnects.
type Subscription struct {
	c       *Client
	localID string
}

type ownedSubscription struct {
	sessionIDs []string // timeline membership; nil for event subscriptions
	events     []string // event kinds; nil for timeline subscriptions
	serverID   string
}

var nextLocalSubscription atomic.Uint64

// ID returns the daemon's current id for the subscription, which changes when the client restores it after a reconnect.
func (s *Subscription) ID() string {
	s.c.mu.RLock()
	defer s.c.mu.RUnlock()
	if o := s.c.owned[s.localID]; o != nil {
		return o.serverID
	}
	return ""
}

// Release ends the subscription on the daemon and stops restoring it.
func (s *Subscription) Release(ctx context.Context) error {
	s.c.mu.Lock()
	o := s.c.owned[s.localID]
	delete(s.c.owned, s.localID)
	connected := s.c.connected
	s.c.mu.Unlock()
	if o == nil || !connected {
		return nil
	}
	return s.c.ReleaseSubscription(ctx, o.serverID)
}

// SubscribeTimelines attaches live session_stream delivery for sessionIDs. Cursors carry the caller's position per session; the response answers current or behind for each one, and current sessions come with their snapshot.
func (c *Client) SubscribeTimelines(ctx context.Context, sessionIDs []string, cursors map[string]protocol.TimelineCursor) (*Subscription, protocol.SetTimelineSubscriptionResponse, error) {
	var resp protocol.SetTimelineSubscriptionResponse
	ids := slices.Clone(sessionIDs)
	if ids == nil {
		ids = []string{}
	}
	if err := c.Call(ctx, protocol.MsgTimelineSetSubscriptionReq, protocol.SetTimelineSubscriptionRequest{SessionIDs: ids, Cursors: cursors}, &resp); err != nil {
		return nil, resp, err
	}
	return c.own(&ownedSubscription{sessionIDs: ids, serverID: resp.SubscriptionID}), resp, nil
}

// SubscribeSessionEvents opts the connection into the listed protocol.SubscribableSessionEvents.
func (c *Client) SubscribeSessionEvents(ctx context.Context, events []string) (*Subscription, error) {
	var resp protocol.SetSessionEventsSubscriptionResponse
	kinds := slices.Clone(events)
	if kinds == nil {
		kinds = []string{}
	}
	if err := c.Call(ctx, protocol.MsgSessionEventsSetSubscriptionReq, protocol.SetSessionEventsSubscriptionRequest{Events: kinds}, &resp); err != nil {
		return nil, err
	}
	return c.own(&ownedSubscription{events: kinds, serverID: resp.SubscriptionID}), nil
}

// ReleaseSubscription releases a daemon subscription id directly.
func (c *Client) ReleaseSubscription(ctx context.Context, subscriptionID string) error {
	return c.Call(ctx, protocol.MsgUnsubscribeReq, protocol.SubscriptionReleaseRequest{SubscriptionID: subscriptionID}, nil)
}

// ListTimelinePrompts lists a session's human prompts, oldest first.
func (c *Client) ListTimelinePrompts(ctx context.Context, sessionID string) (protocol.ListTimelinePromptsResponse, error) {
	var out protocol.ListTimelinePromptsResponse
	return out, c.Call(ctx, protocol.MsgTimelineListPromptsReq, protocol.ListTimelinePromptsRequest{SessionID: sessionID}, &out)
}

func (c *Client) own(o *ownedSubscription) *Subscription {
	localID := fmt.Sprintf("local-%d", nextLocalSubscription.Add(1))
	c.mu.Lock()
	if c.owned == nil {
		c.owned = make(map[string]*ownedSubscription)
	}
	c.owned[localID] = o
	c.mu.Unlock()
	return &Subscription{c: c, localID: localID}
}

// restoreSubscriptions re-creates every owned subscription on a fresh connection, since the daemon's subscriptions die with the socket.
func (c *Client) restoreSubscriptions(ctx context.Context) error {
	c.mu.RLock()
	pending := make(map[string]ownedSubscription, len(c.owned))
	for id, o := range c.owned {
		pending[id] = *o
	}
	c.mu.RUnlock()
	for localID, o := range pending {
		var serverID string
		if o.events != nil {
			var resp protocol.SetSessionEventsSubscriptionResponse
			if err := c.Call(ctx, protocol.MsgSessionEventsSetSubscriptionReq, protocol.SetSessionEventsSubscriptionRequest{Events: o.events}, &resp); err != nil {
				return err
			}
			serverID = resp.SubscriptionID
		} else {
			var resp protocol.SetTimelineSubscriptionResponse
			if err := c.Call(ctx, protocol.MsgTimelineSetSubscriptionReq, protocol.SetTimelineSubscriptionRequest{SessionIDs: o.sessionIDs}, &resp); err != nil {
				return err
			}
			serverID = resp.SubscriptionID
		}
		c.mu.Lock()
		if cur := c.owned[localID]; cur != nil {
			cur.serverID = serverID
		}
		c.mu.Unlock()
	}
	return nil
}

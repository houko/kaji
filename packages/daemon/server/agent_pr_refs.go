//go:build !js

package server

import (
	"context"
	"errors"
	"log"
	"reflect"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Agent PR refs link the change requests an agent's output mentions to that agent, as Cindy's session PR refs do. Each turn that finishes is scanned; a change request the agent opened itself is also subscribed so the agent hears about failing checks, reviews and conflicts. Linked change requests that no agent watches are polled through the shared per-host poller so their badge stays current.

func prRefPollKey(url string) string { return "ref:" + url }

// linkAgentPRRefs records the change requests mentioned in the agent's latest turn.
func (rt *changeRequestRuntime) linkAgentPRRefs(agentID string) {
	mentions, err := rt.d.agents.LastTurnChangeRequestMentions(agentID)
	if err != nil || len(mentions) == 0 {
		return
	}
	rt.refsMu.Lock()
	existing, err := rt.d.store.ListAgentPRRefs(agentID)
	if err != nil {
		rt.refsMu.Unlock()
		log.Printf("agent PR refs for %s: %v", agentID, err)
		return
	}
	byURL := make(map[string]protocol.AgentPRRef, len(existing))
	for _, r := range existing {
		byURL[r.URL] = r
	}
	changed := false
	var fresh []protocol.AgentPRRef
	for _, m := range mentions {
		origin := protocol.AgentPRRefMentioned
		if m.Created {
			origin = protocol.AgentPRRefCreated
		}
		ref, ok := byURL[m.Ref.URL]
		switch {
		case !ok:
			ref = protocol.AgentPRRef{AgentID: agentID, Origin: origin, FirstSeenAt: time.Now().UTC(), ChangeRequestRef: m.Ref}
			fresh = append(fresh, ref)
		case m.Created && ref.Origin != protocol.AgentPRRefCreated:
			ref.Origin = protocol.AgentPRRefCreated
		default:
			continue
		}
		if err := rt.d.store.SaveAgentPRRef(ref); err != nil {
			log.Printf("agent PR refs for %s: %v", agentID, err)
			continue
		}
		changed = true
		if m.Created {
			go rt.autoSubscribe(agentID, ref.URL)
		}
	}
	rt.refsMu.Unlock()
	if changed {
		rt.broadcastAgentPRRefs(agentID)
	}
	for _, ref := range fresh {
		go rt.readPRRef(ref.Forge, ref.URL)
	}
	rt.syncPRRefs()
}

// autoSubscribe makes an agent watch the change request it opened.
func (rt *changeRequestRuntime) autoSubscribe(agentID, url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if _, err := rt.watches.Subscribe(ctx, agentID, url); err != nil {
		log.Printf("auto-subscribe %s to %s: %v", agentID, url, err)
	}
}

// readPRRef reads one linked change request now, so a new badge does not wait for the next poll.
func (rt *changeRequestRuntime) readPRRef(forge, url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	snap, err := rt.d.git.ReadChangeRequest(ctx, forge, url)
	rt.applyPRRefStatus(url, snap.ChangeRequestStatus, err)
}

// applyPRRefStatus stores a read of a linked change request on every agent that links it and pushes the changed lists. A failed read keeps the last status and records the typed reason; a read that succeeded but exhausted the quota is not a failure.
func (rt *changeRequestRuntime) applyPRRefStatus(url string, st protocol.ChangeRequestStatus, readErr error) {
	rt.refsMu.Lock()
	refs, err := rt.d.store.ListAgentPRRefsByURL(url)
	if err != nil || len(refs) == 0 {
		rt.refsMu.Unlock()
		return
	}
	var changed []string
	now := time.Now().UTC()
	for _, ref := range refs {
		next := ref
		next.CheckedAt = &now
		var rl *git.RateLimitError
		switch {
		case st.State != "":
			cp := st
			next.Status = &cp
			next.Failure, next.FailureDetail = "", ""
		case readErr != nil && !errors.As(readErr, &rl):
			next.Failure, next.FailureDetail = git.ClassifyForgeError(readErr), readErr.Error()
		}
		if reflect.DeepEqual(next.Status, ref.Status) && next.Failure == ref.Failure && next.FailureDetail == ref.FailureDetail {
			continue
		}
		if err := rt.d.store.SaveAgentPRRef(next); err != nil {
			log.Printf("agent PR refs for %s: %v", ref.AgentID, err)
			continue
		}
		changed = append(changed, ref.AgentID)
	}
	rt.refsMu.Unlock()
	for _, agentID := range changed {
		rt.broadcastAgentPRRefs(agentID)
	}
	if st.State != "" && st.State != "open" {
		rt.syncPRRefs()
	}
}

// syncPRRefs polls every open change request linked to an active agent that no watch already polls, and stops polling the rest.
func (rt *changeRequestRuntime) syncPRRefs() {
	refs, err := rt.d.store.ListAgentPRRefs("")
	if err != nil {
		return
	}
	want := map[string]string{}
	for _, ref := range refs {
		if ref.Status != nil && ref.Status.State != "open" {
			continue
		}
		snap, ok := rt.d.agents.Get(ref.AgentID)
		if !ok || snap.Archived {
			continue
		}
		if !rt.watches.Watched(ref.URL) {
			want[ref.URL] = ref.Forge
		}
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, key := range rt.poller.Keys() {
		url, ok := strings.CutPrefix(key, "ref:")
		if _, keep := want[url]; ok && !keep {
			rt.poller.Unobserve(key, nil)
		}
	}
	for url, forge := range want {
		if rt.poller.Observed(prRefPollKey(url)) {
			continue
		}
		u, f := url, forge
		rt.poller.Observe(prRefPollKey(u), git.ChangeRequestHost(u), 0, func(ctx context.Context) error {
			snap, err := rt.d.git.ReadChangeRequest(ctx, f, u)
			rt.applyPRRefStatus(u, snap.ChangeRequestStatus, err)
			return err
		})
	}
}

// listAgentPRRefs returns an agent's linked change requests (every agent's for an empty id), never nil.
func (rt *changeRequestRuntime) listAgentPRRefs(agentID string) ([]protocol.AgentPRRef, error) {
	refs, err := rt.d.store.ListAgentPRRefs(agentID)
	if refs == nil {
		refs = []protocol.AgentPRRef{}
	}
	return refs, err
}

func (rt *changeRequestRuntime) broadcastAgentPRRefs(agentID string) {
	refs, err := rt.listAgentPRRefs(agentID)
	if err != nil {
		return
	}
	rt.d.broadcastSessionEvent(protocol.MsgAgentPRRefsEvent, protocol.AgentPRRefsUpdate{AgentID: agentID, Refs: refs})
}

// forgetAgentPRRefs drops a deleted agent's links.
func (rt *changeRequestRuntime) forgetAgentPRRefs(agentID string) {
	if err := rt.d.store.DeleteAgentPRRefs(agentID); err != nil {
		log.Printf("agent PR refs for %s: %v", agentID, err)
		return
	}
	rt.syncPRRefs()
}

// onAgentStream scans every turn that ends (completed, failed or canceled, sub-agents included) for change request URLs.
func (rt *changeRequestRuntime) onAgentStream(ev protocol.AgentStreamEvent) {
	switch ev.Type {
	case protocol.StreamTurnCompleted, protocol.StreamTurnFailed, protocol.StreamTurnCanceled:
		go rt.linkAgentPRRefs(ev.AgentID)
	}
}

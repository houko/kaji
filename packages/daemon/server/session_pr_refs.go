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
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/session/prwatch"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Session PR refs link the change requests a session's output mentions to that session, as Cindy's session PR refs do. Each turn that finishes is scanned; a change request the session opened itself is also subscribed so the session hears about failing checks, reviews and conflicts. Linked change requests that no session watches are polled through the shared per-host poller so their badge stays current.

func prRefPollKey(url string) string { return "ref:" + url }

// linkSessionPRRefs records the change requests mentioned in the session's latest turn.
func (rt *changeRequestRuntime) linkSessionPRRefs(sessionID string) {
	if mentions, err := rt.d.sessions.LastTurnChangeRequestMentions(sessionID); err == nil {
		rt.linkChangeRequests(sessionID, mentions)
	}
}

// followOpenedChangeRequest links the change request a user opened from a workspace to the session that was open in it, as if the session had opened it.
func (rt *changeRequestRuntime) followOpenedChangeRequest(sessionID, url string) {
	ref, ok := protocol.ParseChangeRequestURL(url)
	if _, found := rt.d.sessions.Get(sessionID); !ok || !found {
		return
	}
	rt.linkChangeRequests(sessionID, []session.ChangeRequestMention{{Ref: ref, Created: true}})
}

func (rt *changeRequestRuntime) linkChangeRequests(sessionID string, mentions []session.ChangeRequestMention) {
	if len(mentions) == 0 {
		return
	}
	rt.refsMu.Lock()
	existing, err := rt.d.store.ListSessionPRRefs(sessionID)
	if err != nil {
		rt.refsMu.Unlock()
		log.Printf("session PR refs for %s: %v", sessionID, err)
		return
	}
	byURL := make(map[string]protocol.SessionPRRef, len(existing))
	for _, r := range existing {
		byURL[r.URL] = r
	}
	changed := false
	var fresh []protocol.SessionPRRef
	for _, m := range mentions {
		origin := protocol.SessionPRRefMentioned
		if m.Created {
			origin = protocol.SessionPRRefCreated
		}
		ref, ok := byURL[m.Ref.URL]
		switch {
		case !ok:
			ref = protocol.SessionPRRef{SessionID: sessionID, Origin: origin, FirstSeenAt: time.Now().UTC(), ChangeRequestRef: m.Ref}
			fresh = append(fresh, ref)
		case m.Created && ref.Origin != protocol.SessionPRRefCreated:
			ref.Origin = protocol.SessionPRRefCreated
		default:
			continue
		}
		if err := rt.d.store.SaveSessionPRRef(ref); err != nil {
			log.Printf("session PR refs for %s: %v", sessionID, err)
			continue
		}
		changed = true
		if m.Created {
			go rt.autoSubscribe(sessionID, ref.URL)
		}
	}
	rt.refsMu.Unlock()
	if changed {
		rt.broadcastSessionPRRefs(sessionID)
	}
	for _, ref := range fresh {
		go rt.readPRRef(ref.Forge, ref.URL)
	}
	rt.syncPRRefs()
}

// autoSubscribe makes a session watch the change request it opened.
func (rt *changeRequestRuntime) autoSubscribe(sessionID, url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := rt.watches.SubscribeOwn(ctx, sessionID, url); err != nil {
		log.Printf("auto-subscribe %s to %s: %v", sessionID, url, err)
	}
}

// readPRRef reads one linked change request now, so a new badge does not wait for the next poll.
func (rt *changeRequestRuntime) readPRRef(forge, url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	snap, err := rt.d.git.ReadChangeRequest(ctx, forge, url)
	rt.applyPRRefStatus(url, snap.ChangeRequestStatus, err)
}

// applyPRRefStatus stores a read of a linked change request on every session that links it and pushes the changed lists. A failed read keeps the last status and records the typed reason; a read that succeeded but exhausted the quota is not a failure.
func (rt *changeRequestRuntime) applyPRRefStatus(url string, st protocol.ChangeRequestStatus, readErr error) {
	rt.refsMu.Lock()
	refs, err := rt.d.store.ListSessionPRRefsByURL(url)
	if err != nil || len(refs) == 0 {
		rt.refsMu.Unlock()
		return
	}
	var changed []string
	mergedFor := ""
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
		if err := rt.d.store.SaveSessionPRRef(next); err != nil {
			log.Printf("session PR refs for %s: %v", ref.SessionID, err)
			continue
		}
		changed = append(changed, ref.SessionID)
		wasMerged := ref.Status != nil && ref.Status.State == protocol.PRChangeMerged
		if mergedFor == "" && !wasMerged && st.State == protocol.PRChangeMerged && ref.Origin == protocol.SessionPRRefCreated {
			mergedFor = ref.SessionID
		}
	}
	rt.refsMu.Unlock()
	for _, sessionID := range changed {
		rt.broadcastSessionPRRefs(sessionID)
	}
	if ref, ok := protocol.ParseChangeRequestURL(url); ok && mergedFor != "" {
		if snap, found := rt.d.sessions.Get(mergedFor); found {
			rt.d.pulls.sessionMerged(snap, ref)
		}
	}
	if st.State != "" && st.State != "open" {
		rt.syncPRRefs()
	}
}

// noteMerged records that the change request at url was merged, for a reader that saw it before the poller did.
func (rt *changeRequestRuntime) noteMerged(url string) {
	ref, ok := protocol.ParseChangeRequestURL(url)
	if !ok {
		return
	}
	refs, err := rt.d.store.ListSessionPRRefsByURL(ref.URL)
	if err != nil || len(refs) == 0 {
		return
	}
	var st protocol.ChangeRequestStatus
	if refs[0].Status != nil {
		st = *refs[0].Status
	}
	st.State = protocol.PRChangeMerged
	rt.applyPRRefStatus(ref.URL, st, nil)
}

// lateMergeWindow is how long a change request is followed for the task ledger after its session was archived, or until its merge commit is known.
const lateMergeWindow = 30 * 24 * time.Hour

// syncPRRefs polls every open change request linked to an active session that no watch already polls, and stops polling the rest. One that a session opened is followed for lateMergeWindow past the end of the session, because work is often merged after that.
func (rt *changeRequestRuntime) syncPRRefs() {
	refs, err := rt.d.store.ListSessionPRRefs("")
	if err != nil {
		return
	}
	want := map[string]string{}
	for _, ref := range refs {
		late := ref.Origin == protocol.SessionPRRefCreated && time.Since(ref.FirstSeenAt) < lateMergeWindow
		if st := ref.Status; st != nil && st.State != "open" && !(late && st.State == protocol.PRChangeMerged && st.MergeCommit == "") {
			continue
		}
		snap, ok := rt.d.sessions.Get(ref.SessionID)
		if !ok || snap.Archived && !late {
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

// listSessionPRRefs returns a session's linked change requests (every session's for an empty id), never nil.
func (rt *changeRequestRuntime) listSessionPRRefs(sessionID string) ([]protocol.SessionPRRef, error) {
	refs, err := rt.d.store.ListSessionPRRefs(sessionID)
	if refs == nil {
		refs = []protocol.SessionPRRef{}
	}
	return refs, err
}

func (rt *changeRequestRuntime) broadcastSessionPRRefs(sessionID string) {
	refs, err := rt.listSessionPRRefs(sessionID)
	if err != nil {
		return
	}
	rt.d.tasks.touch(sessionID)
	rt.d.broadcastSessionEvent(protocol.MsgSessionPRRefsEvent, protocol.SessionPRRefsUpdate{SessionID: sessionID, Refs: refs})
}

// forgetSessionPRRefs drops a deleted session's links.
func (rt *changeRequestRuntime) forgetSessionPRRefs(sessionID string) {
	if err := rt.d.store.DeleteSessionPRRefs(sessionID); err != nil {
		log.Printf("session PR refs for %s: %v", sessionID, err)
		return
	}
	rt.syncPRRefs()
}

// onSessionStream scans every turn that ends (completed, failed or canceled, sub-agents included) for change request URLs.
func (rt *changeRequestRuntime) onSessionStream(ev protocol.SessionStreamEvent) {
	switch ev.Type {
	case protocol.StreamTurnCompleted, protocol.StreamTurnFailed, protocol.StreamTurnCanceled:
		go rt.linkSessionPRRefs(ev.SessionID)
	case protocol.StreamTimeline:
		if ev.Row != nil && ev.Row.Item.Type == protocol.TimelineUserMessage && !prwatch.IsDigest(ev.Row.Item.Text) {
			go rt.watches.UserWrote(ev.SessionID)
		}
	}
}

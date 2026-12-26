package state

import (
	"cmp"
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// testNotificationID names the sample notification Settings > Notifications sends.
const testNotificationID = "kaji:test-notification"

// --- Retirement (Cindy's notification reconciliation) ---

// retireNotifications compares the attention each notification may still show (live, by notification ID: the session's attention kind or the terminal's attention reason, "" for none) with the current sessions and terminals, and returns the IDs whose attention has gone or changed, read or answered on any client, with the next live map. A change of kind counts, as an answered permission whose session then finishes may never be seen without attention in between; a new notification of the new kind replaces the retired one. With reconcile, the first full list of sessions also retires every settled session's notification, so one an earlier run left behind goes once the app learns its session is settled; later new sessions never do, as one may notify in the same frame it first shows. Terminals are listed per workspace, so one missing from the list keeps its entry until it shows again.
func retireNotifications(live map[string]string, sessions []protocol.SessionSnapshot, terminals []protocol.TerminalInfo, reconcile bool) ([]string, map[string]string) {
	next := make(map[string]string, len(sessions)+len(terminals))
	var retired []string
	for _, a := range sessions {
		id := protocol.SessionNotificationID(a.ID)
		kind := ""
		if a.AttentionRequired && !a.Archived {
			kind = cmp.Or(protocol.AttentionKind(a.AttentionReason), a.AttentionReason)
		}
		if was, seen := live[id]; was != "" && was != kind || reconcile && !seen && kind == "" {
			retired = append(retired, id)
		}
		next[id] = kind
	}
	listed := make(map[string]bool, len(terminals))
	for _, t := range terminals {
		id := protocol.TerminalNotificationID(t.WorkspaceID, t.ID)
		listed[id] = true
		reason := ""
		if t.Activity != nil {
			reason = t.Activity.AttentionReason
		}
		if was := live[id]; was != "" && was != reason {
			retired = append(retired, id)
		}
		next[id] = reason
	}
	for id, was := range live {
		if _, ok := next[id]; ok {
			continue
		}
		switch {
		case strings.HasPrefix(id, "session:"):
			// The session was deleted or archived out of the list.
			if was != "" {
				retired = append(retired, id)
			}
		case !listed[id]:
			next[id] = was
		}
	}
	sort.Strings(retired)
	return retired, next
}

// initNotificationRetirement closes the OS notification and the in-app toast of every session and terminal whose attention clears, wherever it was answered or read.
func (s *AppState) initNotificationRetirement(cx *core.Scope) {
	type liveEntry struct {
		kind string
		gen  uint64
	}
	liveSessions := make(map[string]liveEntry)
	liveTerms := make(map[string]string)
	var gen uint64
	reconciled := false
	var lastSessionsPtr uintptr
	var lastSessionsLen int
	var lastUpsertSeq uint64
	cx.Effect(func() {
		sessions, terminals := s.Sessions.Get(), s.Terminals.Get()
		cx.Untrack(func() {
			sPtr := sliceDataPtr(sessions)
			delta := &s.lastSessionUpsert
			if reconciled && len(terminals) == 0 && len(liveTerms) == 0 &&
				delta.seq == lastUpsertSeq+1 &&
				sPtr == lastSessionsPtr && len(sessions) == lastSessionsLen &&
				sPtr == delta.listPtr && len(sessions) == delta.listLen {
				lastUpsertSeq = delta.seq
				if delta.prevRetireKind != delta.newRetireKind {
					prev := liveSessions[delta.id]
					if prev.kind != "" && prev.kind != delta.newRetireKind {
						id := protocol.SessionNotificationID(delta.id)
						cx.CloseNotification(id)
						s.Toasts.Dismiss(id)
						delete(s.permissionActions, id)
					}
					liveSessions[delta.id] = liveEntry{kind: delta.newRetireKind, gen: gen}
				}
				return
			}
			reconcile := !reconciled && len(sessions) > 0
			reconciled = reconciled || reconcile
			gen++
			var retired []string
			matched := 0
			for i := range sessions {
				a := &sessions[i]
				kind := ""
				if a.AttentionRequired && !a.Archived {
					kind = cmp.Or(protocol.AttentionKind(a.AttentionReason), a.AttentionReason)
				}
				prev, seen := liveSessions[a.ID]
				if seen {
					matched++
				}
				if (prev.kind != "" && prev.kind != kind) || (reconcile && !seen && kind == "") {
					retired = append(retired, protocol.SessionNotificationID(a.ID))
				}
				liveSessions[a.ID] = liveEntry{kind: kind, gen: gen}
			}
			if matched < len(liveSessions) {
				for id, prev := range liveSessions {
					if prev.gen == gen {
						continue
					}
					if prev.kind != "" {
						retired = append(retired, protocol.SessionNotificationID(id))
					}
					delete(liveSessions, id)
				}
			}
			lastSessionsPtr = sPtr
			lastSessionsLen = len(sessions)
			lastUpsertSeq = delta.seq
			if len(terminals) > 0 {
				for i := range terminals {
					t := &terminals[i]
					id := protocol.TerminalNotificationID(t.WorkspaceID, t.ID)
					reason := ""
					if t.Activity != nil {
						reason = t.Activity.AttentionReason
					}
					if was := liveTerms[id]; was != "" && was != reason {
						retired = append(retired, id)
					}
					liveTerms[id] = reason
				}
			}
			if len(retired) > 1 {
				sort.Strings(retired)
			}
			for _, id := range retired {
				cx.CloseNotification(id)
				s.Toasts.Dismiss(id)
				delete(s.permissionActions, id)
			}
		})
	})
}

// initBadge keeps the count on the app's icon (the Dock's on macOS) at the number of workspaces that wait on the user to act (HomeState.Waiting), setting it only when the number changes.
func (s *AppState) initBadge(cx *core.Scope) {
	last := -1
	cx.Effect(func() {
		n := s.Home.waitingCount()
		cx.Untrack(func() {
			if n != last {
				last = n
				cx.SetBadge(n)
			}
		})
	})
}

// --- Delivery and sound ---

// showNotification shows n once the system lets the app notify, asking the first time a notification is due, and answers done (when set) with whether the system showed it. A built-in sound plays with the notification, from the app's resources, where the platform plays the app's own sounds; a sound file the user picked, or a built-in one elsewhere, the app plays itself (AppPlaysNotificationSound) as the notification goes out silent.
func (s *AppState) showNotification(n core.Notification, done func(shown bool)) {
	cx := s.Scope
	prefs := s.NotificationPreferences()
	sound := core.Untracked(cx, s.NotificationSound.Get)
	ownSound := sound && core.Untracked(cx, func() bool { return s.AppPlaysNotificationSound(prefs.Sound) })
	n.Silent = !sound || ownSound
	if sound && !ownSound && protocol.NotificationSoundIsBuiltin(prefs.Sound) {
		n.Sound = core.NotificationSound{File: notificationSoundFile(prefs.Sound)}
	}
	answer := func(shown bool) {
		if shown && ownSound {
			s.PlayNotificationSound(prefs, nil)
		}
		if done != nil {
			done(shown)
		}
	}
	show := func() {
		if err := cx.ShowNotification(n, answer); err != nil {
			answer(false)
		}
	}
	cx.NotificationPermission(func(p core.NotificationPermission) {
		switch p {
		case core.NotificationsGranted:
			show()
		case core.NotificationsNotAsked:
			cx.RequestNotificationPermission(func(p core.NotificationPermission) {
				if p == core.NotificationsGranted {
					show()
				} else if done != nil {
					done(false)
				}
			})
		default:
			if done != nil {
				done(false)
			}
		}
	})
}

// SendTestNotification shows a sample notification the way session notifications show, with the chosen sound, and answers done with whether the system showed it.
func (s *AppState) SendTestNotification(done func(shown bool)) {
	cx := s.Scope
	s.showNotification(core.Notification{
		ID:    testNotificationID,
		Title: locales.NotifyTestTitle(cx),
		Body:  locales.NotifyTestBody(cx),
	}, done)
}

// notificationSoundFile is where a built-in sound lies under resources/, for the notification to play it: the WAV builtinNotificationSound makes.
func notificationSoundFile(id string) string { return "sounds/" + id + ".wav" }

// AppPlaysNotificationSound reports whether the app plays sound itself, at the preferences' volume, rather than the notification: for a sound file the user picked, which is not among the app's resources, and for a built-in sound where the platform plays none of the app's own (Env.CanNotificationSound). The system sound is the notification's (tracked).
func (s *AppState) AppPlaysNotificationSound(sound string) bool {
	switch {
	case sound == protocol.NotificationSoundSystem:
		return false
	case protocol.NotificationSoundIsBuiltin(sound):
		return !s.Scope.Env().CanNotificationSound()
	}
	return true
}

// notificationSound is the app's own notification sound, decoded once and kept while the preference names it.
type notificationSound struct {
	key   string
	sound *audio.Sound
}

// PlayNotificationSound plays the preferences' built-in or file sound at their volume; the system sound and a zero volume play nothing here. done, when set, gets the load error, if any.
func (s *AppState) PlayNotificationSound(p protocol.NotificationPreferences, done func(error)) {
	finish := func(err error) {
		if done != nil {
			done(err)
		}
	}
	if p.Sound == protocol.NotificationSoundSystem || p.Volume <= 0 {
		finish(nil)
		return
	}
	// audio.Voice treats a zero volume as full volume, so a muted sound never reaches Play.
	voice := audio.Voice{Volume: float32(p.Volume)}
	ns := s.notifySound
	if ns.sound != nil && ns.key == p.Sound {
		ns.sound.Play(voice)
		finish(nil)
		return
	}
	src := audio.Source{URI: p.Sound}
	if protocol.NotificationSoundIsBuiltin(p.Sound) {
		src = audio.Source{Data: builtinNotificationSound(p.Sound)}
	}
	key := p.Sound
	audio.LoadSound(s.Scope, src, func(snd *audio.Sound, err error) {
		if err != nil {
			finish(err)
			return
		}
		if ns.sound != nil {
			ns.sound.Close()
		}
		ns.key, ns.sound = key, snd
		snd.Play(voice)
		finish(nil)
	})
}

// builtinNotificationSound synthesizes a built-in sound as 16-bit mono WAV: a two-note chime, a bell with its overtones, or a short falling pop. resources/sounds holds the same WAVs for the notification to play (notificationSoundFile).
func builtinNotificationSound(id string) []byte {
	type tone struct{ start, dur, freq, gain, sweep float64 }
	var tones []tone
	switch id {
	case protocol.NotificationSoundChime:
		tones = []tone{{0, 0.35, 880, 0.45, 0}, {0.12, 0.5, 1318.5, 0.4, 0}}
	case protocol.NotificationSoundBell:
		tones = []tone{{0, 0.9, 660, 0.45, 0}, {0, 0.6, 1320, 0.18, 0}, {0, 0.4, 1980, 0.08, 0}}
	default:
		tones = []tone{{0, 0.09, 620, 0.6, 0.5}}
	}
	const rate = 44100
	length := 0.0
	for _, t := range tones {
		length = math.Max(length, t.start+t.dur)
	}
	mix := make([]float64, int(length*rate)+1)
	for _, t := range tones {
		first := int(t.start * rate)
		n := int(t.dur * rate)
		phase := 0.0
		for i := 0; i < n && first+i < len(mix); i++ {
			at := float64(i) / rate
			env := math.Exp(-5 * at / t.dur)
			if attack := 0.005; at < attack {
				env *= at / attack
			}
			freq := t.freq * (1 - t.sweep*at/t.dur)
			phase += 2 * math.Pi * freq / rate
			mix[first+i] += t.gain * env * math.Sin(phase)
		}
	}
	samples := make([]int16, len(mix))
	for i, v := range mix {
		samples[i] = int16(math.Max(-1, math.Min(1, v)) * 32767)
	}
	return encodeWAVPCM16(samples, rate)
}

// --- Actionable attention (Cindy's notification actions) ---

// permissionAction is the permission request a notification's buttons answer.
type permissionAction struct {
	sessionID string
	action    protocol.NotificationAction
}

// offerPermissionActions offers Allow once and Deny for a session's one permission request that n is about: as n's buttons where the platform shows them, else on an in-app toast that stays until the attention retires.
func (s *AppState) offerPermissionActions(ev protocol.SessionAttentionEvent, n *core.Notification) {
	act := ev.Notification.Action
	if act == nil || act.Kind != protocol.NotificationActionPermission || act.RequestID == "" {
		return
	}
	cx := s.Scope
	if s.permissionActions == nil {
		s.permissionActions = map[string]permissionAction{}
	}
	s.permissionActions[n.ID] = permissionAction{sessionID: ev.SessionID, action: *act}
	if core.Untracked(cx, cx.Env().CanNotificationActions) {
		n.Actions = []core.NotificationAction{
			{ID: string(protocol.PermissionAllowOnce), Title: locales.PermissionAllowOnce(cx)},
			{ID: string(protocol.PermissionDeny), Title: locales.PermissionDeny(cx), Destructive: true},
		}
		return
	}
	if s.CompactLayout.GetUntracked() {
		// 手机的控制室和首页本来就把等待授权的员工排在最前面，标签栏上也有圆点，再弹一条只会挡住它们。
		return
	}
	id, sessionID := n.ID, ev.SessionID
	decide := func(dec protocol.PermissionDecision) func() {
		return func() {
			s.Toasts.Dismiss(id)
			s.AnswerNotificationAction(core.NotificationResponse{NotificationID: id, ActionID: string(dec)}, false)
		}
	}
	s.Toasts.Show(ui.ToastContent{
		ID:          id,
		Type:        ui.ToastWarning,
		Title:       n.Title,
		Description: n.Body,
		Duration:    -1,
		Trailing: core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
			Children: []core.Node{
				ui.Button{
					TestID:   "notify-action-deny",
					TextFunc: func() string { return locales.PermissionDeny(cx) },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress:  decide(protocol.PermissionDeny),
				},
				ui.Button{
					TestID:   "notify-action-allow",
					TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
					Icon:     lucide.Check,
					Variant:  ui.ButtonPrimary,
					Size:     ui.SizeSmall,
					OnPress:  decide(protocol.PermissionAllowOnce),
				},
			},
		},
		OnPress: func() { s.OpenSession(sessionID) },
	})
}

// AnswerNotificationAction does what the user chose on a notification: it answers the permission request that Allow once or Deny names, when this window showed the notification, or replies to the session. main is set for the main window, which also takes the replies of windows that are gone.
func (s *AppState) AnswerNotificationAction(r core.NotificationResponse, main bool) {
	if s.answerNotificationReply(r, main) {
		return
	}
	dec := protocol.PermissionDecision(r.ActionID)
	pa, ok := s.permissionActions[r.NotificationID]
	if !ok || dec != protocol.PermissionAllowOnce && dec != protocol.PermissionDeny {
		return
	}
	delete(s.permissionActions, r.NotificationID)
	s.AnswerNotificationPermission(pa.sessionID, pa.action, dec)
}

// notificationPermissionStillMatches reports whether a notification's permission decision may still go through: the request it names still waits on the session, and for an allow it is the session's only pending request and shows exactly the operation the notification showed, so a stale or tampered notification never allows something the user did not read.
func notificationPermissionStillMatches(a protocol.SessionSnapshot, act protocol.NotificationAction, dec protocol.PermissionDecision) bool {
	for _, p := range a.PendingPermissions {
		if p.ID != act.RequestID {
			continue
		}
		if dec == protocol.PermissionDeny {
			return true
		}
		return len(a.PendingPermissions)+len(a.PendingQuestions) == 1 && protocol.PermissionOperationText(p) == act.OperationText
	}
	return false
}

// AnswerNotificationPermission answers a permission from its notification: it re-reads the session from the daemon and decides only when the request still matches what the notification showed, sending the request ID so a request already answered elsewhere is not affected (the first decision wins).
func (s *AppState) AnswerNotificationPermission(sessionID string, act protocol.NotificationAction, dec protocol.PermissionDecision) {
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.NotifyActionNotDelivered(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		a, err := cl.GetSession(ctx, sessionID)
		s.Scope.Post(func() {
			switch {
			case err != nil:
				s.NotifyError(locales.NotifyActionNotDelivered(s.Scope))
			case !notificationPermissionStillMatches(a, act, dec):
				s.NotifyError(locales.NotifyActionStale(s.Scope))
			default:
				s.ResolvePermission(sessionID, act.RequestID, dec)
			}
		})
	}()
}

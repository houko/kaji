package state

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"maps"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// livePressDeadline bounds an answer, reconnecting included; the system gives an app it woke for a press about 30 seconds.
	livePressDeadline = 15 * time.Second
	// liveWindowWait is how long a press waits for the app's window, which a press that starts the app has none of yet.
	liveWindowWait = 5 * time.Second
	// liveSettleWait is how long an answer waits for the activity to show its outcome.
	liveSettleWait = 2 * time.Second
)

// livePhase is where an answer given on the activity stands.
type livePhase int

const (
	liveIdle livePhase = iota
	// liveSending is an answer on its way: the activity offers no second one.
	liveSending
	// liveUnconfirmed is an answer the computer did not confirm. The activity says so until the app opens or the request goes.
	liveUnconfirmed
)

// livePress is what a button of the activity carries: the exact request it answers and what the user read, as the lists may have moved on by the time it is pressed.
type livePress struct {
	Allow                       bool
	Server, Session, Permission string
	// Asked is when the request was made, in Unix nanoseconds, and Operation the digest of the command shown.
	Asked     int64
	Operation string
	// Lang is the app's language, for a press that starts the app without its settings.
	Lang string
}

// encodeLivePress writes p as an action's ID. The activity repeats it for each place it shows in, within 4 KB, so it is a path rather than JSON.
func encodeLivePress(p livePress) string {
	decision := "deny"
	if p.Allow {
		decision = "allow"
	}
	parts := []string{decision, p.Server, p.Session, p.Permission, strconv.FormatInt(p.Asked, 36), p.Operation, p.Lang}
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func parseLivePress(id string) (livePress, bool) {
	parts := strings.Split(id, "/")
	if len(parts) != 7 || parts[0] != "allow" && parts[0] != "deny" {
		return livePress{}, false
	}
	for i := range parts {
		var err error
		if parts[i], err = url.PathUnescape(parts[i]); err != nil || parts[i] == "" && i < 6 {
			return livePress{}, false
		}
	}
	asked, err := strconv.ParseInt(parts[4], 36, 64)
	return livePress{Allow: parts[0] == "allow", Server: parts[1], Session: parts[2], Permission: parts[3], Asked: asked, Operation: parts[5], Lang: parts[6]}, err == nil
}

func liveDigest(op string) string {
	sum := sha256.Sum256([]byte(op))
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

func livePermissionKey(server, session, permission string) string {
	return server + "/" + session + "/" + permission
}

// matches reports whether a, read from its computer after the press, still asks what the button showed. Allow once also needs it to be the only request, as the button was offered for it alone.
func (p livePress) matches(a protocol.SessionSnapshot) bool {
	if a.ID != p.Session {
		return false
	}
	for _, r := range a.PendingPermissions {
		if r.ID != p.Permission || r.CreatedAt.UnixNano() != p.Asked || liveDigest(protocol.PermissionOperationText(r)) != p.Operation {
			continue
		}
		return !p.Allow || len(a.PendingPermissions)+len(a.PendingQuestions) == 1
	}
	return false
}

// liveWindow is the state a press reaches; widget.OnAction is set before there is a window.
var liveWindow struct {
	sync.Mutex
	live *LiveState
}

func registerLive(l *LiveState) {
	liveWindow.Lock()
	liveWindow.live = l
	liveWindow.Unlock()
}

func unregisterLive(l *LiveState) {
	liveWindow.Lock()
	if liveWindow.live == l {
		liveWindow.live = nil
	}
	liveWindow.Unlock()
}

// HandleLivePress answers the permission a button of the Live Activity names; main gives it to widget.OnAction. On iOS it returns once the answer is settled, as the system may suspend the app then.
func HandleLivePress(press widget.ActivityPress) {
	if press.Activity == nil || press.Activity.Kind() != LiveActivityKind {
		return
	}
	p, ok := parseLivePress(press.Action)
	if !ok {
		return
	}
	if runtime.GOOS == "android" {
		// Android calls from the goroutine that runs the views.
		go answerLivePress(press.Activity, p)
		return
	}
	answerLivePress(press.Activity, p)
}

func answerLivePress(activity *widget.Activity, p livePress) {
	for deadline := time.Now().Add(liveWindowWait); ; time.Sleep(50 * time.Millisecond) {
		liveWindow.Lock()
		l := liveWindow.live
		liveWindow.Unlock()
		if l != nil {
			l.answer(p)
			return
		}
		if time.Now().After(deadline) {
			break
		}
	}
	// The system started the app for the press without a window, where it has neither the computer's address nor its credential: say so, and let the tap open the request.
	_ = activity.Update(widget.ActivityContent{
		Title: "Kaji", Body: locales.In(p.Lang).LiveUnconfirmed(), Symbol: "exclamationmark.triangle.fill", Tint: liveColor(AttentionFailed),
		URL: BuildSessionDeepLink(p.Server, p.Session), Stale: time.Now().Add(liveStale),
	})
}

// onUI runs fn on the UI goroutine and waits for it, false when ctx ends first.
func (l *LiveState) onUI(ctx context.Context, fn func()) bool {
	done := make(chan struct{})
	l.app.Scope.Post(func() {
		defer close(done)
		if ctx.Err() == nil {
			fn()
		}
	})
	select {
	case <-done:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (l *LiveState) setPhase(key string, phase livePhase) {
	l.answers.Update(func(m map[string]livePhase) map[string]livePhase {
		next := maps.Clone(m)
		if next == nil {
			next = map[string]livePhase{}
		}
		if phase == liveIdle {
			delete(next, key)
		} else {
			next[key] = phase
		}
		return next
	})
}

// clearUnconfirmed forgets the answers no computer confirmed, once the user sees the request in the app.
func (l *LiveState) clearUnconfirmed() {
	for key, phase := range l.answers.GetUntracked() {
		if phase == liveUnconfirmed {
			l.setPhase(key, liveIdle)
		}
	}
}

// answer sends p's decision to the computer that runs the session, once it has read there that the request is still the one the user saw. It returns when the activity shows the outcome.
func (l *LiveState) answer(p livePress) {
	ctx, cancel := context.WithTimeout(context.Background(), livePressDeadline)
	defer cancel()
	key := livePermissionKey(p.Server, p.Session, p.Permission)
	if l.begin(ctx, key) {
		l.settle(key, l.deliver(ctx, p))
	}
}

// begin marks the request key as being answered, false when it is already or ctx ended first.
func (l *LiveState) begin(ctx context.Context, key string) bool {
	first := false
	if !l.onUI(ctx, func() {
		if first = l.answers.GetUntracked()[key] != liveSending; first {
			l.setPhase(key, liveSending)
		}
	}) {
		// The mark may have been set just as ctx ended.
		l.app.Scope.Post(func() {
			if first {
				l.setPhase(key, liveIdle)
			}
		})
		return false
	}
	return first
}

// settle shows what became of the answer to key, and waits liveSettleWait for it. It shows however late the UI goroutine gets to it: the request would otherwise stay on its way for good.
func (l *LiveState) settle(key string, phase livePhase) {
	done := make(chan struct{})
	l.app.Scope.Post(func() {
		defer close(done)
		l.setPhase(key, phase)
		if phase == liveUnconfirmed && l.app.Scope.Env().Lifecycle() != core.LifecycleBackground {
			// Kaji is open already, or the shade covers it, so nothing opens it to clear this.
			l.app.Scope.AfterFunc(liveRefresh, func() {
				if l.app.Scope.Env().Lifecycle() != core.LifecycleBackground {
					l.clearUnconfirmed()
				}
			})
		}
	})
	select {
	case <-done:
	case <-time.After(liveSettleWait):
	}
}

// deliver returns liveIdle when the computer took the decision, or when it no longer asks what the user saw and the lists say what it asks now, and liveUnconfirmed when it could not be reached or did not confirm.
func (l *LiveState) deliver(ctx context.Context, p livePress) livePhase {
	s := l.app
	dialed := false
	for {
		var target liveTarget
		if !l.onUI(ctx, func() { target = l.target(p.Server) }) {
			return liveUnconfirmed
		}
		if target.call != nil {
			var a protocol.SessionSnapshot
			read, cancel := context.WithTimeout(ctx, 4*time.Second)
			err := target.call(read, protocol.MsgFetchSessionReq, map[string]string{"sessionId": p.Session}, &a)
			cancel()
			if err == nil {
				if !p.matches(a) {
					l.onUI(ctx, func() { target.apply(a) })
					return liveIdle
				}
				return l.decide(ctx, target, p)
			}
		}
		if !dialed && target.active {
			// A suspended app comes back with a dead connection, whether it knows it yet or not.
			dialed = true
			l.onUI(ctx, s.Reconnect)
		}
		select {
		case <-ctx.Done():
			return liveUnconfirmed
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// decide sends the decision once: a lost reply is not sent again, as the computer may have taken it.
func (l *LiveState) decide(ctx context.Context, target liveTarget, p livePress) livePhase {
	dec := protocol.PermissionDeny
	if p.Allow {
		dec = protocol.PermissionAllowOnce
	}
	if target.call(ctx, protocol.MsgPermissionRespReq, protocol.PermissionResponseRequest{SessionID: p.Session, PermissionID: p.Permission, Decision: dec}, nil) != nil {
		return liveUnconfirmed
	}
	var a protocol.SessionSnapshot
	if target.call(ctx, protocol.MsgFetchSessionReq, map[string]string{"sessionId": p.Session}, &a) == nil {
		l.onUI(ctx, func() { target.apply(a) })
	}
	return liveIdle
}

// liveTarget is how a press reaches the computer it is for.
type liveTarget struct {
	// call is nil while the computer is not connected.
	call func(ctx context.Context, msgType string, req, out any) error
	// apply puts a session read from the computer in the lists.
	apply func(a protocol.SessionSnapshot)
	// active is set for the computer the app shows, which it can dial again; the others reconnect by themselves.
	active bool
}

// currentSession reports whether a, read from its computer, is not older than the one listed. The computer may have pushed the turn's end before the reply to a read made during the turn is applied, and nothing would correct the list after that.
func currentSession(list []protocol.SessionSnapshot, a protocol.SessionSnapshot) bool {
	i := slices.IndexFunc(list, func(x protocol.SessionSnapshot) bool { return x.ID == a.ID })
	return i < 0 || list[i].Sequence <= a.Sequence
}

// target finds the computer with server ID server among the active one and the remote ones. It runs on the UI goroutine.
func (l *LiveState) target(server string) liveTarget {
	s := l.app
	for _, h := range s.RemoteSessions.GetUntracked() {
		if h.ServerID != server || h.Status == RemoteOffline || server == s.ServerInfo.GetUntracked().ServerID {
			continue
		}
		return liveTarget{
			call: func(ctx context.Context, msgType string, req, out any) error {
				return s.callRemoteHost(ctx, h, msgType, req, out)
			},
			apply: func(a protocol.SessionSnapshot) {
				s.updateRemoteHost(h.ID, func(rh *RemoteHost) {
					if !currentSession(rh.Sessions, a) {
						return
					}
					next := append([]protocol.SessionSnapshot(nil), rh.Sessions...)
					for i := range next {
						if next[i].ID == a.ID {
							next[i] = a
						}
					}
					rh.Sessions = next
				})
			},
		}
	}
	t := liveTarget{active: s.ServerInfo.GetUntracked().ServerID == server || s.ActiveHostID.GetUntracked() == server, apply: func(a protocol.SessionSnapshot) {
		if currentSession(s.Sessions.GetUntracked(), a) {
			s.upsertSession(a)
		}
	}}
	cl := s.Client()
	if cl != nil && s.ConnStatus.GetUntracked() == "connected" && s.ServerInfo.GetUntracked().ServerID == server {
		t.call = cl.Call
	}
	return t
}

package state

import (
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// RemoteUnlock is a locked computer's question for an account that may unlock it.
type RemoteUnlock struct {
	// NeedUser asks for a user name beside the password.
	NeedUser bool
	// Refused says the computer did not accept the last answer.
	Refused bool

	answer func(user, password string) error
}

// AskUnlock shows the question of the locked computer in the view; answer takes the account, or two empty strings to give up.
func (r *RemoteDesktopState) AskUnlock(needUser, refused bool, answer func(user, password string) error) {
	r.unlockStill = false
	r.Unlock.Set(&RemoteUnlock{NeedUser: needUser, Refused: refused, answer: answer})
}

// AnswerUnlock sends the account to the computer, which asks again when it does not accept it. The password is not kept.
func (r *RemoteDesktopState) AnswerUnlock(user, password string) {
	u := r.Unlock.GetUntracked()
	if u == nil || password == "" {
		return
	}
	r.Unlock.Set(nil)
	if err := u.answer(user, password); err != nil {
		r.app.NotifyError(err.Error())
	}
}

// CancelUnlock leaves the computer locked, which ends its session.
func (r *RemoteDesktopState) CancelUnlock() {
	u := r.Unlock.GetUntracked()
	if u == nil {
		return
	}
	r.Unlock.Set(nil)
	r.EndReason.Set(locales.RemoteDesktopUnlockCanceled(r.app.Scope))
	if err := u.answer("", ""); err != nil {
		r.app.NotifyError(err.Error())
	}
}

// VideoPictures hears once a second how many pictures came. None come while the computer waits for an answer, so new ones after a pause say it was unlocked in another way, and its question is gone.
func (r *RemoteDesktopState) VideoPictures(fps int) {
	switch {
	case r.Unlock.GetUntracked() == nil:
	case fps == 0:
		r.unlockStill = true
	case r.unlockStill:
		r.Unlock.Set(nil)
	}
}

// UnlockUser is the user name to offer for the active host: the account its daemon runs under, "" when that is unknown.
func (r *RemoteDesktopState) UnlockUser() string {
	cl := r.app.Client()
	if cl == nil {
		return ""
	}
	return macUser(cl.ServerInfo().HomeDir)
}

// macUser is the user whose folder on a Mac holds dir, "" for any other place.
func macUser(dir string) string {
	rest, ok := strings.CutPrefix(dir, "/Users/")
	if !ok {
		return ""
	}
	user, _, _ := strings.Cut(rest, "/")
	if user == "Shared" {
		return ""
	}
	return user
}

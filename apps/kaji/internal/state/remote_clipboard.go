package state

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	// clipOfferTime is how long the view offers what was just copied at the host.
	clipOfferTime = 8 * time.Second
	// clipOfferAfter is how long after a session starts a copy is taken as new: the host sends what its clipboard holds as the session starts.
	clipOfferAfter = 2 * time.Second
)

// RemoteClip is what was copied last at the host.
type RemoteClip struct {
	Text string
	PNG  []byte
}

// HostCopied takes what was copied at the host. A phone's clipboard is its user's to change, so it goes there only when they say so.
func (r *RemoteDesktopState) HostCopied(c RemoteClip) {
	r.HostClip.Set(&c)
	if time.Since(r.clipSince) < clipOfferAfter {
		return
	}
	r.ClipOffer.Set(true)
	if r.stopClipOffer != nil {
		r.stopClipOffer()
	}
	r.stopClipOffer = r.app.Scope.AfterFunc(clipOfferTime, func() { r.ClipOffer.Set(false) })
}

// TakeClipboard puts what was copied at the host on this device's clipboard.
func (r *RemoteDesktopState) TakeClipboard() {
	c := r.HostClip.GetUntracked()
	if c == nil {
		return
	}
	r.ClipOffer.Set(false)
	cx := r.app.Scope
	if c.Text != "" {
		cx.SetClipboard(c.Text)
	} else {
		cx.SetClipboardImage(c.PNG)
	}
	r.app.NotifyInfo(locales.RemoteDesktopClipTaken(r.app.Scope))
}

// GiveClipboard puts what this device's clipboard holds on the host's.
func (r *RemoteDesktopState) GiveClipboard() {
	give := func(c RemoteClip) {
		switch send := r.giveClip; {
		case send == nil:
		case c.Text == "" && len(c.PNG) == 0:
			r.app.NotifyInfo(locales.RemoteDesktopClipEmpty(r.app.Scope))
		default:
			if err := send(c); err != nil {
				r.app.NotifyError(err.Error())
				return
			}
			r.app.NotifyInfo(locales.RemoteDesktopClipGiven(r.app.Scope, r.app.ActiveHostName()))
		}
	}
	// The menu this came from is gone before the answer is there.
	cx := r.app.Scope
	cx.ReadClipboard(func(text string) {
		if text != "" {
			give(RemoteClip{Text: text})
			return
		}
		cx.ReadClipboardImage(func(img core.ClipboardImage, _ bool, _ error) { give(RemoteClip{PNG: img.PNG}) })
	})
}

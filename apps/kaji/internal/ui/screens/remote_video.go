//go:build !js && !android

package screens

import (
	"errors"
	"log"
	"slices"
	"time"

	remote "github.com/nsgo-dev/nsgo-remote/client"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteAround names the color around the picture in the video view's theme.
const remoteAround = "remote-around"

// remoteVideo is the active host's screen as hardware-encoded video, with its sound and, on a computer, its clipboard and dropped files. Fingers do on it what they do on frames.
func remoteVideo(cx *core.Scope, app *state.AppState, touch bool) core.Node {
	rd := app.RemoteDesktop
	// The view is built once per session, so what is around the picture follows the theme by name.
	th := core.Untracked(cx, cx.Theme).Clone()
	th.Light.Colors[remoteAround], th.Dark.Colors[remoteAround] = remoteLight.Background, remoteDark.Background
	cx.SetTheme(th)
	// A phone's clipboard is not the computer's to replace: what is copied there waits until the user takes it.
	byHand := cx.Env().OS() == core.OSIOS
	var onClipboard func(remote.ClipboardContent)
	if byHand {
		onClipboard = func(c remote.ClipboardContent) { rd.HostCopied(state.RemoteClip{Text: c.Text, PNG: c.PNG}) }
	}
	return remote.SessionView{
		TestID:           "remote-desktop-video",
		Dial:             rd.VideoDialer(),
		Style:            core.Style{FlexGrow: 1, Overflow: core.Hidden, CornerRadius: 10, Background: core.ThemeColor(remoteAround)},
		OnClipboard:      onClipboard,
		OneFingerScrolls: func() bool { return touch && rd.Touch.Get() == state.RemoteTouchScroll },
		Trackpad:         func() bool { return touch && rd.Touch.Get() == state.RemoteTouchPad },
		Muted:            rd.Muted.Get,
		PreferSharp:      rd.Sharp.Get,
		SaveData:         rd.Saving.Get,
		PrivacyScreen:    rd.Private.Get,
		Labels:           remote.SessionLabels{Connecting: locales.RemoteDesktopConnecting(cx)},
		Describe: func(err error, _ bool) string {
			if err != nil {
				log.Printf("remote desktop video: %v", err)
				return err.Error()
			}
			return ""
		},
		OnState: func(s remote.SessionState, session *remote.Session) {
			switch s {
			case remote.SessionConnected:
				rd.CancelTransfer = session.CancelTransfer
				rd.HasSound.Set(session.HasAudio())
				rd.CanSharp.Set(session.CanPreferSharp())
				rd.CanSave.Set(session.CanSaveData())
				rd.CanPrivate.Set(session.CanPrivacyScreen())
				var give func(state.RemoteClip) error
				if byHand && session.SendsClipboard() {
					give = func(c state.RemoteClip) error {
						return session.SendClipboard(remote.ClipboardContent{Text: c.Text, PNG: c.PNG})
					}
				}
				rd.VideoConnected(state.VideoSession{
					Select: func(id string) {
						if err := session.SelectDisplay(id); err != nil {
							app.NotifyError(err.Error())
						}
					},
					Input:    func(in protocol.RemoteDesktopInput) { sendRemoteVideoKeys(session, in) },
					Picture:  session.Picture,
					GiveClip: give,
				})
			case remote.SessionEnded:
				rd.VideoEnded()
			}
		},
		// The message says only why the computer asks again.
		OnAuth: func(session *remote.Session, req remote.AuthRequest) {
			rd.AskUnlock(req.NeedUsername, req.Message != "", session.Authenticate)
		},
		OnDisplays: func(list remote.DisplayList) {
			next := state.RemoteVideoDisplays{Shown: list.Shown}
			for _, d := range list.Displays {
				next.IDs = append(next.IDs, d.ID)
			}
			rd.VideoDisplaysListed(next)
		},
		OnPrivacy: func(p remote.Privacy) {
			next := state.RemoteVisible
			switch p.State {
			case remote.PrivacyOn:
				next = state.RemoteCovered
			case remote.PrivacyUnavailable:
				next = state.RemoteCannotCover
				log.Printf("remote desktop privacy screen: %s", p.Reason)
			}
			rd.PrivacyChanged(next, p.State == remote.PrivacyLifted)
		},
		OnTransfer: func(t remote.Transfer) { remoteTransfer(cx, app, t) },
		OnClipboardSkip: func(skip remote.ClipboardSkip) {
			app.NotifyError(locales.RemoteDesktopClipboardSkipped(cx, protocol.FormatBytes(uint64(skip.Size)), protocol.FormatBytes(remote.MaxClipboardFiles)))
		},
		Overlay: func(cx *core.Scope, session *remote.Session) core.Node {
			var tick func()
			tick = func() {
				s := session.Stats()
				rd.VideoStats.Set(state.RemoteVideoStats{RTT: s.RTT, FPS: int(s.FPS + 0.5)})
				rd.VideoPictures(int(s.FPS + 0.5))
				cx.Run(func() { cx.AfterFunc(time.Second, tick) })
			}
			cx.AfterFunc(time.Second, tick)
			return nil
		},
	}
}

// remoteTransfer shows how a file transfer goes and says how it ended. A canceled one, and copied files that arrived, need no word.
func remoteTransfer(cx *core.Scope, app *state.AppState, t remote.Transfer) {
	if !t.Done {
		app.RemoteDesktop.TransferProgress(state.RemoteTransfer{ID: t.ID, Incoming: t.Incoming, Clipboard: t.Clipboard, Name: t.Name, Bytes: t.Bytes, Total: t.Total})
		return
	}
	app.RemoteDesktop.TransferEnded(t.ID)
	switch {
	case errors.Is(t.Err, remote.ErrCanceled):
	case t.Err != nil:
		app.NotifyError(locales.RemoteDesktopTransferFailed(cx, t.Err.Error()))
	case t.Clipboard:
	case t.Incoming:
		app.NotifyInfo(locales.RemoteDesktopTransferReceived(cx))
	default:
		app.NotifyInfo(locales.RemoteDesktopTransferSent(cx))
	}
}

// remoteKeys is the part of a video session that takes keys and text.
type remoteKeys interface {
	Key(usage uint16, down bool) error
	Text(text string) error
}

// sendRemoteVideoKeys presses the key in names, its modifiers held, or types its text. The view itself sends the pointer. A key that fails to go out needs no answer: the session is ending, which the view shows.
func sendRemoteVideoKeys(s remoteKeys, in protocol.RemoteDesktopInput) {
	if in.Kind == protocol.RemoteInputText {
		_ = s.Text(in.Text)
		return
	}
	if in.Kind != protocol.RemoteInputKey {
		return
	}
	key := remote.KeyUsage(in.Key)
	if key == 0 {
		// A character no key is named after, as an accented one.
		_ = s.Text(in.Key)
		return
	}
	var held []uint16
	for _, m := range in.Modifiers {
		if m == protocol.RemoteModMeta {
			m = "meta"
		}
		held = append(held, remote.KeyUsage(m))
	}
	for _, m := range held {
		_ = s.Key(m, true)
	}
	_ = s.Key(key, true)
	_ = s.Key(key, false)
	for _, m := range slices.Backward(held) {
		_ = s.Key(m, false)
	}
}

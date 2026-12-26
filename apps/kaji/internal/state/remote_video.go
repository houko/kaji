package state

import (
	"context"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteVideoStats is how a video session is doing now.
type RemoteVideoStats struct {
	RTT time.Duration
	FPS int
}

// RemoteVideoDisplays are the displays a video session can show, by the names its host gives them.
type RemoteVideoDisplays struct {
	IDs   []string
	Shown string
}

// RemotePrivacy is whether the host's own displays are covered.
type RemotePrivacy int

const (
	RemoteVisible RemotePrivacy = iota
	RemoteCovered
	// RemoteCannotCover is after a wish the host could not fulfill.
	RemoteCannotCover
)

// PrivacyChanged takes the host's word on its displays. lifted says that somebody at the host uncovered them, which stands until the user asks again.
func (r *RemoteDesktopState) PrivacyChanged(p RemotePrivacy, lifted bool) {
	was := r.PrivateState.GetUntracked()
	r.PrivateState.Set(p)
	switch {
	case lifted:
		r.Private.Set(false)
		r.app.NotifyInfo(locales.RemoteDesktopPrivateLifted(r.app.Scope))
	case p == RemoteCannotCover && was == RemoteCovered:
		r.app.NotifyError(locales.RemoteDesktopVisibleAgain(r.app.Scope))
	}
}

// RemoteTransfer is a file transfer of a video session.
type RemoteTransfer struct {
	ID uint32
	// Incoming says the files come from the host, and Clipboard that they were copied rather than dropped.
	Incoming, Clipboard bool
	// Name is the file being sent.
	Name         string
	Bytes, Total int64
}

// clipboardTransferShown is the size above which copied files show their progress. Every copy sends them, whether or not anyone pastes, and smaller ones are there at once.
const clipboardTransferShown = 16 << 20

// TransferProgress shows where t is.
func (r *RemoteDesktopState) TransferProgress(t RemoteTransfer) {
	if t.Clipboard && t.Total <= clipboardTransferShown {
		return
	}
	r.Transfers.Update(func(list []RemoteTransfer) []RemoteTransfer {
		list = slices.Clone(list)
		if i := slices.IndexFunc(list, func(o RemoteTransfer) bool { return o.ID == t.ID }); i >= 0 {
			list[i] = t
			return list
		}
		return append(list, t)
	})
}

// TransferEnded takes a transfer that ended off the screen.
func (r *RemoteDesktopState) TransferEnded(id uint32) {
	r.Transfers.Update(func(list []RemoteTransfer) []RemoteTransfer {
		return slices.DeleteFunc(slices.Clone(list), func(t RemoteTransfer) bool { return t.ID == id })
	})
}

// canVideo reports whether the view tries a video session with cl: both ends can and the last try did not fail.
func (r *RemoteDesktopState) canVideo(cl *client.Client) bool {
	return remoteVideoViewer && cl.ServerInfo().Features.RemoteDesktopVideo && r.videoFailed != cl
}

// startVideo shows the video view, which dials with DialVideo once it is laid out.
func (r *RemoteDesktopState) startVideo(cl *client.Client) {
	r.videoClient = cl
	r.VideoDisplays.Set(RemoteVideoDisplays{})
	r.VideoStats.Set(RemoteVideoStats{})
	r.Video.Set(r.Video.GetUntracked() + 1)
}

// stopVideo takes the video view away, which ends its session.
func (r *RemoteDesktopState) stopVideo() {
	r.Video.Set(0)
	r.videoClient = nil
	r.SelectVideoDisplay = nil
	r.CancelTransfer = nil
	r.CanSharp.Set(false)
	r.CanSave.Set(false)
	r.HasSound.Set(false)
	r.CanPrivate.Set(false)
	r.PrivateState.Set(RemoteVisible)
	r.Transfers.Set(nil)
	r.Unlock.Set(nil)
	r.videoInput = nil
	r.videoPicture = nil
	r.giveClip = nil
	r.CanClip.Set(false)
	r.HostClip.Set(nil)
	r.ClipOffer.Set(false)
}

// VideoDialer returns the function that opens the video session's stream. Call it on the UI goroutine; what it returns runs on another.
func (r *RemoteDesktopState) VideoDialer() func(context.Context) (io.ReadWriteCloser, error) {
	cl := r.videoClient
	return func(ctx context.Context) (io.ReadWriteCloser, error) {
		if cl == nil {
			return nil, errors.New("not connected to a computer")
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		v, err := cl.OpenRemoteDesktopVideo(ctx)
		if err != nil {
			return nil, err
		}
		r.app.Scope.Post(func() {
			if r.videoClient == cl {
				r.videoStream = v
			}
		})
		return v, nil
	}
}

// VideoConnected marks the video session live.
func (r *RemoteDesktopState) VideoConnected(s VideoSession) {
	r.SelectVideoDisplay = s.Select
	r.videoInput = s.Input
	r.videoPicture = s.Picture
	r.giveClip, r.clipSince = s.GiveClip, time.Now()
	r.CanClip.Set(s.GiveClip != nil)
	r.Phase.Set(RemoteDesktopLive)
	r.resumeDisplay()
	r.awaitPicture()
}

// fallbackWait is how long a video session that never connected waits for word of why, before frames replace it.
const fallbackWait = time.Second

// VideoEnded takes the end of a video session. A live one that broke off is resumed. One that never connected gives way to JPEG frames, which need no encoder on either end and say what else is wrong, unless the computer cannot be unlocked, which they do not change, or the host just had video and is only out of reach. So does a live one whose encoder failed.
func (r *RemoteDesktopState) VideoEnded() {
	cl, stream := r.videoClient, r.videoStream
	live := r.Phase.GetUntracked() == RemoteDesktopLive
	switch {
	case live && r.EndReason.GetUntracked() == "":
		r.beginResume()
	case live: // the user ended it and knows why
		r.endResume()
	}
	res := r.resume
	r.stopVideo()
	r.videoStream = nil
	fallBack := func() {
		r.videoFailed = cl
		r.startFrames(cl)
	}
	wait := fallbackWait
	if live {
		if res == nil {
			r.Phase.Set(RemoteDesktopEnded)
		}
		wait = 3 * time.Second
	}
	if stream == nil {
		switch {
		case res != nil:
			r.streamEnded("", true)
		case !live:
			fallBack()
		}
		return
	}
	go func() {
		reason := stream.Reason(wait)
		r.app.Scope.Post(func() {
			// Meanwhile the view may have been closed or started again.
			waiting := r.resume == res && (res != nil || !live) && r.Phase.GetUntracked() == RemoteDesktopStarting && r.videoClient == nil && r.cancel == nil
			ended := live && r.Phase.GetUntracked() == RemoteDesktopEnded && r.EndReason.GetUntracked() == ""
			switch {
			case !waiting && !ended:
			case reason == protocol.RemoteDesktopNoScreenSharing:
				r.streamEnded(locales.RemoteDesktopNoScreenSharing(r.app.Scope, r.app.ActiveHostName()), false)
			case waiting && reason == protocol.RemoteDesktopNoEncoder:
				fallBack()
			case res != nil:
				r.streamEnded(reason, false)
			case waiting:
				fallBack()
			default:
				r.EndReason.Set(reason)
			}
		})
	}()
}

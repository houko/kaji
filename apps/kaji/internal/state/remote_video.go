package state

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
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

// canVideo reports whether the view tries a video session with cl: both ends can, the last try did not fail, and a mouse drives it, since the touch controls work on frames.
func (r *RemoteDesktopState) canVideo(cl *client.Client) bool {
	return remoteVideoViewer && cl.ServerInfo().Features.RemoteDesktopVideo && r.videoFailed != cl &&
		core.Untracked(r.app.Scope, r.app.Scope.Env().Pointer) != core.PointerCoarse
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

// VideoConnected marks the video session live; sel shows another of the host's displays.
func (r *RemoteDesktopState) VideoConnected(sel func(id string)) {
	r.SelectVideoDisplay = sel
	r.Phase.Set(RemoteDesktopLive)
}

// VideoEnded takes the end of a video session. One that never connected gives way to JPEG frames, which need no encoder on either end and say what else is wrong.
func (r *RemoteDesktopState) VideoEnded() {
	cl, stream := r.videoClient, r.videoStream
	live := r.Phase.GetUntracked() == RemoteDesktopLive
	r.stopVideo()
	r.videoStream = nil
	if !live {
		r.videoFailed = cl
		r.startFrames(cl)
		return
	}
	r.Phase.Set(RemoteDesktopEnded)
	if stream == nil {
		return
	}
	go func() {
		reason := stream.Reason(3 * time.Second)
		r.app.Scope.Post(func() {
			if r.Phase.GetUntracked() == RemoteDesktopEnded && r.EndReason.GetUntracked() == "" {
				r.EndReason.Set(reason)
			}
		})
	}()
}

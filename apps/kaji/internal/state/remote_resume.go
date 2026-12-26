package state

import (
	"image"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// resumeWait is how long a lost stream waits for its first try, twice as long for each one after, and how often the view looks for a connection to try it on.
	resumeWait = 500 * time.Millisecond
	// resumeTries is how many tries a connected host gets before the view asks the user, some 15 seconds.
	resumeTries = 5
	// pictureCheck is how often a new video session is asked for its first picture.
	pictureCheck = 50 * time.Millisecond
)

// remoteResume is a stream that broke off without anyone ending it. The view keeps its last picture and connects again by itself.
type remoteResume struct {
	host    string // the host it was on
	display string // the display its video session showed
	frames  bool   // it was single pictures, and video may have failed on this host
	tries   int
	stop    func() bool
}

// lostStream reports whether a stream that ended with reason broke off, rather than being ended by somebody or for something that stands.
func lostStream(reason string) bool {
	return reason == "" || reason == client.RemoteDesktopConnectionLost || reason == protocol.RemoteDesktopViewerSilent || reason == protocol.RemoteDesktopRestarts
}

// beginResume keeps the last picture on the screen and marks it as old. Why the stream ended may not be known yet: streamEnded takes that.
func (r *RemoteDesktopState) beginResume() {
	if r.resume != nil || !r.Open.GetUntracked() {
		return
	}
	still := r.Frame.GetUntracked()
	if r.videoPicture != nil {
		still = core.ImageSource{}
		if img := r.videoPicture(); img != nil {
			size := img.Rect.Size()
			still = core.ImageSource{Pixels: img, Version: 1, Size: core.Size{Width: core.Points(size.X), Height: core.Points(size.Y)}}
		}
	}
	r.resume = &remoteResume{host: r.streamHost, frames: r.videoPicture == nil, display: r.VideoDisplays.GetUntracked().Shown}
	r.Still.Set(still)
	r.Resuming.Set(true)
	r.Phase.Set(RemoteDesktopStarting)
}

// endResume forgets the lost stream, as when a new one shows its picture or the user does something else.
func (r *RemoteDesktopState) endResume() {
	if r.resume == nil {
		return
	}
	if r.resume.stop != nil {
		r.resume.stop()
	}
	r.resume = nil
	r.Resuming.Set(false)
	r.Still.Set(core.ImageSource{})
}

// streamEnded takes why a stream ended or a try to resume it failed: the view tries again, or says why it stopped. failed says that no stream came of a try, for a reason that may pass.
func (r *RemoteDesktopState) streamEnded(reason string, failed bool) {
	res := r.resume
	if res != nil && (failed || lostStream(reason)) && res.tries < resumeTries {
		r.Phase.Set(RemoteDesktopStarting)
		r.resumeAfter(resumeWait << res.tries)
		return
	}
	r.endResume()
	r.Phase.Set(RemoteDesktopEnded)
	r.EndReason.Set(reason)
}

func (r *RemoteDesktopState) resumeAfter(d time.Duration) {
	res := r.resume
	if res.stop != nil {
		res.stop()
	}
	res.stop = r.app.Scope.AfterFunc(d, func() {
		switch {
		case r.resume != res:
		case r.app.ActiveHostID.GetUntracked() != res.host:
			r.endResume()
			r.Phase.Set(RemoteDesktopEnded)
			r.EndReason.Set("")
		case r.app.Client() == nil || r.app.ConnStatus.GetUntracked() != "connected":
			// The app is connecting to the host again, which takes as long as it takes.
			r.resumeAfter(resumeWait)
		default:
			res.tries++
			r.start()
		}
	})
}

// awaitPicture ends the resuming once the new video session has a picture to show.
func (r *RemoteDesktopState) awaitPicture() {
	res := r.resume
	if res == nil {
		return
	}
	var check func()
	check = func() {
		switch {
		case r.resume != res || r.videoPicture == nil:
		case r.videoPicture() != nil:
			r.endResume()
		default:
			res.stop = r.app.Scope.AfterFunc(pictureCheck, check)
		}
	}
	check()
}

// VideoDisplaysListed takes the displays the host names. A resumed session goes back to the one the lost session showed.
func (r *RemoteDesktopState) VideoDisplaysListed(list RemoteVideoDisplays) {
	r.VideoDisplays.Set(list)
	r.resumeDisplay()
}

func (r *RemoteDesktopState) resumeDisplay() {
	res, list := r.resume, r.VideoDisplays.GetUntracked()
	if res == nil || res.display == "" || len(list.IDs) == 0 || r.SelectVideoDisplay == nil {
		return
	}
	want := res.display
	res.display = ""
	if want != list.Shown && slices.Contains(list.IDs, want) {
		r.SelectVideoDisplay(want)
	}
}

// VideoSession is what the view gives its state to work a live video session with.
type VideoSession struct {
	// Select shows another of the host's displays, and Input presses the key bar's keys and types its text.
	Select func(id string)
	Input  func(protocol.RemoteDesktopInput)
	// Picture is a copy of the last picture, also after the session ended; nil before the first.
	Picture func() *image.RGBA
	// GiveClip puts content on the host's clipboard, nil where the clipboards are kept in step or apart.
	GiveClip func(RemoteClip) error
}

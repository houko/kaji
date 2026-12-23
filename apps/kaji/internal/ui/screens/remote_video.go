//go:build !js && !ios && !android

package screens

import (
	"log"
	"time"

	remote "github.com/nsgo-dev/nsgo-remote/client"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// remoteVideo is the active host's screen as hardware-encoded video, with its sound, clipboard and dropped files.
func remoteVideo(cx *core.Scope, app *state.AppState) core.Node {
	rd := app.RemoteDesktop
	return remote.SessionView{
		TestID: "remote-desktop-video",
		Dial:   rd.VideoDialer(),
		Style:  core.Style{FlexGrow: 1, Overflow: core.Hidden, CornerRadius: 10, Background: remoteTheme(cx).Background},
		Labels: remote.SessionLabels{Connecting: locales.RemoteDesktopConnecting(cx)},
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
				rd.VideoConnected(func(id string) {
					if err := session.SelectDisplay(id); err != nil {
						app.NotifyError(err.Error())
					}
				})
			case remote.SessionEnded:
				rd.VideoEnded()
			}
		},
		OnDisplays: func(list remote.DisplayList) {
			next := state.RemoteVideoDisplays{Shown: list.Shown}
			for _, d := range list.Displays {
				next.IDs = append(next.IDs, d.ID)
			}
			rd.VideoDisplays.Set(next)
		},
		Overlay: func(cx *core.Scope, session *remote.Session) core.Node {
			var tick func()
			tick = func() {
				s := session.Stats()
				rd.VideoStats.Set(state.RemoteVideoStats{RTT: s.RTT, FPS: int(s.FPS + 0.5)})
				cx.Run(func() { cx.AfterFunc(time.Second, tick) })
			}
			cx.AfterFunc(time.Second, tick)
			return nil
		},
	}
}

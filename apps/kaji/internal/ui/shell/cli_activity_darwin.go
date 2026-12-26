//go:build darwin && !ios

package shell

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

type cliNotice struct {
	command, state string
}

// cliNoticeTime is how long the notice of a finished command stays.
const cliNoticeTime = 2400 * time.Millisecond

// Distributed notifications are untrusted. Only render known commands for this window, never arbitrary text or executable input.
func parseCLINotice(payload string, window uintptr) (cliNotice, bool) {
	target, rest, ok := strings.Cut(payload, ":")
	if !ok || window == 0 || target != strconv.FormatUint(uint64(window), 10) {
		return cliNotice{}, false
	}
	command, state, ok := strings.Cut(rest, ":")
	if !ok || (state != "running" && state != "done" && state != "failed") {
		return cliNotice{}, false
	}
	switch command {
	case "focus", "window", "action", "set", "type", "key", "click", "move", "scroll", "drag", "screenshot":
		return cliNotice{command, state}, true
	}
	return cliNotice{}, false
}

// cliActivity shows what `kaji ui` does to this window. Its commands announce themselves, except for a picture the app takes of itself, which captured reports (state.UICaptureState.Taken).
func cliActivity(cx *core.Scope, captured func() bool) core.Node {
	current := core.NewSignal(cx, cliNotice{})
	var stop func() bool
	show := func(notice cliNotice, duration time.Duration) {
		if stop != nil {
			stop()
		}
		current.Set(notice)
		stop = cx.AfterFunc(duration, func() { current.Set(cliNotice{}) })
	}
	shot := cliNotice{"screenshot", "done"}
	cx.Effect(func() {
		taken := captured()
		cx.Untrack(func() {
			if taken {
				show(shot, cliNoticeTime)
			} else if current.Get() == shot {
				// The next picture must not show the notice of the last one.
				current.Set(cliNotice{})
			}
		})
	})
	cx.Effect(func() {
		window, ok := cx.Env().NativeWindow()
		if !ok || window.Kind != core.NativeHandleAppKit {
			return
		}
		sel := objc.RegisterName
		center := objc.ID(objc.GetClass("NSDistributedNotificationCenter")).Send(sel("defaultCenter"))
		name := objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), fmt.Sprintf("dev.yldm.kaji.cli.%d", os.Getpid()))
		block := objc.NewBlock(func(_ objc.Block, notification objc.ID) {
			object := notification.Send(sel("object"))
			if object == 0 || !objc.Send[bool](object, sel("isKindOfClass:"), objc.GetClass("NSString")) || objc.Send[uintptr](object, sel("length")) > 64 {
				return
			}
			notice, valid := parseCLINotice(objc.Send[string](object, sel("UTF8String")), window.Handle)
			if !valid {
				return
			}
			cx.Post(func() {
				duration := cliNoticeTime
				if notice.state == "running" {
					duration = 35 * time.Second
				}
				show(notice, duration)
			})
		})
		observer := center.Send(sel("addObserverForName:object:queue:usingBlock:"), name, objc.ID(0), objc.ID(0), block)
		block.Release()
		cx.Cleanup(func() { center.Send(sel("removeObserver:"), observer) })
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		notice := current.Get()
		if notice.command == "" {
			return core.Group{}
		}
		status, color := lucide.Ellipsis, amber
		switch notice.state {
		case "done":
			status, color = lucide.Check, mint
		case "failed":
			status, color = lucide.CircleX, func() core.Color { return core.RGB(0xff9689) }
		}
		// The plaza moves its navigation to a second row below 980 points.
		top := core.Points(98)
		if cx.Env().Window().Width < 980 {
			top = 36
		}
		return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(top), Left: core.Pt(0), Right: core.Pt(0), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsNone}, Children: []core.Node{
			core.View{TestID: "cli-activity-" + notice.state, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 14), CornerRadius: 18, Background: veil, BorderColor: core.RGBA(0xffffff, .23), BorderWidth: 1}, Children: []core.Node{
				theme.Icon(lucide.Terminal, 15, amber), theme.Text("kaji ui "+notice.command, 13, ui.Medium, ivory), theme.Icon(status, 16, color),
			}},
		}}
	})
}

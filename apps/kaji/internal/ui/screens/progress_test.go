//go:build !js && !android

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bar takes percent: given a share from 0 to 1 it stays all but empty.
func TestBarsFillAsFarAsTheyAre(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		transfer := state.RemoteTransfer{ID: 1, Name: "Recording.mov", Bytes: 32 << 20, Total: 64 << 20}
		snap := protocol.UsageSnapshot{Provider: "cursor", Label: "Cursor", Status: "ok", UsedPercent: 50}
		return core.View{Style: core.Style{Width: core.Pt(400)}, Children: []core.Node{
			remoteTransferCard(cx, s.RemoteDesktop, func() state.RemoteTransfer { return transfer }),
			usageCard(cx, s, ui.ColorsOf(cx), func() protocol.UsageSnapshot { return snap }, time.Now),
		}}
	}, nsgotest.Size(500, 400))
	app.Settle()
	for _, id := range []string{"remote-transfer-bar", "usage-total-cursor"} {
		track := app.Find("id:" + id)
		bar := track
		for len(bar.Children) > 0 {
			bar = bar.Children[0]
		}
		if got := bar.Frame.Size.Width / track.Frame.Size.Width; got < 0.49 || got > 0.51 {
			t.Errorf("%s is filled to %.2f, want half", id, got)
		}
	}
}

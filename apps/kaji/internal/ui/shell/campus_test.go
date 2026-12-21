package shell

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The campus Studio crest is the game studio's gamepad until the host names another company type, and every other district keeps its static crest.
func TestCampusStudioCrestFollowsCompanyKind(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	profile := core.NewSignalFunc(cx, protocol.StudioProfile{}, func(a, b protocol.StudioProfile) bool { return a.Kind == b.Kind })
	j := &journey{app: &state.AppState{StudioCompany: &state.StudioCompanyState{Profile: profile}}}
	studioDistrict := place(state.NavStudio)
	same := func(a, b func() *core.SVG) bool { return a() == b() }
	for _, tc := range []struct {
		kind string
		want func() *core.SVG
	}{
		{"", lucide.Gamepad2},
		{"unknown", lucide.Gamepad2},
		{protocol.StudioKindGame, lucide.Gamepad2},
		{protocol.StudioKindSoftware, lucide.Building},
		{protocol.StudioKindAgency, lucide.Building},
		{protocol.StudioKindContent, lucide.Building},
	} {
		profile.Set(protocol.StudioProfile{Kind: tc.kind})
		if !same(j.icon(studioDistrict), tc.want) {
			t.Errorf("kind %q: wrong Studio crest", tc.kind)
		}
	}
	if !same(studioDistrict.icon, lucide.Gamepad2) {
		t.Error("the static Studio row no longer carries the game studio's gamepad")
	}
	profile.Set(protocol.StudioProfile{Kind: protocol.StudioKindSoftware})
	for _, d := range campus {
		if d.nav != state.NavStudio && !same(j.icon(d), d.icon) {
			t.Errorf("%s crest changed with the company type", d.room)
		}
	}
}

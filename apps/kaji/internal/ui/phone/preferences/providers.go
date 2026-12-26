package preferences

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/settingsdata"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProviderPhoneRow is a provider in a phone's list, whose details and actions open on a press.
func ProviderPhoneRow(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, open func()) core.Node {
	colors := phone.ColorsOf(cx)
	id := item().Provider
	status := func(testID string, text func() string) core.Node {
		label := phone.Label(text, phone.TypeMeta, colors.Muted, 1)
		label.TestID = testID
		return label
	}
	return motion.FormRow{
		TestID:       "provider-open-" + id,
		TitleFunc:    func() string { return item().Label },
		LeadingWidth: 24,
		Leading:      theme.ProviderMark{Provider: id, Extends: item().Extends, Size: 20, TestID: "provider-icon-" + id},
		OnPress:      open,
		Control: core.View{TestID: "provider-row-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			core.Show{When: func() bool { return item().UpdateAvailable }, Then: func(cx *core.Scope) core.Node {
				return motion.Badge{TextFunc: func() string { return locales.ProviderUpdateBadge(cx) }, Variant: ui.BadgeWarn}
			}},
			core.Show{When: func() bool { return !item().Enabled }, Then: func(cx *core.Scope) core.Node {
				return status("provider-disabled-"+id, func() string { return locales.ProviderDisabledBadge(cx) })
			}, Else: func(cx *core.Scope) core.Node {
				return status("provider-status-"+id, func() string {
					return settingsdata.ProviderStatusBadge(cx, item())
				})
			}},
		}},
	}
}

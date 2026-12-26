package screens

import (
	"slices"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
)

func equalHomeRow(a, b state.HomeRow) bool {
	return a.Key == b.Key &&
		a.Section == b.Section &&
		a.HostID == b.HostID &&
		a.Offline == b.Offline &&
		screens.EqualWorkspace(a.Workspace, b.Workspace) &&
		a.Kind == b.Kind &&
		screens.EqualSessionSnapshot(a.Session, b.Session) &&
		screens.EqualSlotCard(a.Card, b.Card) &&
		a.HasCard == b.HasCard &&
		slices.EqualFunc(a.Subs, b.Subs, screens.EqualSlotCard) &&
		a.Sub == b.Sub &&
		companydata.EqualTime(a.Since, b.Since)
}

func equalHomeSectionView(a, b state.HomeSectionView) bool {
	return a.Key == b.Key &&
		a.Count == b.Count &&
		a.More == b.More &&
		a.Collapsed == b.Collapsed &&
		screens.EqualTimePtr(a.NextWake, b.NextWake) &&
		slices.EqualFunc(a.Rows, b.Rows, equalHomeRow)
}

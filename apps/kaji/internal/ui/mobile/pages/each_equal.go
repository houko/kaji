package pages

import (
	"slices"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
)

func equalBotLine(a, b botLine) bool {
	return screens.EqualTimelineRow(a.Row, b.Row) && slices.EqualFunc(a.Work, b.Work, screens.EqualTimelineRow)
}

func equalTeamRoom(a, b teamRoom) bool {
	return a.Key == b.Key && a.Name == b.Name && slices.Equal(a.People, b.People)
}

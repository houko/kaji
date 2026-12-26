package screens

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// settingsQuestion is what a page asks before it removes something it cannot bring back.
type settingsQuestion struct {
	Title, Text, Action string
	Go                  func()
}

// settingsAsk shows the question while ask holds one. It stands beside the list the thing is in rather than in its row, which a list that loads again may take away.
func settingsAsk(cx *core.Scope, testID string, ask *core.Signal[*settingsQuestion]) core.Node {
	// The words stay while the dialog closes.
	var last settingsQuestion
	question := func() settingsQuestion {
		if q := ask.Get(); q != nil {
			last = *q
		}
		return last
	}
	return motion.AlertDialog{
		TestID:          testID,
		Open:            func() bool { return ask.Get() != nil },
		TitleFunc:       func() string { return question().Title },
		DescriptionFunc: func() string { return question().Text },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				ask.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TestID:   testID + "-cancel",
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { ask.Set(nil) },
			},
			{
				TestID:   testID + "-go",
				TextFunc: func() string { return question().Action },
				Role:     core.AlertDestructive,
				Variant:  ui.ButtonDanger,
				OnPress: func() {
					q := ask.GetUntracked()
					ask.Set(nil)
					if q != nil {
						q.Go()
					}
				},
			},
		},
	}
}

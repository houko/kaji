package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// LoopSheet is loopDialog on a phone.
func LoopSheet(cx *core.Scope, form formdata.LoopForm) core.Node {
	return phone.Sheet{TestID: "loop-dialog", Open: form.Open, OnClose: form.App.LeaveLoopDialog, Title: func() string { return locales.LoopTitle(cx) }, Children: []core.Node{phone.Pad(12,
		phone.OrderField{TestID: "loop-prompt", Multiline: true, Label: func() string { return locales.SchedulesPrompt(cx) }, Value: form.Prompt.Get, OnChange: form.Prompt.Set},
		phone.OrderField{TestID: "loop-every", Mono: true, Label: func() string { return locales.SchedulesInterval(cx) }, Value: form.Every.Get, OnChange: form.Every.Set},
		phone.OrderField{TestID: "loop-runs", Number: true, Label: func() string { return locales.SchedulesMaxRuns(cx) }, Value: form.Runs.Get, OnChange: form.Runs.Set},
		phone.OrderField{TestID: "loop-for", Mono: true, Label: func() string { return locales.LoopFor(cx) }, Hint: func() string { return "2h" }, Value: form.Lasts.Get, OnChange: form.Lasts.Set},
		phone.OrderField{TestID: "loop-until", Multiline: true, Label: func() string { return locales.SchedulesUntil(cx) }, Hint: func() string { return locales.LoopUntilExample(cx) }, Value: form.Until.Get, OnChange: form.Until.Set},
		phone.Button{TestID: "loop-start", Kind: phone.Primary, Text: func() string { return locales.LoopStart(cx) }, Disabled: func() bool { return !form.Ready() || !phone.Online(form.App) }, OnPress: form.Start},
	)}}
}

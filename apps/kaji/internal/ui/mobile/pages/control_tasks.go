package pages

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// taskRow is a new conversation whose workspace is still being made, or whose start failed, which can be tried again from here.
func (c *controlPage) taskRow(cx *core.Scope, item func() state.HomeDispatch, _ func() int) core.Node {
	h, key := c.app.Home, core.Untracked(cx, item).Key
	stopped := core.NewMemo(cx, func() bool { return !h.Running(key) }).Get
	status := func() string { return strings.ReplaceAll(companydata.DispatchStatus(cx, h, item()), "\n", " · ") }
	title := func() string { return strings.Join(strings.Fields(item().Text), " ") }
	return phone.ThreadRow{TestID: "control-task-" + key,
		LabelFunc: func() string { return title() + ", " + item().ProjectName + ", " + status() },
		Avatar: phone.TileAvatar{Project: func() string { return cmp.Or(item().ProjectID, item().ProjectName) }, Provider: func() string { return item().Provider }, Extends: func() string { return c.app.ProviderExtends(item().Provider) }, Badge: func() phone.Badge {
			if stopped() {
				return phone.Failed
			}
			return phone.Working
		}},
		Name:    title,
		Project: func() string { return item().ProjectName },
		Time:    func() string { return "" },
		Tone: func() phone.Tone {
			if stopped() {
				return phone.ToneFailed
			}
			return phone.ToneRunning
		},
		Preview: status,
		Action: &phone.RowAction{TestID: "control-task-retry-" + key, Text: func() string { return locales.SessionMoveRetry(cx) }, Shown: func() bool { return stopped() && phone.Online(c.app) && h.CanDispatch(item()) },
			OnPress: c.steady(key, func() { h.RetryDispatch(key) })},
		OnPress: c.steady(key, func() { c.task.Set(key) }),
	}
}

// taskSheet is what can be done about a new conversation that did not start.
func (c *controlPage) taskSheet(cx *core.Scope) core.Node {
	app, h := c.app, c.app.Home
	discard := core.NewSignal(cx, "")
	var kept state.HomeDispatch
	task := core.NewMemoFunc(cx, func() state.HomeDispatch {
		id := c.task.Get()
		all := h.Dispatches()
		if i := slices.IndexFunc(all, func(d state.HomeDispatch) bool { return d.Key == id }); i >= 0 {
			kept = all[i]
		}
		return kept
	}, nil).Get
	gone := func() bool {
		id := c.task.Get()
		return !slices.ContainsFunc(h.Dispatches(), func(d state.HomeDispatch) bool { return d.Key == id })
	}
	// The sheet draws the task it had while it closes.
	open := func() bool { return c.task.Get() != "" && !gone() }
	leave := func() { c.task.Set("") }
	key := func() string { return core.Untracked(cx, task).Key }
	able := func() bool { return phone.Online(app) && h.CanDispatch(task()) }
	stopped := func() bool { return !h.Running(task().Key) }
	return core.Group{
		phone.Sheet{TestID: "control-task", Open: open, OnClose: leave, Title: func() string { return strings.Join(strings.Fields(task().Text), " ") }, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 8}}, Children: []core.Node{phone.Label(func() string {
				return strings.TrimPrefix(cmp.Or(task().ProjectName, task().Path)+" · "+companydata.DispatchStatus(cx, h, task()), " · ")
			}, phone.TypeBody, c.colors.Muted, 0)}},
			core.Show{When: stopped, Then: func(cx *core.Scope) core.Node {
				return phone.Actions(cx,
					// The chosen project decides which tasks can go on.
					core.Show{When: func() bool { return !h.CanDispatch(task()) && task().ProjectName != "" }, Then: func(cx *core.Scope) core.Node {
						return phone.ActionRow{TestID: "control-task-project", Icon: lucide.Folder, Text: func() string { return task().ProjectName }, OnPress: func() { h.SetProject(core.Untracked(cx, task).ProjectID) }}
					}},
					phone.ActionRow{TestID: "control-task-again", Icon: lucide.RotateCcw, Text: func() string { return locales.SessionMoveRetry(cx) }, Disabled: func() bool { return !able() }, OnPress: func() { id := key(); leave(); h.RetryDispatch(id) }},
					phone.ActionRow{TestID: "control-task-restore", Icon: lucide.SquarePen, Text: func() string { return locales.ComposerRestorePrompt(cx) }, Disabled: func() bool {
						return !able() || h.Draft() != "" || h.Uploading() || len(h.Attachments()) > 0
					}, OnPress: func() {
						if h.RestoreDispatch(key()) {
							leave()
							app.Shell.OpenCompose(state.ComposeTarget{})
						}
					}},
					core.Show{When: func() bool { return task().RepairTarget() != "" }, Then: func(cx *core.Scope) core.Node {
						return phone.ActionRow{TestID: "control-task-repair", Icon: lucide.Wrench, Text: func() string { return locales.TaskRepair(cx) }, OnPress: func() { id := key(); leave(); h.Repair(id) }}
					}},
					phone.ActionRow{TestID: "control-task-discard", Icon: lucide.Trash, Danger: true, Text: func() string { return locales.ShellDiscard(cx) }, OnPress: func() { id := key(); leave(); discard.Set(id) }},
				)
			}},
		}},
		ui.AlertDialog{TestID: "control-task-confirm", Open: func() bool { return discard.Get() != "" }, OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				discard.Set("")
			}
		}, TitleFunc: func() string { return locales.PhControlDiscard(cx) }, Actions: []ui.AlertAction{
			{TestID: "control-task-keep", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }},
			{TestID: "control-task-gone", Role: core.AlertDestructive, Variant: ui.ButtonDanger, TextFunc: func() string { return locales.ShellDiscard(cx) }, OnPress: func() { h.DismissDispatch(discard.GetUntracked()) }},
		}},
	}
}

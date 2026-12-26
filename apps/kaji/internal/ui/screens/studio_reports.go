package screens

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func operatingReports(cx *core.Scope, game *state.StudioState, roomName func(string, int) string, open func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	lifetime := cx.Context()
	page := core.NewSignal(cx, -1)
	busy := core.NewSignal(cx, false)
	confirm := core.NewSignal(cx, "")
	var reports []protocol.StudioReport
	refresh := func() {
		confirm.Set("")
		busy.Set(true)
		game.ReadReports(func(rows []protocol.StudioReport) {
			if lifetime.Err() != nil {
				return
			}
			reports = rows
			page.Set(0)
			busy.Set(false)
		})
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		index := page.Get()
		loading := busy.Get()
		header := motion.Action{TestID: "studio-reports", Icon: lucide.NotebookPen, Variant: ui.ButtonOutline, Size: ui.SizeSmall, TextFunc: func() string { return locales.StudioBriefings(cx) }, Busy: busy.Get, OnPress: func() {
			if index < 0 {
				refresh()
			} else {
				page.Set(-1)
			}
		}}
		if index < 0 || loading {
			return header
		}
		buttons := []core.Node{header, motion.Action{TestID: "studio-reports-refresh", Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, Size: ui.SizeSmall, TextFunc: func() string { return locales.UsageRefresh(cx) }, OnPress: refresh}}
		if len(reports) > 1 {
			buttons = append(buttons,
				motion.Action{TestID: "studio-report-prev", Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.StudioWallPrev(cx) }, Disabled: func() bool { return index == 0 }, OnPress: func() { confirm.Set(""); page.Set(index - 1) }},
				motion.Action{TestID: "studio-report-next", Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.StudioWallNext(cx) }, Disabled: func() bool { return index+1 >= len(reports) }, OnPress: func() { confirm.Set(""); page.Set(index + 1) }},
			)
		}
		box := core.View{TestID: "studio-report-detail", Style: core.Style{Gap: 8, Padding: core.All(10), CornerRadius: 8}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: buttons},
		}}
		if index >= len(reports) || len(reports[index].Jobs) == 0 {
			box.Children = append(box.Children, theme.Textf(func() string { return locales.StudioNoBriefings(cx) }, 13, ui.Regular, colors.Muted))
			return box
		}
		report := reports[index]
		box.Children = append(box.Children, theme.Textf(func() string {
			title := locales.StudioNow(cx)
			switch report.Period {
			case "morning":
				title = locales.StudioMorning(cx)
			case "evening":
				title = locales.StudioEvening(cx)
			case "week":
				title = locales.StudioWeek(cx)
			}
			return fmt.Sprintf("%s  ·  %s", title, report.At.Format("2006-01-02 15:04"))
		}, 14, ui.Semibold, colors.Accent), theme.Textf(func() string {
			summary := fmt.Sprintf("%s %d   ·   $%.4f", locales.StudioAccepted(cx), report.Completed, report.USD)
			if report.Checked > 0 {
				summary += fmt.Sprintf("   ·   %s %d/%d", locales.StudioPassedChecks(cx), report.Passed, report.Checked)
			}
			if report.Unpriced > 0 {
				summary += fmt.Sprintf("   ·   %s %d", locales.StudioUnpricedTurns(cx), report.Unpriced)
			}
			return summary
		}, 13, ui.Medium, colors.Muted))
		live := map[string]protocol.BotItem{}
		if report.Period == "live" {
			for _, it := range game.Items() {
				if it.Studio != nil && it.Studio.ManagerID != "" && it.Status != protocol.BotItemClosed {
					live[it.ID] = it
				}
			}
		}
		if report.Period == "morning" {
			for _, f := range report.Minutes {
				box.Children = append(box.Children, theme.Textf(func() string {
					return roomName(f.Room, 0) + " · " + companydata.AgendaLabel(cx, f.Kind) + " · " + f.Title
				}, 13, ui.Regular, colors.Muted))
			}
		}
		for _, job := range report.Jobs {
			box.Children = append(box.Children, motion.Action{TestID: "studio-report-job-" + job.ItemID, Size: ui.SizeSmall, Variant: ui.ButtonOutline, Icon: lucide.ArrowRight, TextFunc: func() string { return job.Title }, OnPress: func() { open(job.ItemID) }},
				theme.Textf(func() string {
					item, ok := live[job.ItemID]
					if !ok {
						item = protocol.BotItem{Status: job.Status, Studio: &protocol.StudioMission{Phase: job.Phase}}
					}
					phase := companydata.StudioPhase(cx, item)
					stage := fmt.Sprintf("%02d/%d", job.Stage+1, len(protocol.StudioCycle))
					if job.Stage >= 0 && job.Stage < len(protocol.StudioCycle) {
						name := roomName(protocol.StudioCycle[job.Stage].Room, game.Profile.Get().StageLevel(job.Stage))
						if job.Stage == len(protocol.StudioCycle)-1 {
							name = locales.StudioFinance(cx)
						}
						stage += "  " + name
					}
					return stage + "  ·  " + job.Lead + "  ·  " + phase
				}, 13, ui.Medium, colors.Text))
			if job.Detail != "" {
				box.Children = append(box.Children, core.Text{Content: job.Detail, MaxLines: 3, StyleFunc: theme.Colored(colors.Muted)})
			}
			if it, ok := live[job.ItemID]; ok {
				box.Children = append(box.Children, companyControls(cx, game, it, confirm.Get() == it.ID, func(ask bool) {
					if ask {
						confirm.Set(it.ID)
					} else {
						confirm.Set("")
					}
				}))
			}
		}
		return box
	})
}

func companyControls(cx *core.Scope, game *state.StudioState, it protocol.BotItem, confirming bool, ask func(bool)) core.Node {
	colors := ui.ColorsOf(cx)
	m := it.Studio
	row := core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, AlignItems: core.AlignCenter}}
	if m.BudgetUSD > 0 {
		row.Children = append(row.Children, theme.Textf(func() string { return fmt.Sprintf("$%.4f / $%.2f", m.PriorUSD+m.SpentUSD(), m.BudgetUSD) }, 13, ui.Medium, colors.Muted))
	}
	if m.OwnerReview {
		row.Children = append(row.Children, theme.Textf(func() string { return locales.StudioOwnerReviews(cx) }, 13, ui.Semibold, colors.Accent))
	} else if confirming {
		row.Children = append(row.Children,
			motion.Action{TestID: "studio-takeover-confirm", Size: ui.SizeSmall, TextFunc: func() string { return locales.StudioTakeover(cx) }, Disabled: game.Busy.Get, OnPress: func() { ask(false); game.Control(it, "takeover", "") }},
			motion.Action{TestID: "studio-takeover-cancel", Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { ask(false) }})
		return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
			theme.Textf(func() string { return locales.StudioTakeoverHint(cx) }, 13, ui.Medium, colors.Text), row,
		}}
	} else {
		row.Children = append(row.Children, motion.Action{TestID: "studio-takeover-" + it.ID, Size: ui.SizeSmall, Variant: ui.ButtonOutline, Icon: lucide.Crown, TextFunc: func() string { return locales.StudioTakeover(cx) }, Disabled: game.Busy.Get, OnPress: func() { ask(true) }})
	}
	return row
}

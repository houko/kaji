package screens

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

func operatingReports(cx *core.Scope, game *state.StudioState, open func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	page := core.NewSignal(cx, -1)
	busy := core.NewSignal(cx, false)
	var reports []protocol.StudioReport
	refresh := func() {
		busy.Set(true)
		game.ReadReports(func(rows []protocol.StudioReport) {
			if cx.Context().Err() != nil {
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
				motion.Action{TestID: "studio-report-prev", Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.StudioWallPrev(cx) }, Disabled: func() bool { return index == 0 }, OnPress: func() { page.Set(index - 1) }},
				motion.Action{TestID: "studio-report-next", Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.StudioWallNext(cx) }, Disabled: func() bool { return index+1 >= len(reports) }, OnPress: func() { page.Set(index + 1) }},
			)
		}
		box := core.View{TestID: "studio-report-detail", Style: core.Style{Gap: 8, Padding: core.All(10), CornerRadius: 8}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: buttons},
		}}
		if index >= len(reports) || len(reports[index].Jobs) == 0 {
			box.Children = append(box.Children, ui.Textf(func() string { return locales.StudioNoBriefings(cx) }, 13, ui.Regular, colors.Muted))
			return box
		}
		report := reports[index]
		box.Children = append(box.Children, ui.Textf(func() string {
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
		}, 14, ui.Semibold, colors.Accent), ui.Textf(func() string {
			summary := fmt.Sprintf("%s %d   ·   $%.4f", locales.StudioAccepted(cx), report.Completed, report.USD)
			if report.Checked > 0 {
				summary += fmt.Sprintf("   ·   %s %d/%d", locales.StudioPassedChecks(cx), report.Passed, report.Checked)
			}
			if report.Unpriced > 0 {
				summary += fmt.Sprintf("   ·   %s %d", locales.StudioUnpricedTurns(cx), report.Unpriced)
			}
			return summary
		}, 13, ui.Medium, colors.Muted))
		for _, job := range report.Jobs {
			box.Children = append(box.Children, motion.Action{TestID: "studio-report-job-" + job.ItemID, Size: ui.SizeSmall, Variant: ui.ButtonOutline, Icon: lucide.ArrowRight, TextFunc: func() string { return job.Title }, OnPress: func() { open(job.ItemID) }},
				ui.Textf(func() string {
					phase := studioPhase(cx, protocol.BotItem{Status: job.Status, Studio: &protocol.StudioMission{Phase: job.Phase}})
					return fmt.Sprintf("%02d/%d  ·  %s  ·  %s", job.Stage+1, len(protocol.StudioCycle), job.Lead, phase)
				}, 13, ui.Medium, colors.Text))
			if job.Detail != "" {
				box.Children = append(box.Children, core.Text{Content: job.Detail, MaxLines: 3, StyleFunc: ui.Colored(colors.Muted)})
			}
		}
		return box
	})
}

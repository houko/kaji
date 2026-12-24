package gitview

import (
	"context"
	"fmt"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-onegit/gitview/gitstats"
)

const (
	statsTabOverview = iota
	statsTabBenchmark
)

type statsDialog struct {
	open       bool
	tab        int
	loading    bool
	generation uint64
	stats      gitstats.RepoStats
	err        string
	benchBusy  bool
	benchGen   uint64
	bench      *gitstats.BenchmarkResult
	benchErr   string
}

// openStatsDialog opens the Repository Statistics dialog and collects stats off-engine.
func (v *View) openStatsDialog() {
	if !v.available() {
		return
	}
	v.stats.open = true
	v.stats.tab = statsTabOverview
	v.stats.bench = nil
	v.stats.benchErr = ""
	v.reloadStats()
}

func (v *View) reloadStats() {
	v.stats.generation++
	gen := v.stats.generation
	v.stats.loading = true
	v.stats.err = ""
	v.invalidate()
	worktree := v.path
	h := v.git.host()
	go func() {
		res, err := gitstats.Collect(context.Background(), worktree, gitstats.Options{Ref: "--all", Host: h})
		v.dispatch(func() {
			if gen != v.stats.generation || v.closed {
				return
			}
			v.stats.loading = false
			if err != nil {
				v.stats.err = err.Error()
			} else {
				v.stats.stats = res
			}
			v.invalidate()
		})
	}()
}

func (v *View) runBenchmark() {
	if v.path == "" || v.stats.benchBusy {
		return
	}
	v.stats.benchGen++
	gen := v.stats.benchGen
	v.stats.benchBusy = true
	v.stats.benchErr = ""
	v.invalidate()
	worktree, h := v.path, v.git.host()
	go func() {
		res, err := gitstats.Benchmark(context.Background(), worktree, gitstats.Options{Host: h})
		v.dispatch(func() {
			if gen != v.stats.benchGen || v.closed {
				return
			}
			v.stats.benchBusy = false
			if err != nil {
				v.stats.benchErr = err.Error()
			} else {
				r := res
				v.stats.bench = &r
			}
			v.invalidate()
		})
	}()
}

// statsDialogView displays commit statistics charts and a repository benchmark tab.
func (v *View) statsDialogView(cx *core.Scope) core.Node {
	d := &v.stats
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 680, height: 540, testID: "stats-dialog",
		title:       func() string { return v.text("stats_title") },
		description: func() string { return v.text("stats_description") },
		body: func(cx *core.Scope) []core.Node {
			tabs := ui.Tabs[int]{
				Variant: ui.TabsSegmented, Label: v.text("stats_title"), TestID: "stats-tabs",
				Options: []ui.Option[int]{
					{Value: statsTabOverview, Label: v.text("stats_tab_overview")},
					{Value: statsTabBenchmark, Label: v.text("stats_tab_benchmark")},
				},
				Value: func() int { v.track(); return d.tab },
				OnChange: func(t int) {
					d.tab = t
					v.invalidate()
				},
			}
			refresh := v.iconButton(v.text("refresh"), lucide.RefreshCw, 26, nil,
				v.is(func() bool { return d.loading }), v.reloadStats, "stats-refresh")
			header := row(8, tabs, core.Spacer(), refresh)
			body := v.dynamic(func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				if d.tab == statsTabBenchmark {
					runBtn := ui.Button{Text: v.text("stats_run_benchmark"), Icon: lucide.Gauge, Variant: ui.ButtonPrimary, Size: ui.SizeSmall,
						TestID:   "stats-run-benchmark",
						Disabled: v.is(func() bool { return d.benchBusy }),
						OnPress:  v.runBenchmark}
					var content core.Node
					switch {
					case d.benchBusy:
						content = centered(busyNote(cx, v.text("stats_benchmark_running")))
					case d.benchErr != "":
						content = centered(dialogNote(d.benchErr, 13, colors.Danger))
					case d.bench != nil:
						b := d.bench
						metric := func(label, val string) core.Node {
							l := line(label, 12.5, ui.Regular, colors.Muted)
							l.Style.FlexGrow = 1
							vText := line(val, 12.5, ui.Bold, colors.Text)
							vText.Style.FontFamily = ui.Mono
							return row(8, l, vText)
						}
						content = core.View{TestID: "stats-benchmark-result", Style: core.Style{Gap: 8, Padding: core.All(12), CornerRadius: 8, BorderWidth: 1},
							StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border(), Background: colors.Surface()} },
							Children: []core.Node{
								metric("git status", formatDuration(b.StatusDuration)),
								metric("git rev-list --count --all", fmt.Sprintf("%s (%d)", formatDuration(b.RevListDuration), b.CommitCount)),
								metric("git for-each-ref", fmt.Sprintf("%s (%d)", formatDuration(b.ForEachRefDuration), b.RefCount)),
								hairline(cx),
								metric(v.text("stats_benchmark_total"), formatDuration(b.TotalDuration)),
							}}
					default:
						content = centered(muted(cx, v.text("stats_benchmark_hint"), 13))
					}
					return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 10}), Children: []core.Node{row(8, runBtn), content}}
				}

				if d.loading {
					return centered(busyNote(cx, v.text("loading_changes")))
				}
				if d.err != "" {
					return centered(dialogNote(d.err, 13, colors.Danger))
				}
				st := d.stats
				if st.TotalCommits == 0 {
					return centered(muted(cx, v.text("no_commits"), 13))
				}

				statCard := func(label, value string) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 2},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
						},
						Children: []core.Node{
							line(label, 11, ui.Regular, colors.Muted),
							line(value, 16, ui.Bold, colors.Text),
						},
					}
				}
				span := st.FirstCommit.Local().Format("2006-01-02") + " – " + st.LastCommit.Local().Format("2006-01-02")
				summary := core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
					statCard(v.text("stats_total_commits"), strconv.Itoa(st.TotalCommits)),
					statCard(v.text("stats_total_authors"), strconv.Itoa(st.TotalAuthors)),
					statCard(v.text("stats_date_span"), span),
				}}

				barRow := func(label string, count, maxVal int, suffix string) core.Node {
					pct := float32(0)
					if maxVal > 0 {
						pct = float32(count) / float32(maxVal) * 100
					}
					lbl := line(label, 12, ui.Regular, colors.Text)
					lbl.Style.Width, lbl.Style.FlexShrink = core.Pt(130), core.NoShrink
					track := core.View{
						Style: core.Style{FlexGrow: 1, Height: core.Pt(10), CornerRadius: 5, Overflow: core.Hidden},
						StyleFunc: func() core.Style {
							return core.Style{Background: ui.Alpha(colors.Text(), 0.08)}
						},
						Children: []core.Node{core.View{
							Style:     core.Style{Height: core.Pct(100), Width: core.Pct(pct), CornerRadius: 5},
							StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
						}},
					}
					val := line(suffix, 11.5, ui.Regular, colors.Muted)
					val.Style.Width, val.Style.FlexShrink, val.Style.TextAlign = core.Pt(78), core.NoShrink, core.TextAlignEnd
					return row(8, lbl, track, val)
				}

				// Top Contributors (up to 10).
				authorNodes := []core.Node{line(v.text("stats_contributors"), 12, ui.Bold, colors.Muted)}
				maxAuthor := 0
				if len(st.Authors) > 0 {
					maxAuthor = st.Authors[0].Commits
				}
				for i, a := range st.Authors {
					if i >= 10 {
						break
					}
					authorNodes = append(authorNodes, barRow(a.Name, a.Commits, maxAuthor, fmt.Sprintf("%d (%.0f%%)", a.Commits, a.Percentage)))
				}

				// By Weekday (Sun..Sat).
				weekdays := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
				maxDay := 0
				for _, c := range st.ByWeekday {
					if c > maxDay {
						maxDay = c
					}
				}
				dayNodes := []core.Node{line(v.text("stats_by_weekday"), 12, ui.Bold, colors.Muted)}
				for i, w := range weekdays {
					dayNodes = append(dayNodes, barRow(w, st.ByWeekday[i], maxDay, strconv.Itoa(st.ByWeekday[i])))
				}

				// By Hour (00..23 vertical bars).
				maxHour := 0
				for _, c := range st.ByHour {
					if c > maxHour {
						maxHour = c
					}
				}
				var hourCols []core.Node
				for h := range 24 {
					pct := float32(0)
					if maxHour > 0 {
						pct = float32(st.ByHour[h]) / float32(maxHour) * 100
					}
					bar := core.View{
						Style: core.Style{Width: core.Pct(100), Height: core.Pt(56), JustifyContent: core.JustifyEnd},
						Children: []core.Node{core.View{
							Style:     core.Style{Width: core.Pct(100), Height: core.Pct(pct), MinHeight: core.Pt(2), CornerRadius: 3},
							StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
						}},
					}
					lbl := ""
					if h%6 == 0 {
						lbl = fmt.Sprintf("%02d", h)
					}
					hourCols = append(hourCols, core.View{
						Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignCenter, Gap: 2},
						Children: []core.Node{bar, line(lbl, 9.5, ui.Regular, colors.Muted)},
					})
				}
				hourSection := column(6,
					line(v.text("stats_by_hour"), 12, ui.Bold, colors.Muted),
					core.View{Style: core.Style{Direction: core.Row, Gap: 3}, Children: hourCols},
				)

				// By Month (recent 12 months).
				months := st.ByMonth
				if len(months) > 12 {
					months = months[len(months)-12:]
				}
				maxMonth := 0
				for _, m := range months {
					if m.Commits > maxMonth {
						maxMonth = m.Commits
					}
				}
				monthNodes := []core.Node{line(v.text("stats_by_month"), 12, ui.Bold, colors.Muted)}
				for _, m := range months {
					monthNodes = append(monthNodes, barRow(m.Month, m.Commits, maxMonth, strconv.Itoa(m.Commits)))
				}

				return ui.ScrollView{
					TestID:       "stats-overview",
					Style:        ui.FillRest,
					ContentStyle: core.Style{Gap: 14, Padding: core.Edges{Right: 6}},
					Children: []core.Node{
						summary,
						column(4, authorNodes...),
						column(4, dayNodes...),
						hourSection,
						column(4, monthNodes...),
					},
				}
			})
			return []core.Node{header, hairline(cx), body}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{ui.Button{Text: v.text("close_details"), Variant: ui.ButtonPrimary, TestID: "close", OnPress: v.closeDialog(&d.open)}}
		}})
}

package screens

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Column widths of the cleanup table; the workspace, git and reason columns share the rest.
const (
	cleanupColCheck       = 28
	cleanupColVerdict     = 84
	cleanupColActivity    = 92
	cleanupColSize        = 76
	cleanupColReclaimable = 92
)

// cleanupView is the workspace cleanup on Projects' Cleanup tab: every worktree workspace with its verdict and evidence, facet chips, a sort, multi-select with the archive risk confirmation, per-row failures with retry, and the kept branches review (Orca Clean up workspaces).
func cleanupView(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	cl := app.Cleanup
	cx.Effect(func() {
		_ = app.ServerInfo.Get()
		cx.Untrack(cl.Load)
	})
	rows := core.NewMemoFunc(cx, cl.Rows, nil)
	compact := compactMemo(cx)
	// wide keeps a column only where the table has the width for it; a phone's row folds them into its title cell.
	wide := func(n core.Node) core.Node {
		return core.Show{When: func() bool { return !compact.Get() }, Then: func(*core.Scope) core.Node { return n }}
	}

	chip := core.Style{Padding: core.Symmetric(4, 10), CornerRadius: 999, BorderWidth: 1}
	if motion.Look.Use(cx) != nil {
		chip.Padding, chip.MinHeight, chip.JustifyContent = core.Symmetric(4, 16), core.Pt(44), core.JustifyCenter
	}
	facetChip := func(facet string, label func() string) core.Node {
		on := func() bool { return slices.Contains(cl.Facets.Get(), facet) }
		text := func() string { return label() + " " + strconv.Itoa(cl.FacetCount(facet)) }
		return motion.Button{
			TestID:    "cleanup-facet-" + facet,
			LabelFunc: text,
			OnPress:   func(core.PressEvent) { cl.ToggleFacet(facet) },
			Style:     chip,
			StyleFunc: func() core.Style {
				if on() {
					return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
				}
				return core.Style{Background: colors.Surface(), BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{core.Text{ContentFunc: text, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightMedium}}},
		}
	}

	toolbar := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)},
				Children: []core.Node{
					facetChip(state.CleanupFacetMerged, func() string { return locales.CleanupFacetMerged(cx) }),
					facetChip(state.CleanupFacetInactive, func() string { return locales.CleanupFacetInactive(cx) }),
					facetChip(state.CleanupFacetDirty, func() string { return locales.CleanupFacetDirty(cx) }),
					facetChip(state.CleanupFacetLarge, func() string { return locales.CleanupFacetLarge(cx) }),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)},
				Children: []core.Node{
					motion.Tabs[string]{
						TestID: "cleanup-sort",
						Size:   ui.SizeSmall,
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: state.CleanupSortVerdict, Label: locales.CleanupSortVerdict(cx), TestID: "cleanup-sort-verdict"},
								{Value: state.CleanupSortSize, Label: locales.CleanupSortSize(cx), TestID: "cleanup-sort-size"},
								{Value: state.CleanupSortActivity, Label: locales.CleanupSortActivity(cx), TestID: "cleanup-sort-activity"},
								{Value: state.CleanupSortName, Label: locales.CleanupSortName(cx), TestID: "cleanup-sort-name"},
							}
						},
						Value:    cl.Sort.Get,
						OnChange: cl.Sort.Set,
					},
					motion.Action{
						TestID:   "cleanup-scan",
						Icon:     lucide.HardDrive,
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						Disabled: func() bool { return cl.Scan.Get().Running },
						TextFunc: func() string {
							if s := cl.Scan.Get(); s.Running {
								return locales.CleanupScanning(cx, strconv.Itoa(s.Done), strconv.Itoa(s.Total))
							}
							return locales.CleanupScan(cx)
						},
						OnPress: cl.ScanSpace,
					},
					core.Show{
						When: func() bool { return len(cl.KeptBranches.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TestID:   "cleanup-review-branches",
								Icon:     lucide.GitBranch,
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								TextFunc: func() string { return locales.CleanupReviewBranches(cx, len(cl.KeptBranches.Get())) },
								OnPress:  func() { cl.KeptBranchesOpen.Set(true) },
							}
						},
					},
					motion.Action{
						TestID:   "cleanup-run-rules",
						Icon:     lucide.Play,
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						Busy:     cl.Running.Get,
						TextFunc: func() string { return locales.CleanupRunRules(cx) },
						OnPress:  cl.RunRules,
					},
					motion.Action{
						TestID:   "cleanup-selected",
						Icon:     lucide.Trash,
						Variant:  ui.ButtonDanger,
						Size:     ui.SizeSmall,
						Disabled: func() bool { return len(cl.Selected.Get()) == 0 || cl.Running.Get() },
						TextFunc: func() string { return locales.CleanupSelected(cx, len(cl.Selected.Get())) },
						OnPress:  cl.CleanUpSelected,
					},
				},
			},
		},
	}

	headerCell := func(label func() string, width core.Points, grow bool) core.Node {
		st := core.Style{Width: core.Pt(width), FlexShrink: core.NoShrink}
		if grow {
			st = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(width), MinWidth: core.Pt(0)}
		}
		return core.View{Style: st, Children: []core.Node{theme.Textf(label, 11.5, ui.Medium, colors.Muted)}}
	}
	allSelected := func() bool {
		r := rows.Get()
		if len(r) == 0 {
			return false
		}
		sel := cl.Selected.Get()
		for _, c := range r {
			if !slices.Contains(sel, c.WorkspaceID) {
				return false
			}
		}
		return true
	}
	header := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style {
			if compact.Get() {
				return phoneLine(cx, 8)
			}
			return core.Style{Padding: core.Symmetric(8, 14), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(cleanupColCheck), FlexShrink: core.NoShrink},
				Children: []core.Node{motion.Checkbox{
					TestID:    "cleanup-select-all",
					LabelFunc: func() string { return locales.CleanupSelectAll(cx) },
					Checked:   allSelected,
					OnChange:  cl.SelectAllRows,
				}},
			},
			headerCell(func() string { return locales.CleanupColWorkspace(cx) }, 180, true),
			headerCell(func() string { return locales.CleanupColVerdict(cx) }, cleanupColVerdict, false),
			wide(headerCell(func() string { return locales.CleanupColActivity(cx) }, cleanupColActivity, false)),
			wide(headerCell(func() string { return locales.CleanupColSize(cx) }, cleanupColSize, false)),
			wide(headerCell(func() string { return locales.CleanupColReclaimable(cx) }, cleanupColReclaimable, false)),
			wide(headerCell(func() string { return locales.CleanupColGit(cx) }, 140, true)),
			wide(headerCell(func() string { return locales.CleanupColReason(cx) }, 170, true)),
		},
	}

	return core.View{
		TestID: "fleet-cleanup",
		Style:  core.Style{Gap: 12},
		Children: []core.Node{
			toolbar,
			core.Show{
				When: func() bool { return cl.Err.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(cl.Err.Get, 12, ui.Regular, colors.Muted)
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					if compact.Get() {
						return core.Style{}
					}
					return core.Style{CornerRadius: 10, BorderWidth: 1, Overflow: core.Hidden, Background: colors.Surface(), BorderColor: colors.Border()}
				},
				Children: []core.Node{
					header,
					core.Show{
						When: func() bool { return len(rows.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "cleanup-empty",
								Style:  core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
								Children: []core.Node{theme.Textf(func() string {
									if cl.Preview.Get() == nil {
										return ""
									}
									return locales.CleanupEmpty(cx)
								}, 12.5, ui.Regular, colors.Muted)},
							}
						},
					},
					core.Each(rows.Get, func(c protocol.WorkspaceCleanupCandidate) string { return c.WorkspaceID },
						func(cx *core.Scope, item func() protocol.WorkspaceCleanupCandidate, _ func() int) core.Node {
							return cleanupRow(cx, app, item, compact.Get)
						}),
				},
			},
		},
	}
}

func cleanupRow(cx *core.Scope, app *state.AppState, item func() protocol.WorkspaceCleanupCandidate, compact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	cl := app.Cleanup
	id := item().WorkspaceID
	outcome := func() (protocol.WorkspaceCleanupRunRow, bool) {
		row, ok := cl.Outcomes.Get()[item().WorkspaceID]
		return row, ok
	}
	size := func(reclaimable bool) string {
		total, rec, ok := cl.CleanupSize(item())
		if !ok {
			return "—"
		}
		if reclaimable {
			return state.FormatBytes(uint64(rec))
		}
		return state.FormatBytes(uint64(total))
	}
	cell := func(width core.Points, child core.Node) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(width), FlexShrink: core.NoShrink}, Children: []core.Node{child}}
	}
	growCell := func(basis core.Points, children ...core.Node) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(basis), MinWidth: core.Pt(0), Gap: 2}, Children: children}
	}
	outcomeNode := func() core.Node {
		return core.Show{
			When: func() bool { _, ok := outcome(); return ok },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					TestID: "cleanup-outcome-" + id,
					Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								row, _ := outcome()
								return cleanupOutcomeLabel(cx, row)
							},
							MaxLines:  3,
							Style:     core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
							StyleFunc: func() core.Style { return core.Style{Color: colors.Danger()} },
						},
						motion.Action{
							TestID:   "cleanup-retry-" + id,
							Icon:     lucide.RotateCw,
							Variant:  ui.ButtonGhost,
							Size:     ui.SizeSmall,
							Disabled: cl.Running.Get,
							TextFunc: func() string { return locales.CleanupRetry(cx) },
							OnPress:  func() { cl.CleanUp([]string{item().WorkspaceID}) },
						},
					},
				}
			},
		}
	}
	wide := func(n core.Node) core.Node {
		return core.Show{When: func() bool { return !compact() }, Then: func(*core.Scope) core.Node { return n }}
	}
	return core.View{
		TestID: "cleanup-row-" + id,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style {
			if compact() {
				return phoneLine(cx, 10)
			}
			return core.Style{Padding: core.Symmetric(9, 14), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			cell(cleanupColCheck, motion.Checkbox{
				TestID:    "cleanup-select-" + id,
				LabelFunc: func() string { return locales.CleanupSelectRow(cx, item().Title) },
				Checked:   func() bool { return slices.Contains(cl.Selected.Get(), item().WorkspaceID) },
				OnChange:  func(on bool) { cl.ToggleSelected(item().WorkspaceID, on) },
			}),
			growCell(180,
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return item().Title },
							MaxLines:    1,
							Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
						},
						core.Show{
							When: func() bool { return item().Archived },
							Then: func(cx *core.Scope) core.Node {
								return motion.Badge{TextFunc: func() string { return locales.CleanupArchived(cx) }}
							},
						},
					},
				},
				core.Text{
					ContentFunc: func() string {
						c := item()
						return strings.Join(slices.DeleteFunc([]string{c.ProjectName, c.Branch}, func(s string) bool { return s == "" }), " · ")
					},
					MaxLines:  1,
					Style:     core.Style{FontSize: 11.5},
					StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
				},
				core.Show{When: compact, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 2}, Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								return strings.Join([]string{cleanupActivityLabel(cx, item().LastActivityAt), size(false), cleanupGitLabel(cx, item().Git)}, " · ")
							},
							MaxLines:  1,
							Style:     core.Style{FontSize: 11.5},
							StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
						},
						core.Text{
							ContentFunc: func() string { return cleanupReasonLabel(cx, item()) },
							MaxLines:    2,
							Style:       core.Style{FontSize: 12},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
						},
						outcomeNode(),
					}}
				}},
			),
			cell(cleanupColVerdict, motion.Badge{
				TextFunc:    func() string { return cleanupActionLabel(cx, item().Action) },
				VariantFunc: func() ui.BadgeVariant { return cleanupActionVariant(item().Action) },
			}),
			wide(cell(cleanupColActivity, theme.Textf(func() string { return cleanupActivityLabel(cx, item().LastActivityAt) }, 12, ui.Regular, colors.Muted))),
			wide(cell(cleanupColSize, theme.Textf(func() string { return size(false) }, 12, ui.Regular, colors.Text))),
			wide(cell(cleanupColReclaimable, theme.Textf(func() string { return size(true) }, 12, ui.Regular, colors.Muted))),
			wide(growCell(140, core.Text{
				ContentFunc: func() string { return cleanupGitLabel(cx, item().Git) },
				MaxLines:    2,
				Style:       core.Style{FontSize: 12},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
			})),
			wide(growCell(170,
				core.Text{
					ContentFunc: func() string { return cleanupReasonLabel(cx, item()) },
					MaxLines:    2,
					Style:       core.Style{FontSize: 12},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
				},
				outcomeNode(),
			)),
		},
	}
}

func cleanupActionLabel(cx *core.Scope, a protocol.WorkspaceCleanupAction) string {
	switch a {
	case protocol.CleanupDelete:
		return locales.CleanupActionDelete(cx)
	case protocol.CleanupArchive:
		return locales.CleanupActionArchive(cx)
	}
	return locales.CleanupActionKeep(cx)
}

func cleanupActionVariant(a protocol.WorkspaceCleanupAction) ui.BadgeVariant {
	switch a {
	case protocol.CleanupDelete:
		return ui.BadgeDanger
	case protocol.CleanupArchive:
		return ui.BadgeWarn
	}
	return ui.BadgeNeutral
}

func cleanupActivityLabel(cx *core.Scope, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	days := int(time.Since(t) / (24 * time.Hour))
	if days <= 0 {
		return locales.CleanupActiveToday(cx)
	}
	return locales.CleanupActiveDaysAgo(cx, days)
}

// cleanupGitLabel summarizes the git and pull request evidence: local work first, then the PR.
func cleanupGitLabel(cx *core.Scope, g protocol.WorkspaceCleanupGit) string {
	var parts []string
	switch {
	case !g.Checked:
		parts = append(parts, locales.CleanupKeepGitUnknown(cx))
	case g.Dirty:
		parts = append(parts, locales.ShellUncommitted(cx))
	default:
		parts = append(parts, locales.CleanupGitClean(cx))
	}
	if g.Unpushed > 0 {
		parts = append(parts, locales.ShellUnpushedCommits(cx, g.Unpushed))
	}
	if g.PRNumber > 0 {
		n := strconv.Itoa(g.PRNumber)
		switch g.PRState {
		case "merged":
			parts = append(parts, locales.CleanupPRMerged(cx, n))
		case "closed":
			parts = append(parts, locales.CleanupPRClosed(cx, n))
		default:
			parts = append(parts, locales.CleanupPROpen(cx, n))
		}
	}
	return strings.Join(parts, " · ")
}

func cleanupReasonText(cx *core.Scope, r protocol.WorkspaceCleanupReason) string {
	switch r {
	case protocol.CleanupReasonMerged:
		return locales.CleanupReasonMerged(cx)
	case protocol.CleanupReasonInactive:
		return locales.CleanupReasonInactive(cx)
	case protocol.CleanupReasonScheduleRun:
		return locales.CleanupReasonScheduleRun(cx)
	case protocol.CleanupReasonArenaLane:
		return locales.CleanupReasonArenaLane(cx)
	case protocol.CleanupReasonSwarmWorker:
		return locales.CleanupReasonSwarmWorker(cx)
	case protocol.CleanupReasonArchived:
		return locales.CleanupReasonArchived(cx)
	case protocol.CleanupReasonManual:
		return locales.CleanupReasonManual(cx)
	}
	return ""
}

// cleanupKeepText names why cleanup keeps a workspace.
func cleanupKeepText(cx *core.Scope, k protocol.WorkspaceCleanupKeepCause, daysLeft int, files *protocol.AtRiskLocalFiles, nested *protocol.NestedRepositories) string {
	switch k {
	case protocol.KeepNotRemovable:
		return locales.CleanupKeepNotRemovable(cx)
	case protocol.KeepProjectOff:
		return locales.CleanupKeepProjectOff(cx)
	case protocol.KeepRulesOff:
		return locales.CleanupKeepRulesOff(cx)
	case protocol.KeepPinned:
		return locales.CleanupKeepPinned(cx)
	case protocol.KeepWaiting:
		return locales.CleanupKeepWaiting(cx, daysLeft)
	case protocol.KeepRecentlyActive:
		return locales.CleanupKeepRecentlyActive(cx)
	case protocol.KeepSessionRunning:
		return locales.CleanupKeepSessionRunning(cx)
	case protocol.KeepTerminalRunning:
		return locales.CleanupKeepTerminalRunning(cx)
	case protocol.KeepSetupRunning:
		return locales.CleanupKeepSetupRunning(cx)
	case protocol.KeepScheduleRunning:
		return locales.CleanupKeepScheduleRunning(cx)
	case protocol.KeepSharedWorktree:
		return locales.CleanupKeepSharedWorktree(cx)
	case protocol.KeepOpenPR:
		return locales.CleanupKeepOpenPR(cx)
	case protocol.KeepUncommitted:
		return locales.ShellUncommitted(cx)
	case protocol.KeepUnpushed:
		return locales.CleanupKeepUnpushed(cx)
	case protocol.KeepUnmerged:
		return locales.CleanupKeepUnmerged(cx)
	case protocol.KeepLocalFiles:
		if files != nil && files.Total > 0 {
			return locales.ShellLocalFilesAtRisk(cx, files.Total, strings.Join(files.Sample(3), ", "))
		}
		return locales.CleanupKeepLocalFiles(cx)
	case protocol.KeepNestedRepository:
		switch {
		case nested != nil && len(nested.Unsaved) > 0:
			return locales.CleanupKeepNestedRepositoryAt(cx, strings.Join(nested.Unsaved, ", "))
		case nested != nil && len(nested.Unreadable) > 0:
			return locales.CleanupKeepNestedUnreadable(cx, strings.Join(nested.Unreadable, ", "))
		case nested != nil && nested.Unknown:
			return locales.CleanupKeepNestedUnknown(cx)
		}
		return locales.CleanupKeepNestedRepository(cx)
	case protocol.KeepGitUnknown:
		return locales.CleanupKeepGitUnknown(cx)
	case protocol.KeepAlreadyArchived:
		return locales.CleanupKeepAlreadyArchived(cx)
	case protocol.KeepWorkspaceMissing:
		return locales.CleanupKeepWorkspaceMissing(cx)
	case protocol.KeepNoRule:
		return locales.CleanupKeepNoRule(cx)
	}
	return ""
}

// cleanupReasonLabel is the rule that matched and, when the workspace stays, what keeps it.
func cleanupReasonLabel(cx *core.Scope, c protocol.WorkspaceCleanupCandidate) string {
	reason := cleanupReasonText(cx, c.Reason)
	keep := cleanupKeepText(cx, c.Keep, c.DaysLeft, c.LocalFiles, c.NestedRepositories)
	switch {
	case reason != "" && keep != "":
		return reason + " · " + keep
	case keep != "":
		return keep
	}
	return reason
}

// cleanupOutcomeLabel explains why the last run failed or kept a row the user picked.
func cleanupOutcomeLabel(cx *core.Scope, row protocol.WorkspaceCleanupRunRow) string {
	if row.Outcome == protocol.CleanupFailed {
		return locales.CleanupFailed(cx, row.Error)
	}
	return locales.CleanupKeptOnRun(cx, cleanupKeepText(cx, row.Keep, 0, nil, nil))
}

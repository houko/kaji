package screens

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// cleanupInactiveDayChoices are the inactivity thresholds the rules editor offers; 0 turns the rule off.
var cleanupInactiveDayChoices = []int{0, 7, 14, 30, 60, 90}

// settingsWorkspaceCleanup edits the daemon-wide workspace cleanup rules (Orca workspace cleanup policy, T3 Code storage cleanup).
func settingsWorkspaceCleanup(cx *core.Scope, app *state.AppState) core.Node {
	return hostSettings(cx, app, motion.FormSection{
		TitleFunc: func() string { return locales.SettingsCleanupTitle(cx) },
		Children: workspaceCleanupRuleRows(cx, "settings-cleanup",
			func() protocol.WorkspaceCleanupRules { return app.DaemonConfig.Get().WorkspaceCleanupRules() },
			app.SetWorkspaceCleanupRules,
			func(id string, row core.Node) core.Node { return settingItem(cx, app, "cleanup."+id, row) }),
	})
}

// settingsWorktrees is the folder new worktrees go to, above the rules that remove them.
func settingsWorktrees(cx *core.Scope, app *state.AppState) core.Node {
	return core.Group{
		core.Show{
			When: func() bool { return app.ServerInfo.Get().Features.WorktreeFolder },
			Then: func(cx *core.Scope) core.Node { return worktreeFolder(cx, app) },
		},
		settingsWorkspaceCleanup(cx, app),
	}
}

func worktreeFolder(cx *core.Scope, app *state.AppState) core.Node {
	last := app.DaemonConfig.GetUntracked().Worktrees.Root
	text := core.NewSignal(cx, last)
	// A folder saved here, refused by the daemon or set by another client replaces the field; a change to anything else keeps what is being typed.
	cx.Effect(func() {
		if v := app.DaemonConfig.Get().Worktrees.Root; v != last {
			last = v
			cx.Untrack(func() { text.Set(v) })
		}
	})
	save := func() {
		root := strings.TrimSpace(text.GetUntracked())
		text.Set(root)
		if root != app.DaemonConfig.GetUntracked().Worktrees.Root {
			app.UpdateDaemonConfig(func(c *protocol.DaemonConfig) { c.Worktrees.Root = root }, nil)
		}
	}
	return motion.FormSection{
		Children: []core.Node{settingItem(cx, app, "worktrees.folder", motion.FormRow{
			TitleFunc: func() string { return locales.SettingsWorktreeFolder(cx) },
			Control: motion.Input{
				TestID:          "settings-worktree-folder",
				Value:           text.Get,
				OnChange:        text.Set,
				OnBlur:          save,
				OnSubmit:        func(string) { save() },
				PlaceholderFunc: func() string { return locales.SettingsWorktreeFolderDefault(cx) },
				LabelFunc:       func() string { return locales.SettingsWorktreeFolder(cx) },
				StyleFunc:       fieldWidth(cx, 260),
			},
		})},
	}
}

// workspaceCleanupRuleRows edits one rule set: the daemon-wide rules in settings or a project's custom rules. testPrefix keeps the two editors' test ids apart, and item wraps each rule's row, by the rule's id, as settings makes its rows settings items.
func workspaceCleanupRuleRows(cx *core.Scope, testPrefix string, rules func() protocol.WorkspaceCleanupRules, set func(protocol.WorkspaceCleanupRules), item func(id string, row core.Node) core.Node) []core.Node {
	edit := func(fn func(*protocol.WorkspaceCleanupRules)) {
		r := rules()
		fn(&r)
		set(r)
	}
	toggle := func(id string, title, detail func() string, get func(protocol.WorkspaceCleanupRules) bool, put func(*protocol.WorkspaceCleanupRules, bool)) core.Node {
		return item(id, motion.FormRow{
			TitleFunc:  title,
			DetailFunc: detail,
			Control: motion.Switch{
				TestID:   testPrefix + "-" + id,
				Checked:  func() bool { return get(rules()) },
				OnChange: func(v bool) { edit(func(r *protocol.WorkspaceCleanupRules) { put(r, v) }) },
			},
		})
	}
	dayOptions := func() []ui.Option[int] {
		choices := cleanupInactiveDayChoices
		if cur := rules().Inactive.Days; !slices.Contains(choices, cur) {
			choices = append(slices.Clone(choices), cur)
			slices.Sort(choices)
		}
		out := make([]ui.Option[int], 0, len(choices))
		for _, d := range choices {
			label := locales.SettingsCleanupInactiveOff(cx)
			if d > 0 {
				label = locales.SettingsCleanupInactiveDays(cx, d)
			}
			out = append(out, ui.Option[int]{Value: d, Label: label})
		}
		return out
	}
	return []core.Node{
		toggle("merged", func() string { return locales.SettingsCleanupMerged(cx) }, func() string { return locales.SettingsCleanupMergedDetail(cx) },
			func(r protocol.WorkspaceCleanupRules) bool { return r.Merged },
			func(r *protocol.WorkspaceCleanupRules, v bool) { r.Merged = v }),
		item("inactive-days", motion.FormRow{
			TitleFunc: func() string { return locales.SettingsCleanupInactive(cx) },
			Control: motion.Select[int]{
				TestID:      testPrefix + "-inactive-days",
				Value:       func() int { return rules().Inactive.Days },
				OptionsFunc: dayOptions,
				OnChange:    func(v int) { edit(func(r *protocol.WorkspaceCleanupRules) { r.Inactive.Days = v }) },
			},
		}),
		core.Show{
			When: func() bool { return rules().Inactive.Days > 0 },
			Then: func(cx *core.Scope) core.Node {
				return item("inactive-action", motion.FormRow{
					TitleFunc: func() string { return locales.SettingsCleanupInactiveAction(cx) },
					Control: motion.Select[protocol.WorkspaceCleanupAction]{
						TestID: testPrefix + "-inactive-action",
						Value:  func() protocol.WorkspaceCleanupAction { return rules().InactiveAction() },
						OnChange: func(v protocol.WorkspaceCleanupAction) {
							edit(func(r *protocol.WorkspaceCleanupRules) { r.Inactive.Action = v })
						},
						Options: []ui.Option[protocol.WorkspaceCleanupAction]{
							{Value: protocol.CleanupArchive, Label: locales.SettingsCleanupActionArchive(cx)},
							{Value: protocol.CleanupDelete, Label: locales.SettingsCleanupActionDelete(cx)},
						},
					},
				})
			},
		},
		toggle("schedule-runs", func() string { return locales.SettingsCleanupScheduleRuns(cx) }, nil,
			func(r protocol.WorkspaceCleanupRules) bool { return r.FinishedScheduleRuns },
			func(r *protocol.WorkspaceCleanupRules, v bool) { r.FinishedScheduleRuns = v }),
		toggle("arena-lanes", func() string { return locales.SettingsCleanupArenaLanes(cx) }, nil,
			func(r protocol.WorkspaceCleanupRules) bool { return r.FinishedArenaLanes },
			func(r *protocol.WorkspaceCleanupRules, v bool) { r.FinishedArenaLanes = v }),
		toggle("swarm-workers", func() string { return locales.SettingsCleanupSwarmWorkers(cx) }, func() string { return locales.SettingsCleanupSwarmWorkersDetail(cx) },
			func(r protocol.WorkspaceCleanupRules) bool { return r.FinishedSwarmWorkers },
			func(r *protocol.WorkspaceCleanupRules, v bool) { r.FinishedSwarmWorkers = v }),
		item("keep-when", motion.FormRow{
			TitleFunc: func() string { return locales.SettingsCleanupKeepWhen(cx) },
			Control: motion.Select[protocol.WorkspaceCleanupKeepWhen]{
				TestID: testPrefix + "-keep-when",
				Value:  func() protocol.WorkspaceCleanupKeepWhen { return rules().EffectiveKeepWhen() },
				OnChange: func(v protocol.WorkspaceCleanupKeepWhen) {
					edit(func(r *protocol.WorkspaceCleanupRules) { r.KeepWhen = v })
				},
				Options: []ui.Option[protocol.WorkspaceCleanupKeepWhen]{
					{Value: protocol.KeepWhenAnyLocalFiles, Label: locales.SettingsCleanupKeepAnyLocal(cx)},
					{Value: protocol.KeepWhenUnpushed, Label: locales.SettingsCleanupKeepUnpushed(cx)},
					{Value: protocol.KeepWhenUncommitted, Label: locales.SettingsCleanupKeepUncommitted(cx)},
				},
			},
		}),
	}
}

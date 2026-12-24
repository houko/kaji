package gitview

import (
	"maps"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-onegit/gitview/hosting"
)

// repoSettingsDialog edits local Git identity, issue tracker rules, and
// merge/rebase defaults for the repository.
type repoSettingsDialog struct {
	open             bool
	loading          bool
	generation       uint64
	name, email      string
	effName          string
	effEmail         string
	rules            []hosting.IssueRule
	rulesCustomized  bool
	newPattern       string
	newURL           string
	ruleErr          string
	mergeChoice      mergeChoice
	rebaseAutostash  bool
	rebaseUpdateRefs bool
}

// openRepoSettings opens the Repository Settings dialog and reads the local
// Git user configuration off the engine.
func (v *View) openRepoSettings() {
	if !v.available() {
		return
	}
	v.repoSettings.generation++
	gen := v.repoSettings.generation
	root := v.pinnedRoot()
	_, customized := v.state.IssueRules[root]
	rules := append([]hosting.IssueRule(nil), v.effectiveIssueRules()...)
	v.repoSettings = repoSettingsDialog{
		open:             true,
		loading:          true,
		generation:       gen,
		rules:            rules,
		rulesCustomized:  customized,
		mergeChoice:      mergeChoice(v.state.MergeChoice),
		rebaseAutostash:  v.state.RebaseAutostash,
		rebaseUpdateRefs: v.state.RebaseUpdateRefs,
	}
	v.invalidate()
	worktree, git := v.path, v.git
	go func() {
		cfg, _ := git.LocalUserConfig(worktree)
		v.dispatch(func() {
			if gen != v.repoSettings.generation || !v.repoSettings.open || v.closed {
				return
			}
			v.repoSettings.loading = false
			v.repoSettings.name = cfg.LocalName
			v.repoSettings.email = cfg.LocalEmail
			v.repoSettings.effName = cfg.EffectiveName
			v.repoSettings.effEmail = cfg.EffectiveEmail
			v.edited()
			v.invalidate()
		})
	}()
}

// repoSettingsDialogView edits repository user.name/email, issue tracker rules,
// and merge/rebase defaults.
func (v *View) repoSettingsDialogView(cx *core.Scope) core.Node {
	d := &v.repoSettings
	addRule := func() {
		rule := hosting.IssueRule{Pattern: strings.TrimSpace(d.newPattern), URLTemplate: strings.TrimSpace(d.newURL)}
		if err := hosting.ValidateIssueRule(rule); err != nil {
			d.ruleErr = err.Error()
			v.edited()
			v.invalidate()
			return
		}
		d.rules = append(d.rules, rule)
		d.rulesCustomized = true
		d.newPattern, d.newURL, d.ruleErr = "", "", ""
		v.edited()
		v.invalidate()
	}
	save := func() {
		name, email := d.name, d.email
		mergeVal := int(d.mergeChoice)
		autostash, updateRefs := d.rebaseAutostash, d.rebaseUpdateRefs
		customized := d.rulesCustomized
		rulesCopy := append([]hosting.IssueRule(nil), d.rules...)
		root := v.pinnedRoot()
		d.open = false

		v.state.MergeChoice = mergeVal
		v.state.RebaseAutostash = autostash
		v.state.RebaseUpdateRefs = updateRefs
		if root != "" {
			next := maps.Clone(v.state.IssueRules)
			if customized {
				if next == nil {
					next = map[string][]hosting.IssueRule{}
				}
				next[root] = rulesCopy
			} else if next != nil {
				delete(next, root)
				if len(next) == 0 {
					next = nil
				}
			}
			v.state.IssueRules = next
		}
		v.saveState()
		v.invalidate()

		if v.canSync() {
			v.run(opRepoConfig, v.text("repo_settings_save_failed"), func(git Git, path string) error {
				return git.SetLocalUserConfig(path, name, email)
			})
		}
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 560, testID: "repo-settings-dialog",
		title:       func() string { return v.text("repo_settings_title") },
		description: func() string { return v.text("repo_settings_description") },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{v.dynamic(func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				if d.loading {
					return busyNote(cx, v.text("loading_changes"))
				}
				namePlaceholder := d.effName
				if namePlaceholder == "" {
					namePlaceholder = v.text("repo_user_name_placeholder")
				}
				emailPlaceholder := d.effEmail
				if emailPlaceholder == "" {
					emailPlaceholder = v.text("repo_user_email_placeholder")
				}
				identity := column(6,
					line(v.text("repo_settings_identity"), 12, ui.Bold, colors.Muted),
					formField(cx, remoteLabelWidth, v.text("repo_user_name"), nil,
						v.textField(&d.name, v.text("repo_user_name"), namePlaceholder, false, nil, "repo-user-name")),
					formField(cx, remoteLabelWidth, v.text("repo_user_email"), nil,
						v.textField(&d.email, v.text("repo_user_email"), emailPlaceholder, false, nil, "repo-user-email")),
				)

				var ruleRows []core.Node
				for i, r := range d.rules {
					idx := i
					pat := line(r.Pattern, 12, ui.Medium, colors.Text)
					pat.Style.FontFamily = ui.Mono
					tmpl := line(r.URLTemplate, 11.5, ui.Regular, colors.Muted)
					tmpl.Style.FlexGrow = 1
					del := v.iconButton(v.text("delete"), lucide.X, 22, nil, nil, func() {
						if idx < len(d.rules) {
							d.rules = append(d.rules[:idx], d.rules[idx+1:]...)
							d.rulesCustomized = true
							v.invalidate()
						}
					}, "issue-rule-delete-"+strconv.Itoa(idx))
					ruleRows = append(ruleRows, row(6, pat, tmpl, del))
				}
				if len(ruleRows) == 0 {
					ruleRows = append(ruleRows, muted(cx, v.text("issue_rules_empty"), 12))
				}
				addRow := row(6,
					v.textField(&d.newPattern, v.text("issue_rule_pattern"), `JIRA-(\d+)`, false, nil, "issue-rule-pattern"),
					v.textField(&d.newURL, v.text("issue_rule_url"), "https://jira.example.com/browse/JIRA-$1", false, addRule, "issue-rule-url"),
					ui.Button{Text: v.text("issue_rule_add"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "issue-rule-add", OnPress: addRule},
				)
				rulesHeader := row(6,
					line(v.text("repo_settings_issues"), 12, ui.Bold, colors.Muted),
					core.Spacer(),
					ui.Button{Text: v.text("issue_rules_reset"), Variant: ui.ButtonGhost, Size: ui.SizeSmall, TestID: "issue-rule-reset",
						OnPress: func() {
							d.rulesCustomized = false
							d.ruleErr = ""
							if repo, ok := v.defaultHostingRepo(); ok {
								d.rules = hosting.DefaultIssueRules(repo)
							} else {
								d.rules = nil
							}
							v.invalidate()
						}},
				)
				issueNodes := []core.Node{rulesHeader}
				issueNodes = append(issueNodes, ruleRows...)
				issueNodes = append(issueNodes, addRow)
				if d.ruleErr != "" {
					issueNodes = append(issueNodes, dialogNote(d.ruleErr, 12, colors.Danger))
				}
				issues := column(6, issueNodes...)

				mergeOpts := []ui.Option[mergeChoice]{
					{Value: mergeDefault, Label: v.text("ref_merge_default")},
					{Value: mergeNoFF, Label: v.text("ref_no_ff")},
					{Value: mergeSquash, Label: v.text("ref_merge_squash")},
					{Value: mergeNoCommit, Label: v.text("ref_merge_no_commit")},
				}
				defaults := column(6,
					line(v.text("repo_settings_defaults"), 12, ui.Bold, colors.Muted),
					formField(cx, remoteLabelWidth, v.text("ref_merge_type"), nil,
						selectField(v, &d.mergeChoice, v.text("ref_merge_type"), mergeOpts, nil, "repo-merge-type")),
					v.checkbox(&d.rebaseAutostash, v.text("rebase_autostash"), nil),
					v.checkbox(&d.rebaseUpdateRefs, v.text("rebase_update_refs"), nil),
				)
				return column(12, identity, hairline(cx), issues, hairline(cx), defaults)
			})}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("save"), func() bool { return !d.loading }, save, "confirm")}
		}})
}

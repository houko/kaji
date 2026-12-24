package gitview

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-onegit/gitview/gitflow"
)

// opGitFlow is the Git write initializing or running a Git Flow action.
const opGitFlow = "git-flow"

// GitFlowState remembers Fork's Git Flow finish options.
type GitFlowState struct {
	DeleteBranch    bool `yaml:"deleteBranch,omitempty" json:"deleteBranch,omitempty"`
	Rebase          bool `yaml:"rebase,omitempty" json:"rebase,omitempty"`
	NoFastForward   bool `yaml:"noFastForward,omitempty" json:"noFastForward,omitempty"`
	BackMergeMaster bool `yaml:"backMergeMaster,omitempty" json:"backMergeMaster,omitempty"`
}

// gitFlowAction identifies which Git Flow operation the dialog executes.
type gitFlowAction int

const (
	gfStartFeature gitFlowAction = iota
	gfFinishFeature
	gfStartRelease
	gfFinishRelease
	gfStartHotfix
	gfFinishHotfix
)

func (a gitFlowAction) isFinish() bool {
	return a == gfFinishFeature || a == gfFinishRelease || a == gfFinishHotfix
}

type gitFlowInitDialog struct {
	open       bool
	loading    bool
	generation uint64
	cfg        gitflow.Config
}

type gitFlowDialog struct {
	open            bool
	action          gitFlowAction
	name            string
	deleteBranch    bool
	rebase          bool
	noFastForward   bool
	backMergeMaster bool
	tagMessage      string
}

// openGitFlow opens either the Git Flow initialization dialog or the
// Git Flow workflow dialog depending on the repository's local config.
func (v *View) openGitFlow() {
	if !v.canSync() {
		return
	}
	if !v.repo.gitFlowInit {
		v.openGitFlowInit()
		return
	}
	cfg := v.repo.gitFlowCfg
	action, name := gfStartFeature, ""
	branch := v.tracking.Branch
	switch {
	case cfg.FeaturePrefix != "" && strings.HasPrefix(branch, cfg.FeaturePrefix):
		action, name = gfFinishFeature, strings.TrimPrefix(branch, cfg.FeaturePrefix)
	case cfg.ReleasePrefix != "" && strings.HasPrefix(branch, cfg.ReleasePrefix):
		action, name = gfFinishRelease, strings.TrimPrefix(branch, cfg.ReleasePrefix)
	case cfg.HotfixPrefix != "" && strings.HasPrefix(branch, cfg.HotfixPrefix):
		action, name = gfFinishHotfix, strings.TrimPrefix(branch, cfg.HotfixPrefix)
	}
	st := v.state.GitFlow
	v.gitFlow = gitFlowDialog{
		open:            true,
		action:          action,
		name:            name,
		deleteBranch:    st.DeleteBranch,
		rebase:          st.Rebase,
		noFastForward:   st.NoFastForward,
		backMergeMaster: st.BackMergeMaster,
	}
	v.invalidate()
}

// openGitFlowInit loads default Git Flow branch names off-engine and opens
// the initialization dialog.
func (v *View) openGitFlowInit() {
	if !v.canSync() {
		return
	}
	v.gitFlowInit.generation++
	gen := v.gitFlowInit.generation
	v.gitFlowInit = gitFlowInitDialog{open: true, loading: true, generation: gen}
	v.invalidate()
	worktree := v.path
	go func() {
		cfg := gitflow.Client{Host: v.git.host()}.DefaultConfig(context.Background(), worktree)
		v.dispatch(func() {
			if gen != v.gitFlowInit.generation || !v.gitFlowInit.open || v.closed {
				return
			}
			v.gitFlowInit.loading = false
			v.gitFlowInit.cfg = cfg
			v.edited()
			v.invalidate()
		})
	}()
}

// gitFlowInitDialogView configures prefixes and branches and initializes Git Flow.
func (v *View) gitFlowInitDialogView(cx *core.Scope) core.Node {
	d := &v.gitFlowInit
	ready := func() bool {
		return v.canSync() && !d.loading && strings.TrimSpace(d.cfg.Master) != "" && strings.TrimSpace(d.cfg.Develop) != ""
	}
	run := func() {
		if !ready() {
			return
		}
		cfg := d.cfg
		d.open = false
		v.run(opGitFlow, v.text("gitflow_init_failed"), func(git Git, path string) error {
			return gitflow.Client{Host: git.host()}.Init(context.Background(), path, cfg)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 460, testID: "gitflow-init-dialog",
		title:       func() string { return v.text("gitflow_init_title") },
		description: func() string { return v.text("gitflow_init_description") },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{v.dynamic(func(cx *core.Scope) core.Node {
				if d.loading {
					return busyNote(cx, v.text("loading_changes"))
				}
				return column(8,
					formField(cx, refLabelWidth, v.text("gitflow_master"), nil,
						v.textField(&d.cfg.Master, v.text("gitflow_master"), "main", false, nil, "gitflow-master")),
					formField(cx, refLabelWidth, v.text("gitflow_develop"), nil,
						v.textField(&d.cfg.Develop, v.text("gitflow_develop"), "develop", false, nil, "gitflow-develop")),
					formField(cx, refLabelWidth, v.text("gitflow_feature_prefix"), nil,
						v.textField(&d.cfg.FeaturePrefix, v.text("gitflow_feature_prefix"), "feature/", false, nil, "gitflow-feature-prefix")),
					formField(cx, refLabelWidth, v.text("gitflow_release_prefix"), nil,
						v.textField(&d.cfg.ReleasePrefix, v.text("gitflow_release_prefix"), "release/", false, nil, "gitflow-release-prefix")),
					formField(cx, refLabelWidth, v.text("gitflow_hotfix_prefix"), nil,
						v.textField(&d.cfg.HotfixPrefix, v.text("gitflow_hotfix_prefix"), "hotfix/", false, nil, "gitflow-hotfix-prefix")),
					formField(cx, refLabelWidth, v.text("gitflow_version_tag"), nil,
						v.textField(&d.cfg.VersionTagPrefix, v.text("gitflow_version_tag"), "v", false, func() {
							if ready() {
								run()
							}
						}, "gitflow-version-tag")),
				)
			})}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("gitflow_init_confirm"), ready, run, "confirm")}
		},
		confirm: func() {
			if ready() {
				run()
			}
		}})
}

// gitFlowDialogView runs Start/Finish Feature, Release, or Hotfix with
// remembered finish options.
func (v *View) gitFlowDialogView(cx *core.Scope) core.Node {
	d := &v.gitFlow
	ready := func() bool { return v.canSync() && strings.TrimSpace(d.name) != "" }
	run := func() {
		if !ready() {
			return
		}
		action, name := d.action, strings.TrimSpace(d.name)
		cfg := v.repo.gitFlowCfg
		opts := gitflow.FinishOptions{
			DeleteBranch:    d.deleteBranch,
			Rebase:          d.rebase,
			NoFastForward:   d.noFastForward,
			BackMergeMaster: d.backMergeMaster,
			TagMessage:      strings.TrimSpace(d.tagMessage),
		}
		if action.isFinish() {
			v.state.GitFlow = GitFlowState{
				DeleteBranch:    opts.DeleteBranch,
				Rebase:          opts.Rebase,
				NoFastForward:   opts.NoFastForward,
				BackMergeMaster: opts.BackMergeMaster,
			}
			v.saveState()
		}
		d.open = false
		v.run(opGitFlow, v.text("gitflow_action_failed"), func(git Git, path string) error {
			ctx, flow := context.Background(), gitflow.Client{Host: git.host()}
			switch action {
			case gfStartFeature:
				return flow.StartFeature(ctx, path, cfg, name)
			case gfFinishFeature:
				return flow.FinishFeature(ctx, path, cfg, name, opts)
			case gfStartRelease:
				return flow.StartRelease(ctx, path, cfg, name)
			case gfFinishRelease:
				return flow.FinishRelease(ctx, path, cfg, name, opts)
			case gfStartHotfix:
				return flow.StartHotfix(ctx, path, cfg, name)
			case gfFinishHotfix:
				return flow.FinishHotfix(ctx, path, cfg, name, opts)
			}
			return nil
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 480, testID: "gitflow-dialog",
		title:       func() string { return v.text("gitflow_title") },
		description: func() string { return v.text("gitflow_description") },
		body: func(cx *core.Scope) []core.Node {
			actionOpts := []ui.Option[gitFlowAction]{
				{Value: gfStartFeature, Label: v.text("gitflow_start_feature")},
				{Value: gfFinishFeature, Label: v.text("gitflow_finish_feature")},
				{Value: gfStartRelease, Label: v.text("gitflow_start_release")},
				{Value: gfFinishRelease, Label: v.text("gitflow_finish_release")},
				{Value: gfStartHotfix, Label: v.text("gitflow_start_hotfix")},
				{Value: gfFinishHotfix, Label: v.text("gitflow_finish_hotfix")},
			}
			return []core.Node{
				formField(cx, refLabelWidth, v.text("gitflow_action_label"), nil,
					selectField(v, &d.action, v.text("gitflow_action_label"), actionOpts, nil, "gitflow-action")),
				formField(cx, refLabelWidth, v.text("gitflow_name_label"), nil,
					v.textField(&d.name, v.text("gitflow_name_label"), v.text("gitflow_name_placeholder"), true, func() {
						if ready() {
							run()
						}
					}, "gitflow-name")),
				core.Show{When: func() bool { v.watch(); return d.action.isFinish() }, Then: func(cx *core.Scope) core.Node {
					return column(6,
						v.formOption(refLabelWidth, &d.deleteBranch, v.text("gitflow_delete_branch"), nil),
						v.formOption(refLabelWidth, &d.noFastForward, v.text("gitflow_no_ff"), nil),
						core.Show{When: func() bool { v.watch(); return d.action == gfFinishFeature }, Then: func(cx *core.Scope) core.Node {
							return v.formOption(refLabelWidth, &d.rebase, v.text("gitflow_rebase"), nil)
						}},
						core.Show{When: func() bool { v.watch(); return d.action == gfFinishRelease || d.action == gfFinishHotfix }, Then: func(cx *core.Scope) core.Node {
							return column(6,
								v.formOption(refLabelWidth, &d.backMergeMaster, v.text("gitflow_back_merge"), nil),
								formField(cx, refLabelWidth, v.text("gitflow_tag_message"), nil,
									v.textField(&d.tagMessage, v.text("gitflow_tag_message"), v.text("gitflow_tag_placeholder"), false, nil, "gitflow-tag-message")),
							)
						}},
					)
				}},
			}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("gitflow_run"), ready, run, "confirm")}
		},
		confirm: func() {
			if ready() {
				run()
			}
		}})
}

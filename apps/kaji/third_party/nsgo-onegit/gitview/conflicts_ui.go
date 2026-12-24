package gitview

import (
	"bytes"
	"errors"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// conflictResolverDialog holds the 3-way conflict resolution modal state.
type conflictResolverDialog struct {
	open       bool
	loading    bool
	generation uint64
	top        string
	relPath    string
	// worktree is the file's text the blocks were read from.
	worktree []byte
	base     []byte
	ours     []byte
	theirs   []byte
	blocks   []ConflictBlock
	err      string
}

// openConflictResolver loads the conflicted file's worktree text and index
// stages off the engine and opens the 3-way conflict resolver dialog.
func (v *View) openConflictResolver(top, relPath string) {
	if !v.canStage() || relPath == "" {
		return
	}
	v.conflictResolver.generation++
	gen := v.conflictResolver.generation
	v.conflictResolver = conflictResolverDialog{
		open:       true,
		loading:    true,
		generation: gen,
		top:        top,
		relPath:    relPath,
	}
	v.invalidate()
	git := v.git
	go func() {
		worktreeData, err := git.WorktreeFile(top, relPath)
		var base, ours, theirs []byte
		if err == nil {
			base, ours, theirs, _ = git.ConflictStages(top, relPath)
		}
		var blocks []ConflictBlock
		if err == nil {
			blocks = ParseConflictBlocks(string(worktreeData))
		}
		v.dispatch(func() {
			if gen != v.conflictResolver.generation || !v.conflictResolver.open || v.closed {
				return
			}
			v.conflictResolver.loading = false
			if err != nil {
				v.conflictResolver.err = err.Error()
			} else {
				v.conflictResolver.worktree = worktreeData
				v.conflictResolver.base = base
				v.conflictResolver.ours = ours
				v.conflictResolver.theirs = theirs
				v.conflictResolver.blocks = blocks
			}
			v.invalidate()
		})
	}()
}

// launchExternalDiff invokes Options.OpenExternalDiff with the file's
// before and after bytes, loading them off-engine when needed.
func (v *View) launchExternalDiff(p *filePane, f FileChange) {
	if v.opts.OpenExternalDiff == nil {
		return
	}
	fn := v.opts.OpenExternalDiff
	if p != nil && p.compared && fileKey(p.file) == fileKey(f) {
		fn(f.OldPath, append([]byte(nil), p.before...), f.Path, append([]byte(nil), p.after...))
		return
	}
	changes, git := p.changes, v.git
	title := v.text("external_diff_failed")
	go func() {
		before, after, err := git.FileVersions(changes, f)
		if err != nil {
			v.showFileActionError(title, err)
			return
		}
		v.dispatch(func() {
			if !v.closed {
				fn(f.OldPath, before, f.Path, after)
			}
		})
	}()
}

// launchExternalMerge loads :1:/:2:/:3: stages off-engine and invokes
// Options.OpenExternalMerge for a conflicted file.
func (v *View) launchExternalMerge(top, relPath string) {
	if v.opts.OpenExternalMerge == nil || top == "" || relPath == "" {
		return
	}
	fn, git := v.opts.OpenExternalMerge, v.git
	go func() {
		base, ours, theirs, _ := git.ConflictStages(top, relPath)
		v.dispatch(func() {
			if !v.closed {
				fn(top, relPath, base, ours, theirs)
			}
		})
	}()
}

// conflictResolverDialogView presents per-hunk 3-way conflict resolution
// cards with Ours / Theirs / Both choices and a Save & Stage confirmation.
func (v *View) conflictResolverDialogView(cx *core.Scope) core.Node {
	d := &v.conflictResolver
	setAll := func(choice ConflictChoice) {
		for i := range d.blocks {
			if d.blocks[i].IsConflict {
				d.blocks[i].Choice = choice
			}
		}
		v.invalidate()
	}
	ready := func() bool {
		if d.loading || d.err != "" || !v.canStage() {
			return false
		}
		_, unresolved := ConflictHunkCount(d.blocks)
		return unresolved == 0
	}
	saveAndStage := func() {
		if !ready() {
			return
		}
		top, relPath, read := d.top, d.relPath, d.worktree
		changed := errors.New(v.text("file_changed_since"))
		resolved := []byte(BuildResolvedText(d.blocks))
		d.open = false
		v.syncRepository("resolve", v.text("resolve_failed"), func(git Git, _ string) error {
			if now, err := git.WorktreeFile(top, relPath); err != nil {
				return err
			} else if !bytes.Equal(now, read) {
				return changed
			}
			return git.WriteAndStageConflict(top, relPath, resolved)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 720, height: 560, testID: "conflict-resolver-dialog",
		title: func() string { return v.textf("conflict_resolver_title", map[string]any{"Path": d.relPath}) },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{v.dynamic(func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				if d.loading {
					return centered(busyNote(cx, v.text("loading_changes")))
				}
				if d.err != "" {
					return centered(dialogNote(d.err, 13, colors.Danger))
				}
				total, unresolved := ConflictHunkCount(d.blocks)
				summary := v.textf("conflict_hunks_remaining", map[string]any{"Remaining": unresolved, "Total": total})
				if total == 0 {
					summary = v.text("conflict_no_markers")
				}
				topControls := []core.Node{
					muted(cx, summary, 12),
					core.Spacer(),
					ui.Button{Text: v.text("conflict_all_ours"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "conflict-all-ours",
						OnPress: func() { setAll(ChoiceOurs) }},
					ui.Button{Text: v.text("conflict_all_theirs"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "conflict-all-theirs",
						OnPress: func() { setAll(ChoiceTheirs) }},
				}
				if v.opts.OpenExternalMerge != nil {
					topControls = append(topControls, ui.Button{
						Text: v.text("open_external_merge"), Icon: lucide.ExternalLink, Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
						TestID: "conflict-external-merge",
						OnPress: func() {
							v.opts.OpenExternalMerge(d.top, d.relPath, append([]byte(nil), d.base...), append([]byte(nil), d.ours...), append([]byte(nil), d.theirs...))
						},
					})
				}
				toolbar := row(6, topControls...)

				var items []core.Node
				hunkIdx := 0
				for i := range d.blocks {
					b := d.blocks[i]
					if !b.IsConflict {
						trimmed := strings.TrimRight(b.Text, "\n")
						if trimmed == "" {
							continue
						}
						items = append(items, core.View{
							Style: core.Style{Padding: core.Symmetric(4, 8), CornerRadius: 4},
							StyleFunc: func() core.Style {
								return core.Style{Background: ui.Alpha(colors.Text(), 0.03)}
							},
							Children: []core.Node{core.Text{Content: trimmed, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}, StyleFunc: textStyle(colors.Muted)}},
						})
						continue
					}
					blockIdx := i
					hIdx := hunkIdx
					hunkIdx++
					oursLabel := b.OursLabel
					if oursLabel == "" {
						oursLabel = v.text("conflict_ours_label")
					}
					theirsLabel := b.TheirsLabel
					if theirsLabel == "" {
						theirsLabel = v.text("conflict_theirs_label")
					}
					choiceBtn := func(label string, choice ConflictChoice, testID string) core.Node {
						active := b.Choice == choice
						variant := ui.ButtonSecondary
						if active {
							variant = ui.ButtonPrimary
						}
						return ui.Button{Text: label, Variant: variant, Size: ui.SizeSmall, TestID: testID,
							OnPress: func() {
								if blockIdx < len(d.blocks) {
									d.blocks[blockIdx].Choice = choice
									v.invalidate()
								}
							}}
					}
					sideBox := func(title, body string, tint func() core.Color) core.Node {
						display := strings.TrimRight(body, "\n")
						if display == "" {
							display = v.text("conflict_empty_side")
						}
						return core.View{
							Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1, Gap: 4},
							StyleFunc: func() core.Style {
								return core.Style{Background: ui.Alpha(tint(), 0.08), BorderColor: ui.Alpha(tint(), 0.3)}
							},
							Children: []core.Node{
								line(title, 11, ui.Bold, tint),
								core.Text{Content: display, Selectable: core.SelectableOn, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}, StyleFunc: textStyle(colors.Text)},
							},
						}
					}
					header := row(6,
						line(v.textf("conflict_hunk_label", map[string]any{"Index": hIdx + 1}), 12, ui.Bold, colors.Text),
						core.Spacer(),
						choiceBtn(v.text("resolve_ours"), ChoiceOurs, "conflict-ours-"+strconv.Itoa(hIdx)),
						choiceBtn(v.text("resolve_theirs"), ChoiceTheirs, "conflict-theirs-"+strconv.Itoa(hIdx)),
						choiceBtn(v.text("resolve_both"), ChoiceBoth, "conflict-both-"+strconv.Itoa(hIdx)),
					)
					sides := core.View{Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{sideBox(oursLabel, b.Ours, colors.Up), sideBox(theirsLabel, b.Theirs, colors.Accent)}}
					cardChildren := []core.Node{header, sides}
					if b.Choice != ChoiceNone {
						preview := strings.TrimRight(BuildResolvedText([]ConflictBlock{b}), "\n")
						if preview == "" {
							preview = v.text("conflict_empty_side")
						}
						cardChildren = append(cardChildren, core.View{
							Style: core.Style{Padding: core.Symmetric(6, 8), CornerRadius: 6, BorderWidth: 1, Gap: 2},
							StyleFunc: func() core.Style {
								return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
							},
							Children: []core.Node{
								line(v.text("conflict_result_label"), 11, ui.Bold, colors.Muted),
								core.Text{Content: preview, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}, StyleFunc: textStyle(colors.Text)},
							},
						})
					}
					items = append(items, core.View{
						TestID: "conflict-hunk-" + strconv.Itoa(hIdx),
						Style:  core.Style{Padding: core.All(8), CornerRadius: 8, BorderWidth: 1, Gap: 6},
						StyleFunc: func() core.Style {
							border := colors.Warn()
							if b.Choice != ChoiceNone {
								border = colors.Up()
							}
							return core.Style{BorderColor: ui.Alpha(border, 0.5), Background: colors.Surface()}
						},
						Children: cardChildren,
					})
				}
				scroll := ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 8, Padding: core.Edges{Right: 4}}, Children: items}
				return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: []core.Node{toolbar, hairline(cx), scroll}}
			})}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("conflict_save_and_stage"), ready, saveAndStage, "confirm")}
		}})
}

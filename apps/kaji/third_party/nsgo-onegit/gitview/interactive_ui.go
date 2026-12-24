package gitview

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// allRebaseActions lists interactive rebase actions in Fork's order.
var allRebaseActions = []RebaseAction{
	RebasePick,
	RebaseReword,
	RebaseEdit,
	RebaseSquash,
	RebaseFixup,
	RebaseDrop,
}

// interactiveRebaseDialog edits the commits from a base to the checked out
// branch and the action each one takes.
type interactiveRebaseDialog struct {
	open, loading bool
	generation    uint64
	editRev       uint64
	base          string
	rows          []RebaseCommit
	initial       []RebaseCommit
	err           string
	autostash     bool
	selected      int
}

// rebaseActionLabel names an action.
func (v *View) rebaseActionLabel(action RebaseAction) string {
	switch action {
	case RebaseReword:
		return v.text("rebase_reword")
	case RebaseEdit:
		return v.text("rebase_edit")
	case RebaseSquash:
		return v.text("rebase_squash")
	case RebaseFixup:
		return v.text("rebase_fixup")
	case RebaseDrop:
		return v.text("rebase_drop")
	}
	return v.text("rebase_pick")
}

// rebaseActionKey returns a stable lowercase identifier for TestIDs.
func rebaseActionKey(action RebaseAction) string {
	switch action {
	case RebaseReword:
		return "reword"
	case RebaseEdit:
		return "edit"
	case RebaseSquash:
		return "squash"
	case RebaseFixup:
		return "fixup"
	case RebaseDrop:
		return "drop"
	}
	return "pick"
}

// openInteractiveRebase reads the commits from base to HEAD and opens the
// action list.
func (v *View) openInteractiveRebase(base string) {
	v.openInteractiveRebaseWithActions(base, nil)
}

// openInteractiveRebaseWithActions opens interactive rebase from base (or
// rebaseRoot to include the root commit) with optional preset actions keyed by
// commit hash.
func (v *View) openInteractiveRebaseWithActions(base string, initialActions map[string]RebaseAction) {
	if !v.canSync() || v.repo.head == "" {
		return
	}
	d := &v.interactive
	d.open, d.loading, d.base, d.err, d.rows, d.initial = true, true, base, "", nil, nil
	d.autostash = v.state.RebaseAutostash
	d.selected = 0
	d.generation++
	d.editRev++
	generation, git, path := d.generation, v.git, v.path
	v.invalidate()
	go func() {
		commits, err := git.RebaseCommits(path, base)
		v.dispatch(func() {
			if generation != d.generation || v.closed {
				return
			}
			d.loading = false
			if err != nil {
				d.err = err.Error()
			} else {
				selected := 0
				for idx, commit := range commits {
					msg := fullMessage(commit)
					d.initial = append(d.initial, RebaseCommit{Commit: commit, Action: RebasePick, Message: msg})
					action := RebasePick
					if a, ok := initialActions[commit.Hash]; ok {
						if idx > 0 || (a != RebaseSquash && a != RebaseFixup) {
							action = a
							selected = idx
						}
					}
					d.rows = append(d.rows, RebaseCommit{Commit: commit, Action: action, Message: msg})
				}
				d.selected = selected
				d.editRev++
			}
			v.invalidate()
		})
	}()
}

// setRebaseAction updates row i's rebase action, selecting i and refreshing
// the dialog immediately.
func (v *View) setRebaseAction(i int, act RebaseAction) {
	d := &v.interactive
	if i < 0 || i >= len(d.rows) {
		return
	}
	if i == 0 && (act == RebaseSquash || act == RebaseFixup) {
		return
	}
	d.rows[i].Action = act
	d.selected = i
	d.editRev++
	v.invalidate()
}

// moveRebaseRow moves the row at from to index to, keeping the first row valid
// (never squash/fixup) and refreshing the dialog immediately.
func (v *View) moveRebaseRow(from, to int) {
	d := &v.interactive
	if from == to || from < 0 || from >= len(d.rows) || to < 0 || to >= len(d.rows) {
		return
	}
	moved := d.rows[from]
	if from < to {
		copy(d.rows[from:to], d.rows[from+1:to+1])
	} else {
		copy(d.rows[to+1:from+1], d.rows[to:from])
	}
	d.rows[to] = moved
	if d.rows[0].Action == RebaseSquash || d.rows[0].Action == RebaseFixup {
		d.rows[0].Action = RebasePick
	}
	d.selected = to
	d.editRev++
	v.invalidate()
}

// resetInteractiveRebase restores the original commit order and sets every row
// back to Pick with its original commit message.
func (v *View) resetInteractiveRebase() {
	d := &v.interactive
	if len(d.initial) == 0 {
		return
	}
	d.rows = append([]RebaseCommit(nil), d.initial...)
	d.selected = 0
	d.editRev++
	v.invalidate()
}

// runInteractiveRebase replays the dialog's rows.
func (v *View) runInteractiveRebase() {
	d := &v.interactive
	if len(d.rows) == 0 {
		return
	}
	rows, base, autostash := append([]RebaseCommit(nil), d.rows...), d.base, d.autostash
	if autostash != v.state.RebaseAutostash {
		v.state.RebaseAutostash = autostash
		v.saveState()
	}
	d.open = false
	v.run(opRebase, v.text("ref_rebase_failed"), func(git Git, path string) error {
		return git.InteractiveRebase(path, base, rows, autostash)
	})
}

// rebaseActionColors returns the background, border and foreground colors for
// a rebase action pill, following Fork's visual hierarchy.
func rebaseActionColors(cx *core.Scope, action RebaseAction) (bg, border, fg core.Color) {
	colors := ui.ColorsOf(cx)
	tints := ui.TintsOf(cx)
	switch action {
	case RebaseReword:
		return tints.Accent(), ui.Alpha(colors.Accent(), 0.45), colors.Accent()
	case RebaseEdit:
		return tints.Warn(), ui.Alpha(colors.Warn(), 0.45), colors.Warn()
	case RebaseSquash, RebaseFixup:
		return tints.Info(), ui.Alpha(colors.Info(), 0.45), colors.Info()
	case RebaseDrop:
		return tints.Danger(), ui.Alpha(colors.Danger(), 0.45), colors.Danger()
	default:
		return colors.Raised(), colors.Border(), colors.Text()
	}
}

// rebaseRowSubject returns the first line to display for row r, reflecting live
// edits when Reword or Squash is active.
func rebaseRowSubject(r *RebaseCommit) string {
	if (r.Action == RebaseReword || r.Action == RebaseSquash) && strings.TrimSpace(r.Message) != "" {
		first, _, _ := strings.Cut(strings.TrimLeft(r.Message, "\r\n"), "\n")
		first = strings.TrimRight(first, "\r")
		if strings.TrimSpace(first) != "" {
			return first
		}
	}
	return r.Commit.Subject
}

// rebaseActionMenu returns the 6 action items for row i.
func (v *View) rebaseActionMenu(i int) []core.MenuItem {
	d := &v.interactive
	if i < 0 || i >= len(d.rows) {
		return nil
	}
	cur := d.rows[i].Action
	items := make([]core.MenuItem, 0, len(allRebaseActions))
	for _, a := range allRebaseActions {
		act := a
		disabled := i == 0 && (act == RebaseSquash || act == RebaseFixup)
		items = append(items, core.MenuItem{
			Label:     v.rebaseActionLabel(act),
			Checkable: true,
			Checked:   cur == act,
			Disabled:  disabled,
			OnSelect:  func() { v.setRebaseAction(i, act) },
		})
	}
	return items
}

// interactiveRebaseSubtitle formats the dialog subtitle showing branch, base,
// and commit count.
func (v *View) interactiveRebaseSubtitle() string {
	d := &v.interactive
	args := map[string]any{
		"Current": v.checkedOutName(),
		"Name":    v.commitLabel(d.base),
		"Count":   len(d.rows),
	}
	if d.loading {
		if d.base == rebaseRoot {
			return v.textf("interactive_rebase_subtitle_root_loading", args)
		}
		return v.textf("interactive_rebase_subtitle_loading", args)
	}
	if d.base == rebaseRoot {
		return v.textf("interactive_rebase_subtitle_root", args)
	}
	return v.textf("interactive_rebase_subtitle", args)
}

// interactiveRebaseDialogView shows the commits and the action each takes,
// styled after Fork's Interactive Rebase window.
func (v *View) interactiveRebaseDialogView(cx *core.Scope) core.Node {
	d := &v.interactive
	ready := func() bool { return !d.loading && len(d.rows) > 0 && v.canSync() }
	return v.dialogNode(cx, dialogSpec{
		open:        &d.open,
		width:       780,
		height:      580,
		testID:      "interactive-rebase-dialog",
		title:       func() string { return v.text("interactive_rebase_title") },
		description: func() string { return v.interactiveRebaseSubtitle() },
		body: func(cx *core.Scope) []core.Node {
			colors := ui.ColorsOf(cx)
			headerAction := line(v.text("rebase_col_action"), 11, ui.Bold, colors.Muted)
			headerAction.Style.Width, headerAction.Style.FlexShrink = core.Pt(92), core.NoShrink
			headerCommit := line(v.text("rebase_col_commit"), 11, ui.Bold, colors.Muted)
			headerCommit.Style.FlexGrow = 1
			headerAuthor := line(v.text("rebase_col_author"), 11, ui.Bold, colors.Muted)
			headerAuthor.Style.Width, headerAuthor.Style.FlexShrink, headerAuthor.Style.TextAlign = core.Pt(112), core.NoShrink, core.TextAlignEnd
			headerSpacer := core.View{Style: core.Style{Width: core.Pt(56), FlexShrink: core.NoShrink}}
			colHeader := core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
					Height:     core.Pt(28),
					Padding:    core.Symmetric(0, 10),
					FlexShrink: core.NoShrink,
				},
				StyleFunc: fillStyle(colors.Inset),
				Children:  []core.Node{headerAction, headerCommit, headerAuthor, headerSpacer},
			}

			listKey := func() string {
				v.track()
				return fmt.Sprint(d.loading, d.err, len(d.rows), d.generation, d.editRev)
			}
			listContent := region(cx, listKey, func(cx *core.Scope) core.Node {
				switch {
				case d.loading:
					return centered(spinner(24))
				case d.err != "":
					return centered(dialogNote(d.err, 13, colors.Danger))
				case len(d.rows) == 0:
					return centered(muted(cx, v.text("interactive_rebase_empty"), 13))
				}
				rows := make([]core.Node, 0, len(d.rows))
				for i := range d.rows {
					rows = append(rows, v.interactiveRebaseRow(cx, i))
				}
				return ui.ScrollView{
					Style:        ui.FillRest,
					ContentStyle: core.Style{Gap: 2, Padding: core.All(4)},
					Children:     rows,
				}
			})

			listFrame := core.View{
				Style: core.Style{
					FlexGrow:     1,
					FlexShrink:   core.Shrink(1),
					MinHeight:    core.Pt(0),
					CornerRadius: 8,
					BorderWidth:  1,
					Overflow:     core.Hidden,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColor: colors.Border(), Background: colors.Background()}
				},
				Children: []core.Node{colHeader, hairline(cx), listContent},
			}

			// Quick Action Bar for the selected commit right below the list.
			quickKey := func() string {
				v.track()
				return fmt.Sprint(d.loading, len(d.rows), d.selected, d.generation, d.editRev)
			}
			quickBar := region(cx, quickKey, func(cx *core.Scope) core.Node {
				return v.interactiveRebaseQuickBar(cx)
			})

			// Commit message editor shown whenever the selected row is Reword or Squash.
			msgKey := func() string {
				v.track()
				if d.selected >= 0 && d.selected < len(d.rows) {
					act := d.rows[d.selected].Action
					if act == RebaseReword || act == RebaseSquash {
						return fmt.Sprint(d.selected, d.rows[d.selected].Commit.Hash, act, d.generation, d.editRev)
					}
				}
				return ""
			}
			message := region(cx, msgKey, func(cx *core.Scope) core.Node {
				if d.selected < 0 || d.selected >= len(d.rows) {
					return nil
				}
				r := &d.rows[d.selected]
				if r.Action != RebaseReword && r.Action != RebaseSquash {
					return nil
				}
				labelKey := "interactive_rebase_message"
				if r.Action == RebaseSquash {
					labelKey = "interactive_rebase_squash_message"
				}
				return column(4,
					muted(cx, v.textf(labelKey, map[string]any{"Name": r.Commit.Subject}), 12),
					ui.Input{
						Multiline: true,
						Label:     v.text("commit_message_label"),
						TestID:    "reword-message",
						Value:     func() string { v.watch(); return r.Message },
						OnChange:  func(s string) { r.Message = s; v.edited() },
						Style:     core.Style{FontSize: 12, MinHeight: core.Pt(56), MaxHeight: core.Pt(110)},
					},
				)
			})

			return []core.Node{listFrame, quickBar, message}
		},
		actions: func(cx *core.Scope) []core.Node {
			autostash := v.checkbox(&d.autostash, v.text("rebase_autostash"), nil)
			resetBtn := ui.Button{
				Text:     v.text("rebase_reset"),
				Variant:  ui.ButtonGhost,
				TestID:   "rebase-reset",
				Disabled: v.is(func() bool { return d.loading || len(d.initial) == 0 }),
				OnPress:  v.resetInteractiveRebase,
			}
			footer := core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Width:      core.Pct(100),
					Gap:        8,
				},
				Children: []core.Node{
					autostash,
					resetBtn,
					core.Spacer(),
					v.cancelButton(&d.open),
					v.confirmButton(v.text("rebase_confirm"), ready, v.runInteractiveRebase, "confirm"),
				},
			}
			return []core.Node{footer}
		},
	})
}

// interactiveRebaseQuickBar renders the 6 one-click action buttons for the
// selected commit row.
func (v *View) interactiveRebaseQuickBar(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	d := &v.interactive
	hasRow := !d.loading && d.selected >= 0 && d.selected < len(d.rows)
	var cur RebaseAction
	if hasRow {
		cur = d.rows[d.selected].Action
	}
	buttons := make([]core.Node, 0, len(allRebaseActions))
	for _, a := range allRebaseActions {
		act := a
		active := hasRow && cur == act
		disabled := !hasRow || (d.selected == 0 && (act == RebaseSquash || act == RebaseFixup))
		label := v.rebaseActionLabel(act)
		btn := base.Button{
			Label:    label,
			TestID:   "rebase-quick-" + rebaseActionKey(act),
			Disabled: func() bool { return disabled },
			OnPress: func(core.PressEvent) {
				if !disabled {
					v.setRebaseAction(d.selected, act)
				}
			},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Height:         core.Pt(26),
				Padding:        core.Symmetric(0, 10),
				CornerRadius:   6,
				BorderWidth:    1,
				FlexShrink:     core.NoShrink,
				Disabled:       &core.Style{Opacity: core.Alpha(0.38), Cursor: core.CursorDefault},
			},
			StyleFunc: func() core.Style {
				if active {
					bg, border, _ := rebaseActionColors(cx, act)
					return core.Style{Background: bg, BorderColor: border}
				}
				return core.Style{
					Background:  colors.Surface(),
					BorderColor: colors.Border(),
					Hover:       &core.Style{Background: colors.Hover()},
					Active:      &core.Style{Background: colors.Pressed()},
				}
			},
			Children: []core.Node{
				core.Text{
					Content:  label,
					MaxLines: 1,
					Style:    core.Style{FontSize: 12, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active {
							_, _, fg := rebaseActionColors(cx, act)
							return core.Style{Color: fg, FontWeight: ui.Bold}
						}
						return core.Style{Color: colors.Text()}
					},
				},
			},
		}
		buttons = append(buttons, btn)
	}
	bar := core.View{
		TestID: "rebase-quick-actions",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
			FlexShrink: core.NoShrink,
		},
		Children: buttons,
	}
	return bar
}

// interactiveRebaseRow renders one commit row with its clickable action pill,
// short SHA, subject (live-updated on Reword/Squash), author, drag-and-drop
// reordering, Move Up/Down ghost buttons, and context menu.
func (v *View) interactiveRebaseRow(cx *core.Scope, i int) core.Node {
	colors := ui.ColorsOf(cx)
	d := &v.interactive
	r := &d.rows[i]
	action := r.Action
	isSquash := action == RebaseSquash || action == RebaseFixup
	isDrop := action == RebaseDrop

	// 1. Inline clickable color-coded Action Pill.
	pillLabel := v.rebaseActionLabel(action)
	actionPill := base.Button{
		Label:  pillLabel,
		TestID: fmt.Sprint("rebase-action-", i),
		OnPress: func(e core.PressEvent) {
			d.selected = i
			v.invalidate()
			v.popup(cx, e.PagePosition, v.rebaseActionMenu(i))
		},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            4,
			Width:          core.Pt(92),
			Height:         core.Pt(24),
			Padding:        core.Symmetric(0, 7),
			CornerRadius:   6,
			BorderWidth:    1,
			FlexShrink:     core.NoShrink,
		},
		StyleFunc: func() core.Style {
			bg, border, _ := rebaseActionColors(cx, action)
			return core.Style{
				Background:  bg,
				BorderColor: border,
				Hover:       &core.Style{Opacity: core.Alpha(0.88)},
			}
		},
		Children: []core.Node{
			core.Text{
				Content:  pillLabel,
				MaxLines: 1,
				Style:    core.Style{FontSize: 11.5, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				StyleFunc: func() core.Style {
					_, _, fg := rebaseActionColors(cx, action)
					return core.Style{Color: fg}
				},
			},
			tintedIcon(lucide.ChevronDown, 11, func() core.Color {
				_, _, fg := rebaseActionColors(cx, action)
				return fg
			}),
		},
	}

	// 2. Commit info (optional ↑ squash/fixup indent + short SHA + live subject).
	hash := line(r.Commit.Short, 11.5, ui.Regular, colors.Muted)
	hash.Style.Width, hash.Style.FlexShrink, hash.Style.FontFamily = core.Pt(64), core.NoShrink, ui.Mono
	subject := core.Text{
		ContentFunc: func() string {
			v.watch()
			return rebaseRowSubject(r)
		},
		MaxLines: 1,
		Style:    core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			return core.Style{Color: colors.Text()}
		},
	}
	var commitChildren []core.Node
	if isSquash {
		commitChildren = append(commitChildren, tintedIcon(lucide.CornerLeftUp, 12, colors.Info))
	}
	commitChildren = append(commitChildren, hash, subject)
	commitStyle := core.Style{
		Direction:  core.Row,
		AlignItems: core.AlignCenter,
		Gap:        6,
		FlexGrow:   1,
		FlexShrink: core.Shrink(1),
		MinWidth:   core.Pt(0),
	}
	if isSquash {
		commitStyle.Padding = core.Edges{Left: 12}
	}
	if isDrop {
		commitStyle.Opacity = core.Alpha(0.45)
	}
	commitInfo := core.View{Style: commitStyle, Children: commitChildren}

	// 3. Author column.
	author := line(r.Commit.Author, 11.5, ui.Regular, colors.Muted)
	author.Style.Width, author.Style.FlexShrink, author.Style.TextAlign = core.Pt(112), core.NoShrink, core.TextAlignEnd
	if isDrop {
		author.Style.Opacity = core.Alpha(0.45)
	}

	// 4. Move Up / Move Down ghost buttons (24pt).
	moveUp := v.iconButton(v.text("rebase_move_up"), lucide.ChevronUp, 24, nil, func() bool { return i == 0 }, func() { v.moveRebaseRow(i, i-1) }, fmt.Sprint("move-up-", i))
	moveDown := v.iconButton(v.text("rebase_move_down"), lucide.ChevronDown, 24, nil, func() bool { return i+1 >= len(d.rows) }, func() { v.moveRebaseRow(i, i+1) }, fmt.Sprint("move-down-", i))
	controls := row(4, moveUp, moveDown)
	controls.Style.FlexShrink = core.NoShrink

	// Drag-and-drop vertical offset signal for smooth drag feedback.
	dragY := core.NewSignal(cx, core.Points(0))

	rowView := core.View{
		TestID:   fmt.Sprint("rebase-row-", i),
		Selected: func() bool { v.track(); return d.selected == i },
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          8,
			Height:       core.Pt(40),
			Padding:      core.Symmetric(0, 6),
			CornerRadius: 6,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			s := core.Style{
				Hover:    &core.Style{Background: colors.Hover()},
				Selected: &core.Style{Background: ui.Alpha(colors.Accent(), 0.14)},
			}
			if dy := dragY.Get(); dy != 0 {
				s.Transform = core.Transform{TranslateY: dy}
				s.Background = colors.Raised()
			}
			return s
		},
		OnPress: func(core.PressEvent) {
			if d.selected != i {
				d.selected = i
				v.invalidate()
			}
		},
		OnPan: func(e core.PanEvent) {
			switch e.Phase {
			case core.GestureBegan:
				d.selected = i
				dragY.Set(0)
			case core.GestureChanged:
				dragY.Set(e.Translation.Y)
			case core.GestureEnded:
				delta := int(math.Round(float64(e.Translation.Y) / 42.0))
				dragY.Set(0)
				if delta != 0 {
					target := max(0, min(len(d.rows)-1, i+delta))
					v.moveRebaseRow(i, target)
				}
			case core.GestureCancelled:
				dragY.Set(0)
			}
		},
		OnContextMenu: v.menuOn(cx, func() []core.MenuItem {
			items := v.rebaseActionMenu(i)
			items = append(items,
				core.MenuItem{Separator: true},
				core.MenuItem{Label: v.text("rebase_move_up"), Disabled: i == 0, OnSelect: func() { v.moveRebaseRow(i, i-1) }},
				core.MenuItem{Label: v.text("rebase_move_down"), Disabled: i+1 >= len(d.rows), OnSelect: func() { v.moveRebaseRow(i, i+1) }},
				core.MenuItem{Separator: true},
				core.MenuItem{Label: v.text("copy_commit_sha"), OnSelect: func() { cx.SetClipboard(r.Commit.Hash) }},
			)
			return items
		}),
		Children: []core.Node{actionPill, commitInfo, author, controls},
	}
	return rowView
}

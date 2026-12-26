package thread

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// draftNoteID is the annotation of the comment being written.
const draftNoteID = "draft"

// phoneChanges is what the work changed: one file at a time, comments on its lines, and one step on from there.
type phoneChanges struct {
	app    *state.AppState
	colors phone.Colors
	ship   *phoneShip
	loads  *workspace.GeneratedLoads
	files  *core.Memo[[]protocol.CheckoutDiffFile]
	// file is the one on screen, without a path when there is none.
	file *core.Memo[protocol.CheckoutDiffFile]
	// place is where the comment being written stands, and focusing asks its field to take the keyboard.
	place    *core.Memo[draftPlace]
	focusing *core.Signal[bool]
	// split shows the old and the new lines side by side, for a phone held sideways.
	split *core.Signal[bool]
	// Each is a sheet: what to compare, the files, what else to do, committing, all comments, one of them, whom to send them to, and a review by a session.
	scopes, list, menu, commit, comments, comment, targets, review *core.Signal[bool]
	// chosen is the comment its sheet is about, and reply the answer to its thread.
	chosen, reply *core.Signal[string]
	// about is the file the menu was opened on. The diff is live, so the one on screen may be another by the time a row is tapped or discarding is confirmed.
	about      *core.Signal[string]
	discarding *core.Signal[bool]
	posting    *core.Signal[bool]
	gitOp      workspace.GitOp
	view       *basediff.Ref
}

// draftPlace is the line a comment being written stands under, without a file when there is none. lost is set once the text it was written on has left the file.
type draftPlace struct {
	file string
	side protocol.ReviewNoteSide
	line int
	lost bool
}

func newPhoneChanges(cx *core.Scope, app *state.AppState) *phoneChanges {
	sheet := func() *core.Signal[bool] { return core.NewSignal(cx, false) }
	c := &phoneChanges{app: app, colors: phone.ColorsOf(cx), ship: newPhoneShip(cx, app), loads: workspace.NewGeneratedLoads(cx),
		focusing: sheet(), split: sheet(),
		scopes: sheet(), list: sheet(), menu: sheet(), commit: sheet(), comments: sheet(), comment: sheet(), targets: sheet(), review: sheet(),
		chosen: core.NewSignal(cx, ""), reply: core.NewSignal(cx, ""), about: core.NewSignal(cx, ""), discarding: sheet(), posting: sheet(), gitOp: workspace.DiffGitOp(app), view: &basediff.Ref{},
	}
	c.files = workspace.VisibleDiffFiles(cx, app, c.loads)
	c.file = core.NewMemoFunc(cx, func() protocol.CheckoutDiffFile {
		files, at := c.files.Get(), app.SelectedDiffPath.Get()
		if i := slices.IndexFunc(files, func(f protocol.CheckoutDiffFile) bool { return f.Path == at }); i >= 0 {
			return files[i]
		}
		if len(files) > 0 {
			return files[0]
		}
		return protocol.CheckoutDiffFile{}
	}, nil)
	c.place = core.NewMemo(cx, func() draftPlace {
		d, ok := app.ReviewNotes.Draft()
		if !ok {
			return draftPlace{}
		}
		return draftPlace{file: d.Note.File, side: d.Note.Side, line: d.Note.EndLine, lost: d.Note.Outdated}
	})
	workspace.RequestDiffRanking(cx, app, core.NewSignal(cx, false))
	workspace.SubscribeLiveDiff(cx, app)
	// The pull request's page leads to its threads by the filter of the desktop's column, which the phone, listing every comment, does not keep.
	cx.Effect(func() {
		if app.ReviewNotes.Filter.Get() == state.ReviewCommentsPR {
			cx.Untrack(func() {
				app.ReviewNotes.Filter.Set(state.ReviewCommentsAll)
				c.comments.Set(true)
			})
		}
	})
	// What is open is about the checkout it was opened in.
	cx.Effect(func() {
		app.CheckoutID()
		cx.Untrack(func() {
			c.reply.Set("")
			c.menu.Set(false)
			c.discarding.Set(false)
		})
	})
	// A comment without a word is not worth coming back to.
	cx.Cleanup(func() {
		var d state.ReviewDraft
		app.Scope.Untrack(func() { d, _ = app.ReviewNotes.Draft() })
		if strings.TrimSpace(d.Note.Body) == "" {
			app.ReviewNotes.DropDraft()
		}
	})
	cx.Effect(func() {
		if c.discarding.Get() {
			if f := c.asked(); f.Path == "" || f.Staged {
				cx.Untrack(func() { c.discarding.Set(false) })
			}
		}
	})
	return c
}

// asked is the file the menu is about, without a path once it has left the diff (tracked).
func (c *phoneChanges) asked() protocol.CheckoutDiffFile {
	at := c.about.Get()
	// A file with staged and unstaged changes is listed twice, and the page shows the first.
	for _, f := range c.files.Get() {
		if f.Path == at {
			return f
		}
	}
	return protocol.CheckoutDiffFile{}
}

// writable reports whether f shows the lines a comment can stand under (tracked).
func (c *phoneChanges) writable(f protocol.CheckoutDiffFile) bool {
	return f.Path != "" && !f.Binary && !f.TooLarge && !f.Deferred && !(c.app.DiffIgnoreWhitespace.Get() && f.Patch != "")
}

// writes reports whether the comment being written is on screen (tracked).
func (c *phoneChanges) writes() bool {
	p, f := c.place.Get(), c.file.Get()
	return p.file != "" && p.file == f.Path && !p.lost && c.writable(f)
}

// start writes a comment on one line. A comment already begun moves there with its text.
func (c *phoneChanges) start(side protocol.ReviewNoteSide, line int) {
	var d state.ReviewDraft
	c.app.Scope.Untrack(func() { d, _ = c.app.ReviewNotes.Draft() })
	if d.Saving {
		return
	}
	note := workspace.NewReviewNote(c.files.GetUntracked(), workspace.DiffNoteDraft{Path: c.file.GetUntracked().Path, Side: side, Start: line, End: line}, d.Note.Body)
	note.ID = d.Note.ID
	c.app.ReviewNotes.SetDraft(note)
	c.focusing.Set(true)
}

// step shows the next file, or the one before.
func (c *phoneChanges) step(by int) {
	files := c.files.GetUntracked()
	at := slices.IndexFunc(files, func(f protocol.CheckoutDiffFile) bool { return f.Path == c.file.GetUntracked().Path }) + by
	if at >= 0 && at < len(files) {
		c.app.SelectedDiffPath.Set(files[at].Path)
	}
}

// scope names what the page compares (tracked).
func (c *phoneChanges) scope(cx *core.Scope) string {
	switch c.app.DiffMode.Get() {
	case protocol.DiffModeTurn:
		if t := c.app.DiffReview.TurnByID(c.app.DiffReview.TurnID.Get()); t != nil {
			return locales.DiffTurnOption(cx, strconv.Itoa(t.Number), t.Prompt)
		}
		return locales.PhThreadScopeTurn(cx)
	case protocol.DiffModeWorkingTree:
		return locales.PhThreadScopeUncommitted(cx)
	case protocol.DiffModeStaged:
		return locales.PhThreadScopeStaged(cx)
	case protocol.DiffModeBranchBase:
		return locales.DiffBranchBase(cx)
	}
	return c.againstBase(cx)
}

func (c *phoneChanges) againstBase(cx *core.Scope) string {
	return locales.PhThreadScopeBase(cx, workspace.BaseBranch(c.app))
}

// closing is a sheet's row, which closes the sheet before it does its work.
func closing(open *core.Signal[bool], r phone.ActionRow) phone.ActionRow {
	run := r.OnPress
	r.OnPress = func() {
		open.Set(false)
		run()
	}
	return r
}

// switchRow is a line of a sheet that is on or off.
func switchRow(cx *core.Scope, id string, text func() string, on func() bool, set func(bool)) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(3, phone.Inset)}, Children: []core.Node{
		phone.Label(text, phone.TypeLabel.Merge(phone.Grow), phone.ColorsOf(cx).Text, 2),
		phone.Switch{TestID: id, Label: text, Checked: on, OnChange: set},
	}}
}

func (c *phoneChanges) render(cx *core.Scope) core.Node {
	total := func(n func(protocol.CheckoutDiffFile) int) func() int {
		return func() int {
			sum := 0
			for _, f := range c.files.Get() {
				sum += n(f)
			}
			return sum
		}
	}
	return core.View{TestID: "pane-diff", Style: phone.Fill, Children: []core.Node{
		phone.PushHeader{Title: func() string { return locales.PhThreadFiles(cx, len(c.files.Get())) }, Detail: func() string { return c.scope(cx) }, TitleID: "diff-mode-select", Scoped: true, OnTitle: func() { c.scopes.Set(true) }, Back: phone.Back(cx, c.app),
			Trailing: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink}, Children: []core.Node{
				reviewui.PhoneCounts(cx, "diff-total", phone.TypeMonoName, total(func(f protocol.CheckoutDiffFile) int { return f.Additions }), total(func(f protocol.CheckoutDiffFile) int { return f.Deletions })),
				phone.IconButton{TestID: "diff-more", Icon: lucide.Ellipsis, Label: func() string { return locales.WorkspaceHeaderMore(cx) }, OnPress: func() {
					c.about.Set(c.file.GetUntracked().Path)
					c.menu.Set(true)
				}},
			}}},
		phone.OfflineBar(cx, c.app),
		phoneRepository(cx, c.app),
		core.Show{When: func() bool { return c.file.Get().Path == "" }, Then: c.empty, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: phone.Fill, Children: []core.Node{
				c.strip(cx),
				c.shared(cx),
				// The file on screen starts at its first line, whatever was read before it.
				core.Each(func() []protocol.CheckoutDiffFile { return []protocol.CheckoutDiffFile{c.file.Get()} }, func(f protocol.CheckoutDiffFile) string { return strconv.FormatBool(f.Staged) + f.Path }, func(cx *core.Scope, f func() protocol.CheckoutDiffFile, _ func() int) core.Node {
					return c.diff(cx, f)
				}),
			}}
		}},
		c.dock(cx),
		c.sheets(cx),
		c.ship.layers(cx),
	}}
}

func (c *phoneChanges) empty(cx *core.Scope) core.Node {
	app := c.app
	problem := func() bool { return workspace.DiffEmptyProblem(app) }
	return core.Show{When: func() bool { return app.DiffReview.Loading.Get() && !problem() }, Then: func(cx *core.Scope) core.Node {
		return workspace.PaneLoading("diff-loading", c.colors.Muted, func() string { return workspace.DiffEmptyText(cx, app) })
	}, Else: func(cx *core.Scope) core.Node {
		return core.View{TestID: "diff-empty", Style: phone.Fill, Children: []core.Node{phone.EmptyList(cx, func() *core.SVG {
			if problem() {
				return lucide.TriangleAlert()
			}
			return lucide.CircleCheck()
		}, func() string { return workspace.DiffEmptyText(cx, app) }, core.Show{When: func() bool { return workspace.DiffRetryable(app) }, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "diff-retry", Text: func() string { return locales.GitReadRetry(cx) }, OnPress: app.DiffReview.Retry}
		}})}}
	}}
}

// shared says that the turn's changes hold other sessions' work too.
func (c *phoneChanges) shared(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return workspace.DiffSharesWorktree(c.app) }, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "diff-shared-worktree", Icon: lucide.Users, Tint: c.colors.Waiting, Text: func() string { return locales.DiffSharedWorktree(cx) }}
	}}
}

// strip lists the files, the one on screen underlined, with the whole list behind the button at its end.
func (c *phoneChanges) strip(cx *core.Scope) core.Node {
	app, colors := c.app, c.colors
	tabs := &core.Ref{}
	// The tab of a file far away is not built, so the list goes to it.
	cx.Effect(func() {
		at := c.file.Get().Path
		cx.Post(func() {
			if i := slices.IndexFunc(c.files.GetUntracked(), func(f protocol.CheckoutDiffFile) bool { return f.Path == at }); i >= 0 {
				tabs.ScrollToIndexAt(i, .5, 0, true)
			}
		})
	})
	return phoneStrip(cx, "diff-file-strip", c.eachFile(core.List{Ref: tabs, Horizontal: true, Gap: 20, EstimatedSize: 150, Style: core.Style{Height: core.Pt(46), FlexShrink: core.NoShrink}}, func(cx *core.Scope, f func() protocol.CheckoutDiffFile) core.Node {
		file := core.Untracked(cx, f).Path
		return stripTab{TestID: "diff-file-" + file, Text: func() string { return path.Base(file) }, Label: func() string { return file + ", " + countsLabel(f().Additions, f().Deletions) }, On: func() bool { return c.file.Get().Path == file }, OnPress: func() { app.SelectedDiffPath.Set(file) },
			Lead:  core.Show{When: func() bool { return app.DiffReview.Viewed(app.CheckoutID(), f()) }, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 14, colors.Muted) }},
			Trail: reviewui.PhoneCounts(cx, "", phone.TypeMonoName, func() int { return f().Additions }, func() int { return f().Deletions }),
		}
	}), phone.IconButton{TestID: "diff-files", Icon: lucide.FolderTree, Label: func() string { return locales.DiffChangedFiles(cx) }, OnPress: func() { c.list.Set(true) }})
}

// eachFile builds the rows of the changed files near the viewport of the scroll view that holds list: a change of tens of thousands of files would otherwise take minutes to show.
func (c *phoneChanges) eachFile(list core.List, row func(*core.Scope, func() protocol.CheckoutDiffFile) core.Node) core.Node {
	key := func(f protocol.CheckoutDiffFile) string { return strconv.FormatBool(f.Staged) + f.Path }
	list.Viewport, list.MaxCells = core.ListViewportParent, 8
	list.Count = func() int { return len(c.files.Get()) }
	list.Key = func(i int) any { return key(c.files.Get()[i]) }
	list.Row = func(cx *core.Scope, r core.ListRow) core.Node {
		return core.Each(func() []protocol.CheckoutDiffFile {
			if files, i := c.files.Get(), r.Index(); i < len(files) {
				return files[i : i+1]
			}
			return nil
		}, key, func(cx *core.Scope, f func() protocol.CheckoutDiffFile, _ func() int) core.Node { return row(cx, f) })
	}
	return list
}

// phoneStrip is a row of a tool's tabs under its header that scrolls sideways, with a button that stays at its end.
func phoneStrip(cx *core.Scope, id string, tabs, end core.Node) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(46), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
	}, Children: []core.Node{
		core.Scroll{Behavior: phone.Typing, TestID: id, Horizontal: true, HideIndicator: true, Style: phone.Grow, Children: []core.Node{core.View{Role: core.RoleTabList, Style: core.Style{Direction: core.Row, Gap: 20, Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{tabs}}}},
		end,
	}}
}

// stripTab is a tab of a phoneStrip, underlined while it is on, when it also scrolls into view.
type stripTab struct {
	TestID string
	// Text shows and Label, when set, is what assistive technology reads instead.
	Text, Label func() string
	On          func() bool
	OnPress     func()
	Lead, Trail core.Node
}

func (t stripTab) Render(cx *core.Scope) core.Node {
	colors, tab := phone.ColorsOf(cx), &core.Ref{}
	cx.Effect(func() {
		if t.On() {
			cx.Post(func() { tab.Reveal(core.RevealOptions{Horizontal: core.ScrollAlignCenter, Animated: true}) })
		}
	})
	name := phone.Label(t.Text, phone.TypeMonoName.Merge(core.Style{MaxWidth: core.Pt(220)}), nil, 1)
	name.StyleFunc = func() core.Style {
		if t.On() {
			return core.Style{Color: colors.Text(), FontWeight: ui.Semibold}
		}
		return core.Style{Color: colors.Muted()}
	}
	label := t.Label
	if label == nil {
		label = t.Text
	}
	return base.Button{Ref: tab, Role: core.RoleTab, TestID: t.TestID, LabelFunc: label, Selected: t.On, OnPress: func(core.PressEvent) { t.OnPress() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Height: core.Pt(46), MinWidth: core.Pt(phone.Target), FlexShrink: core.NoShrink}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
			t.Lead, name, t.Trail,
			core.Show{When: t.On, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Height: core.Pt(2.5)}, StyleFunc: theme.Filled(colors.Text)}
			}},
		}}
}

// diffStyles are a diff on the page's ground: tinted lines and numbers, and nothing else.
func diffStyles(cx *core.Scope) func() basediff.Styles {
	colors := phone.ColorsOf(cx)
	return ui.Themed(cx, func() basediff.Styles {
		s := uidiff.Styles(cx)
		s.Side = core.Style{}
		s.LineNumber = phone.TypeMonoLine.Merge(core.Style{Color: colors.Faint()})
		s.LineNumberAdded, s.LineNumberDeleted = core.Style{Color: colors.AddText()}, core.Style{Color: colors.DelText()}
		s.LineAdded, s.LineDeleted = core.Style{Background: colors.AddFill()}, core.Style{Background: colors.DelFill()}
		s.WordAdded, s.WordDeleted = core.Style{Background: colors.AddText().Faded(.14), CornerRadius: 3}, core.Style{Background: colors.DelText().Faded(.14), CornerRadius: 3}
		s.Separator = core.Style{Background: colors.Surface()}
		s.LineSelected = core.Style{Background: colors.Surface3()}
		s.Annotation = core.Style{Padding: core.Edges{Left: 40, Right: 12, Top: 8, Bottom: 12}}
		return s
	})
}

// diff is one file: its lines wrap, unchanged ones fold, and a tap on a line's number writes a comment under it. Moving the page sideways changes the file.
func (c *phoneChanges) diff(cx *core.Scope, file func() protocol.CheckoutDiffFile) core.Node {
	app := c.app
	at := func() string { return file().Path }
	notes := workspace.ReviewNoteAnnotations(app, at)
	view := basediff.DiffView{
		LanguageFunc: at, UnifiedFunc: func() bool { return !c.split.Get() }, SoftWrap: true, Indicators: basediff.IndicatorNone, Selectable: true,
		FontFamily: phone.TypeMono.FontFamily, FontSize: phone.TypeMono.FontSize, LineHeight: phone.TypeMono.LineHeight, SeparatorHeight: phone.Target,
		StylesFunc: diffStyles(cx), Style: phone.Fill, Ref: c.view,
		RenderSeparator: func(cx *core.Scope, s basediff.Separator) core.Node { return c.fold(cx, s) },
	}
	plain := view
	plain.TestID = "diff-viewer"
	plain.OldValue, plain.NewValue = func() string { return file().OldContent }, func() string { return file().NewContent }
	plain.Annotations = func() []basediff.Annotation {
		out := notes()
		if p := c.place.Get(); p.file != "" && p.file == at() {
			side := basediff.New
			if p.side == protocol.ReviewNoteSideOld {
				side = basediff.Old
			}
			out = append(out, basediff.Annotation{ID: draftNoteID, Side: side, Line: p.line})
		}
		return out
	}
	plain.RenderAnnotation = func(cx *core.Scope, a basediff.Annotation) core.Node {
		if a.ID == draftNoteID {
			return c.writing(cx)
		}
		return c.note(cx, at, a.ID)
	}
	// Only the number can be pressed: https://github.com/nsgo-dev/nsgo/issues/5530
	plain.OnLineNumberPress = func(l basediff.Line) { c.start(workspace.NoteSide(l.Side), l.Line) }
	// Without whitespace, or too large for its contents, the file is git's own patch, whose lines carry no comments.
	patch := view
	patch.TestID, patch.Patch = "diff-viewer-patch", func() string { return file().Patch }
	return core.View{Style: phone.Fill, StyleFunc: theme.Filled(c.colors.CodeFill), PanActivation: core.PanActivation{ActiveOffsetX: 24, FailOffsetY: 12}, OnPan: func(e core.PanEvent) {
		// A swipe that starts at the page's edge goes back.
		if e.Phase != core.GestureEnded || max(e.Translation.X, -e.Translation.X) < 60 || e.PagePosition.X-e.Translation.X < phone.Target {
			return
		}
		if e.Translation.X < 0 {
			c.step(1)
		} else {
			c.step(-1)
		}
	}, Children: []core.Node{
		core.Show{When: func() bool { return workspace.DiffWithheld(file()) }, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return workspace.DiffShowsImages(file()) }, Then: func(cx *core.Scope) core.Node {
				// Swiping sideways goes to another file, so the divider moves up and down.
				return core.Scroll{Style: phone.Fill, Children: []core.Node{workspace.DiffImages(cx, app, file, true)}}
			}, Else: func(cx *core.Scope) core.Node { return c.withheld(cx, file) }}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return workspace.DiffShowsPatch(app, file()) }, Then: func(*core.Scope) core.Node { return patch }, Else: func(*core.Scope) core.Node { return plain }}
		}},
	}}
}

// withheld says why a file has no lines to show, and loads those that were only left out for their size.
func (c *phoneChanges) withheld(cx *core.Scope, file func() protocol.CheckoutDiffFile) core.Node {
	return core.View{TestID: "diff-file-notice", Style: phone.Fill, Children: []core.Node{phone.EmptyList(cx, lucide.FileText, func() string { return workspace.DiffWithheldReason(cx, file()) }, core.Show{When: func() bool { f := file(); return f.Deferred && !f.Binary }, Then: func(cx *core.Scope) core.Node {
		return phone.Button{TestID: "diff-file-load", Text: func() string { return locales.DiffLoadDiff(cx) }, Busy: func() bool { return c.loads.IsLoading(c.app, file()) }, OnPress: func() { c.loads.Load(c.app, core.Untracked(cx, file)) }}
	}})}}
}

// fold is a run of unchanged lines, which a tap opens.
func (c *phoneChanges) fold(cx *core.Scope, s basediff.Separator) core.Node {
	colors := c.colors
	line := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, AlignSelf: core.AlignStretch, Padding: core.Edges{Left: 40, Right: phone.Inset}}
	if s.Lines == 0 {
		return core.View{Style: line, Children: []core.Node{phone.Label(func() string { return s.Header }, phone.TypeMonoLine, colors.Faint, 1)}}
	}
	text := func() string { return locales.PhThreadExpand(cx, s.Lines) }
	return base.Button{TestID: "diff-expand", LabelFunc: text, OnPress: func(core.PressEvent) { c.view.Expand(s.Gap, basediff.ExpandEvery, 0) }, Style: line, StyleFunc: phone.Pressed(cx), Children: []core.Node{
		theme.Icon(lucide.UnfoldVertical, 16, colors.Muted), phone.Label(text, phone.TypeKind, colors.Muted, 1),
	}}
}

// noteFace is who wrote a comment: the user, or the session that reviewed.
func (c *phoneChanges) noteFace(cx *core.Scope, note func() protocol.ReviewNote) core.Node {
	return core.Show{When: func() bool { return note().AuthorSessionID == "" }, Then: func(*core.Scope) core.Node {
		return phone.FaceAvatar{Size: 26, Face: func() string { return phone.Owner }}
	}, Else: func(*core.Scope) core.Node {
		provider := func() string {
			if a := c.app.Session(note().AuthorSessionID); a != nil {
				return a.Provider
			}
			return ""
		}
		return phone.TileAvatar{Size: 26, Tint: func() core.Color { return theme.ProviderFill(provider(), c.app.ProviderExtends(provider())) }, Provider: provider, Extends: func() string { return c.app.ProviderExtends(provider()) }}
	}}
}

// note is a comment under its line. It opens what can be done about it.
func (c *phoneChanges) note(cx *core.Scope, file func() string, id string) core.Node {
	colors := c.colors
	note := core.NewMemo(cx, func() protocol.ReviewNote {
		for _, n := range workspace.FileReviewNotes(c.app, file()) {
			if n.ID == id {
				return n
			}
		}
		return protocol.ReviewNote{ID: id}
	}).Get
	return base.Button{TestID: "review-note-" + id, LabelFunc: func() string { return note().Body }, OnPress: func(core.PressEvent) { c.show(id) },
		Style: core.Style{Direction: core.Row, Gap: 9, Padding: core.Edges{Left: 12, Right: 14, Top: 10, Bottom: 11}, MinHeight: core.Pt(phone.Target)}.Merge(phone.Rounded(14)), StyleFunc: func() core.Style {
			s := phone.Pressed(cx)()
			s.Background = colors.Surface2()
			if note().Resolved {
				s.Opacity = core.Alpha(.6)
			}
			return s
		}, Children: []core.Node{
			c.noteFace(cx, note),
			core.View{Style: phone.Grow.Merge(core.Style{Padding: core.Edges{Top: 2}}), Children: []core.Node{
				phone.Label(func() string { return note().Body }, phone.TypeBody, colors.Text, 0),
				core.Show{When: func() bool { return c.noteState(cx, note()) != "" }, Then: func(*core.Scope) core.Node {
					return phone.Label(func() string { return c.noteState(cx, note()) }, phone.TypeMeta, colors.Faint, 1)
				}},
			}},
		}}
}

// noteState is what became of a comment, "" while it waits to be sent.
func (c *phoneChanges) noteState(cx *core.Scope, n protocol.ReviewNote) string {
	switch {
	case n.Resolved:
		return locales.DiffNoteResolved(cx)
	case n.Outdated:
		return locales.DiffNoteOutdated(cx)
	case !n.SentAt.IsZero():
		return locales.DiffNoteSent(cx)
	}
	return ""
}

func (c *phoneChanges) show(id string) {
	c.reply.Set("")
	c.chosen.Set(id)
	c.comments.Set(false)
	c.comment.Set(true)
}

// writing is the comment being written, under its line. It keeps clear of the keyboard as that comes up.
func (c *phoneChanges) writing(cx *core.Scope) core.Node {
	field, env, notes := &core.Ref{}, cx.Env(), c.app.ReviewNotes
	draft := func() state.ReviewDraft { d, _ := notes.Draft(); return d }
	write := func(text string) {
		// A keyboard can still report text for a comment that was given up or is on its way.
		if d := core.Untracked(cx, draft); d.Note.File != "" && !d.Saving {
			d.Note.Body = text
			notes.SetDraft(d.Note)
		}
	}
	// A comment that was only left open does not bring the keyboard up again.
	cx.Effect(func() {
		if c.focusing.Get() {
			cx.Untrack(func() { c.focusing.Set(false) })
			cx.Post(field.Focus)
		}
	})
	cx.Effect(func() {
		if env.KeyboardHeight() > 0 {
			cx.Post(func() { field.Reveal(core.RevealOptions{Vertical: core.ScrollAlignCenter, Animated: true}) })
		}
	})
	label := func() string { return locales.PhThreadComment(cx) }
	return core.View{TestID: "diff-comment", Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Padding: core.Edges{Left: 2, Right: 2}}.Merge(phone.Rounded(14)), StyleFunc: theme.Filled(c.colors.Surface2), Children: []core.Node{
		phone.IconButton{TestID: "diff-comment-cancel", Icon: lucide.X, Size: 19, Tint: c.colors.Muted, Label: func() string { return locales.ActionCancel(cx) }, OnPress: notes.DropDraft},
		base.Input{TestID: "diff-comment-input", Ref: field, Value: func() string { return draft().Note.Body }, OnChange: write, ReadonlyFunc: func() bool { return draft().Saving }, Multiline: true, PlaceholderFunc: label, LabelFunc: label,
			Style: phone.Grow.Merge(phone.TypeLabel).Merge(core.Style{MinHeight: core.Pt(phone.Target), MaxHeight: core.Pt(132), Padding: core.Symmetric(11, 0)}),
			StyleFunc: func() core.Style {
				return core.Style{Color: c.colors.Text(), PlaceholderColor: c.colors.Faint(), CaretColor: c.colors.Waiting()}
			}},
		phone.SendButton(cx, "diff-comment-save", func() string { return locales.ActionSave(cx) }, func() bool {
			d := draft()
			return d.Saving || strings.TrimSpace(d.Note.Body) == "" || !phone.Online(c.app)
		}, notes.SaveDraft),
	}}
}

// recipient names who gets the comments (tracked).
func (c *phoneChanges) recipient() string { return phone.RowName(threadRow(c.app)) }

// dock is the page's one step on, beside committing. What the session asks takes its place, and the keyboard does while a comment is written.
func (c *phoneChanges) dock(cx *core.Scope) core.Node {
	app := c.app
	unsent := func() int { return len(app.ReviewNotes.Unsent()) }
	dirty := func() bool { st := app.CheckoutStatus.Get(); return st != nil && st.Dirty }
	delivers := func() bool { return app.Ship.Delivers() && app.Ship.Next().Kind != state.ShipArchive }
	// Without a remote to deliver to, the next step is the commit itself, and one button says so.
	only := func() bool { return unsent() == 0 && dirty() && app.Ship.Next().Kind == state.ShipCommit }
	// Grow fills the row's height, so that both buttons stay as high as the one whose label wraps in large text.
	commit := func(cx *core.Scope, kind phone.Kind) core.Node {
		return phone.Button{TestID: "diff-commit", Kind: kind, Grow: true, Text: func() string { return locales.PhThreadCommit(cx) }, Busy: func() bool { return kind == phone.Primary && app.Ship.Running() }, Disabled: func() bool { return !phone.Online(app) || app.Ship.Running() }, OnPress: func() { c.commit.Set(true) }}
	}
	return core.Show{When: func() bool {
		return len(app.Control.Requests()) == 0 && !c.writes() && (delivers() || unsent() > 0)
	}, Then: func(cx *core.Scope) core.Node {
		return phoneDock(cx,
			c.ship.failure(cx, 3),
			core.Show{When: only, Then: func(cx *core.Scope) core.Node { return commit(cx, phone.Primary) }, Else: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
					core.Show{When: dirty, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{FlexGrow: 2, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{commit(cx, phone.Secondary)}}
					}},
					core.View{Style: core.Style{FlexGrow: 3, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{core.Show{When: func() bool { return unsent() > 0 }, Then: func(cx *core.Scope) core.Node {
						return phone.Button{TestID: "btn-send-review", Kind: phone.Primary, Grow: true, Text: func() string { return locales.PhThreadSendComments(cx, unsent()) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { app.ReviewNotes.SendUnsent(app.SelectedSessionID.GetUntracked()) }}
					}, Else: func(cx *core.Scope) core.Node {
						ship := c.ship.button(cx)
						ship.Grow = true
						return ship
					}}}},
				}}
			}},
		)
	}}
}

// phoneDock holds buttons at a page's foot.
func phoneDock(cx *core.Scope, children ...core.Node) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{Gap: 8, Padding: core.Symmetric(10, phone.Inset), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}, Background: colors.Background()}
	}, Children: children}
}

func (c *phoneChanges) sheets(cx *core.Scope) core.Node {
	app := c.app
	close := func(s *core.Signal[bool]) func() { return func() { s.Set(false) } }
	return core.Group{
		phone.Sheet{TestID: "diff-scopes", Open: c.scopes.Get, OnClose: close(c.scopes), Title: reviewdata.Saying(cx, locales.PhThreadScope), Children: []core.Node{core.Func(c.scopeRows)}},
		phone.Sheet{TestID: "diff-file-list", Open: c.list.Get, OnClose: close(c.list), Title: func() string { return locales.PhThreadFiles(cx, len(c.files.Get())) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			return core.Group{phoneDiffKinds(cx, c.app.DiffFiles.Get), c.fileRows(cx)}
		})}},
		phone.Sheet{TestID: "diff-menu", Open: c.menu.Get, OnClose: close(c.menu), Title: func() string { return path.Base(c.about.Get()) }, NoTitle: true, Children: []core.Node{core.Func(c.menuRows)}},
		phone.Sheet{TestID: "diff-commit-sheet", Open: c.commit.Get, OnClose: close(c.commit), Title: reviewdata.Saying(cx, locales.PhThreadCommit), Children: []core.Node{phone.Actions(cx,
			closing(c.commit, phone.ActionRow{TestID: "ship-commit-only", Icon: lucide.GitCommitHorizontal, Text: reviewdata.Saying(cx, locales.PhThreadCommitOnly), OnPress: func() { c.ship.press(cx, state.ShipStep{Kind: state.ShipCommit}) }}),
			closing(c.commit, phone.ActionRow{TestID: "ship-commit-message", Icon: lucide.Pencil, Text: reviewdata.Saying(cx, locales.PhThreadOwnMessage), Push: true, OnPress: func() { app.Ship.CommitOpen.Set(true) }}),
		)}},
		phone.Sheet{TestID: "diff-comments", Open: c.comments.Get, OnClose: close(c.comments), Title: func() string { return locales.DiffComments(cx, len(app.ReviewNotes.Comments())) }, Children: []core.Node{core.Func(c.commentRows)}},
		phone.Sheet{TestID: "diff-comment-sheet", Open: c.comment.Get, OnClose: close(c.comment), Title: func() string { return c.one().Location() }, Children: []core.Node{core.Func(c.commentActions)}},
		phone.Sheet{TestID: "diff-targets", Open: c.targets.Get, OnClose: close(c.targets), Title: reviewdata.Saying(cx, locales.DiffSendNotesTo), Children: []core.Node{core.Func(c.targetRows)}},
		phone.Sheet{TestID: "diff-review-sheet", Open: c.review.Get, OnClose: close(c.review), Title: reviewdata.Saying(cx, locales.DiffReviewSessionChecks), Children: []core.Node{core.Func(c.reviewRows)}},
		phoneConfirm(cx, "diff-discard", c.discarding, func(cx *core.Scope) string { return locales.PhThreadDiscardAsk(cx, path.Base(c.about.Get())) }, locales.DiffDiscard, func() { c.onFile((*client.Client).DiscardFiles) }),
	}
}

// refresh reads the checkout again, as after a change of what to compare.
func (c *phoneChanges) refresh() { workspace.RefreshCheckout(c.app) }

func (c *phoneChanges) scopeRows(cx *core.Scope) core.Node {
	app := c.app
	choose := func(mode protocol.CheckoutDiffMode, turn string) func() {
		return func() {
			app.DiffReview.ChooseMode(mode, turn)
			c.refresh()
		}
	}
	row := func(id string, text func() string, mode protocol.CheckoutDiffMode, turn string) phone.ActionRow {
		return closing(c.scopes, phone.ActionRow{TestID: "diff-scope-" + id, Text: text, Checked: func() bool {
			return app.DiffMode.Get() == mode && (mode != protocol.DiffModeTurn || app.DiffReview.TurnID.Get() == turn)
		}, OnPress: choose(mode, turn)})
	}
	return core.Group{
		phone.Actions(cx,
			row("latest-turn", reviewdata.Saying(cx, locales.PhThreadScopeTurn), protocol.DiffModeTurn, ""),
			row(string(protocol.DiffModeWorkingTree), reviewdata.Saying(cx, locales.PhThreadScopeUncommitted), protocol.DiffModeWorkingTree, ""),
			row(string(protocol.DiffModeStaged), reviewdata.Saying(cx, locales.PhThreadScopeStaged), protocol.DiffModeStaged, ""),
			row(string(protocol.DiffModeAll), func() string { return c.againstBase(cx) }, protocol.DiffModeAll, ""),
			row(string(protocol.DiffModeBranchBase), reviewdata.Saying(cx, locales.DiffBranchBase), protocol.DiffModeBranchBase, ""),
		),
		core.Show{When: func() bool { return len(app.DiffReview.Turns.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				phone.SectionHeader(cx, reviewdata.Saying(cx, locales.DiffTurnsGroup), nil),
				core.EachFunc(app.DiffReview.Turns.Get, func(t state.TurnDiff) string { return t.TurnID }, workspace.EqualTurnDiff, func(cx *core.Scope, t func() state.TurnDiff, _ func() int) core.Node {
					id := core.Untracked(cx, t).TurnID
					r := row("turn-"+id, func() string { return locales.DiffTurnOption(cx, strconv.Itoa(t().Number), t().Prompt) }, protocol.DiffModeTurn, id)
					r.Value = func() string {
						switch s := t().Stat; {
						case t().Running():
							return locales.DiffTurnInProgress(cx)
						case s != nil:
							return countsLabel(s.Additions, s.Deletions)
						}
						return ""
					}
					return core.Group{r, phone.Hairline(cx, phone.Inset)}
				}),
			}}
		}},
	}
}

// fileRows is every file under its folder.
func (c *phoneChanges) fileRows(cx *core.Scope) core.Node {
	app, colors := c.app, c.colors
	before := core.NewMemoFunc(cx, func() map[string]string {
		folders, last := map[string]string{}, ""
		for i, f := range c.files.Get() {
			if dir := path.Dir(f.Path); i == 0 || dir != last {
				folders[f.Path], last = dir, dir
			}
		}
		return folders
	}, nil).Get
	return c.eachFile(core.List{EstimatedSize: 48}, func(cx *core.Scope, f func() protocol.CheckoutDiffFile) core.Node {
		file := core.Untracked(cx, f).Path
		on := func() bool { return c.file.Get().Path == file }
		return core.View{Children: []core.Node{
			core.Show{When: func() bool { d := before()[file]; return d != "" && d != "." }, Then: func(*core.Scope) core.Node {
				return phone.Label(func() string { return before()[file] }, phone.TypeMeta.Merge(core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Top: 12, Bottom: 2}}), colors.Faint, 1)
			}},
			base.Button{TestID: "diff-list-" + file, LabelFunc: func() string { return file + ", " + countsLabel(f().Additions, f().Deletions) }, Selected: on, OnPress: func(core.PressEvent) {
				c.list.Set(false)
				app.SelectedDiffPath.Set(file)
			}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(48), Padding: core.Symmetric(6, phone.Inset)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
				phone.Label(func() string { return workspace.DiffStatusLetter(f().Status) }, phone.TypeMonoName.Merge(core.Style{Width: core.Pt(16)}), func() core.Color { return workspace.DiffStatusColor(cx, f().Status) }, 1),
				phone.Label(func() string { return path.Base(file) }, phone.TypeMonoName.Merge(phone.Grow), func() core.Color {
					if app.DiffReview.Viewed(app.CheckoutID(), f()) && !on() {
						return colors.Muted()
					}
					return colors.Text()
				}, 1),
				reviewui.PhoneCounts(cx, "", phone.TypeMonoName, func() int { return f().Additions }, func() int { return f().Deletions }),
				core.Show{When: on, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, colors.AccentText) }},
			}},
		}}
	})
}

// onFile runs a git command on the file the menu is about.
func (c *phoneChanges) onFile(op func(*client.Client, context.Context, string, []string) error) {
	cl, file := c.app.Client(), c.about.GetUntracked()
	if cl == nil || file == "" {
		return
	}
	file = c.app.CheckoutPath(file)
	c.gitOp(func(ctx context.Context, cwd string) error { return op(cl, ctx, cwd, []string{file}) }, "")
}

func (c *phoneChanges) menuRows(cx *core.Scope) core.Node {
	app, notes := c.app, c.app.ReviewNotes
	checkout := app.CheckoutID
	has := func() bool { return c.asked().Path != "" }
	offline := func() bool { return !phone.Online(app) }
	all := func(op func(*client.Client, context.Context, string, []string) error, done func(*core.Scope) string) func() {
		return func() {
			if cl := app.Client(); cl != nil {
				c.gitOp(func(ctx context.Context, cwd string) error { return op(cl, ctx, cwd, nil) }, done(cx))
			}
		}
	}
	return core.Group{
		core.Show{When: has, Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				phone.Label(func() string { return shortPath(c.about.Get()) }, phone.TypeMonoName.Merge(core.Style{Padding: core.Symmetric(10, phone.Inset)}), c.colors.Faint, 1),
				switchRow(cx, "diff-file-viewed", reviewdata.Saying(cx, locales.PhThreadViewed), func() bool { return app.DiffReview.Viewed(checkout(), c.asked()) }, func(on bool) {
					app.DiffReview.SetViewed(app.CheckoutID(), core.Untracked(cx, c.asked), on)
				}),
				phone.Actions(cx,
					closing(c.menu, phone.ActionRow{TestID: "btn-diff-add-comment", Icon: lucide.MessageSquarePlus, Text: reviewdata.Saying(cx, locales.PhThreadComment), Disabled: func() bool {
						f := c.file.Get()
						return f.Path != c.about.Get() || !c.writable(f)
					}, OnPress: c.first}),
					closing(c.menu, phone.ActionRow{TestID: "diff-file-copy", Icon: lucide.Copy, Text: reviewdata.Saying(cx, locales.DiffCopyPath), OnPress: func() {
						cx.SetClipboard(c.about.GetUntracked())
						cx.PlayHaptic(core.HapticLight)
					}}),
					closing(c.menu, phone.ActionRow{TestID: "diff-file-open", Icon: lucide.FileText, Text: reviewdata.Saying(cx, locales.DiffOpenInEditor), Push: true, OnPress: func() { app.OpenFile(app.WorkspacePath(c.about.GetUntracked())) }}),
				),
				phone.Hairline(cx, 50),
				core.Show{When: func() bool { return c.asked().Staged }, Then: func(cx *core.Scope) core.Node {
					return phone.Actions(cx, closing(c.menu, phone.ActionRow{TestID: "diff-file-unstage", Icon: lucide.Minus, Text: reviewdata.Saying(cx, locales.DiffUnstageFile), Disabled: offline, OnPress: func() { c.onFile((*client.Client).UnstageFiles) }}))
				}, Else: func(cx *core.Scope) core.Node {
					return phone.Actions(cx, closing(c.menu, phone.ActionRow{TestID: "diff-file-stage", Icon: lucide.Plus, Text: reviewdata.Saying(cx, locales.DiffStageFile), Disabled: offline, OnPress: func() { c.onFile((*client.Client).StageFiles) }}))
				}},
				core.Show{When: func() bool { return app.DiffMode.Get() == protocol.DiffModeWorkingTree && !c.asked().Staged }, Then: func(cx *core.Scope) core.Node {
					return core.Group{phone.Hairline(cx, 50), phone.Actions(cx, closing(c.menu, phone.ActionRow{TestID: "diff-file-discard", Icon: lucide.Undo2, Danger: true, Text: reviewdata.Saying(cx, locales.DiffDiscard), Disabled: offline, OnPress: func() { c.discarding.Set(true) }}))}
				}},
			}}
		}},
		core.View{Style: core.Style{Height: core.Pt(8)}, StyleFunc: theme.Filled(c.colors.Background)},
		phone.Actions(cx,
			closing(c.menu, phone.ActionRow{TestID: "diff-all-comments", Icon: lucide.MessageSquare, Text: func() string { return locales.DiffComments(cx, len(notes.Comments())) }, Push: true, OnPress: func() { c.comments.Set(true) }}),
			closing(c.menu, phone.ActionRow{TestID: "btn-review-session", Icon: lucide.ScanSearch, Text: reviewdata.Saying(cx, locales.DiffReviewSessionRun), Push: true, Disabled: func() bool {
				a := app.SelectedSession()
				return a == nil || a.SideChatOf != "" || protocol.IsReviewSession(*a) || a.Archived || offline()
			}, OnPress: func() {
				app.Reviews.LoadChecks()
				c.review.Set(true)
			}}),
			closing(c.menu, phone.ActionRow{TestID: "diff-stage-all", Icon: lucide.CopyPlus, Text: reviewdata.Saying(cx, locales.DiffStageAll), Disabled: offline, OnPress: all((*client.Client).StageFiles, locales.DiffStageAll)}),
			closing(c.menu, phone.ActionRow{TestID: "diff-unstage-all", Icon: lucide.CopyMinus, Text: reviewdata.Saying(cx, locales.DiffUnstageAll), Disabled: offline, OnPress: all((*client.Client).UnstageFiles, locales.DiffUnstageAll)}),
			closing(c.menu, phone.ActionRow{TestID: "diff-refresh", Icon: lucide.RefreshCw, Text: reviewdata.Saying(cx, locales.ExplorerRefresh), Disabled: offline, OnPress: c.refresh}),
		),
		switchRow(cx, "diff-ignore-whitespace", reviewdata.Saying(cx, locales.PhThreadHideWhitespace), app.DiffIgnoreWhitespace.Get, func(on bool) {
			app.DiffIgnoreWhitespace.Set(on)
			c.refresh()
		}),
		switchRow(cx, "diff-hide-tests", reviewdata.Saying(cx, locales.PhThreadHideTests), app.DiffReview.HideTests.Get, func(on bool) { _ = app.DiffReview.HideTests.Set(on) }),
		switchRow(cx, "diff-order-importance", reviewdata.Saying(cx, locales.DiffOrderImportance), func() bool { return app.DiffReview.Order.Get() == state.DiffOrderImportance }, func(on bool) {
			if !on {
				_ = app.DiffReview.Order.Set(state.DiffOrderTree)
				return
			}
			_ = app.DiffReview.Order.Set(state.DiffOrderImportance)
			app.DiffReview.ApplyPending()
		}),
		core.Show{When: func() bool {
			return app.DiffReview.Order.Get() == state.DiffOrderImportance && app.DiffReview.PendingOrder(app.DiffFiles.Get()) != nil
		}, Then: func(cx *core.Scope) core.Node {
			return phone.Actions(cx, closing(c.menu, phone.ActionRow{TestID: "diff-apply-order", Icon: lucide.ListOrdered, Text: reviewdata.Saying(cx, locales.DiffApplyFileOrder), OnPress: app.DiffReview.ApplyPending}))
		}},
		switchRow(cx, "diff-toggle-unified", reviewdata.Saying(cx, locales.DiffSplit), c.split.Get, c.split.Set),
	}
}

// first writes a comment on the file's first change.
func (c *phoneChanges) first() {
	line := 0
	if h := c.view.Hunks(); len(h) > 0 {
		line = max(h[0].NewStart-1, 0)
	}
	c.start(protocol.ReviewNoteSideNew, line)
}

// commentRows is every comment on the work: the user's own, and the pull request's threads.
func (c *phoneChanges) commentRows(cx *core.Scope) core.Node {
	app, notes, colors := c.app, c.app.ReviewNotes, c.colors
	clearing := core.NewSignal(cx, false)
	return core.Group{
		core.Show{When: func() bool { return notes.PRError.Get() != "" || len(notes.Comments()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(func() string {
				switch err := notes.PRError.Get(); {
				case err != "":
					return err
				case notes.PR() != nil && notes.PRLoading.Get():
					return locales.GitPRActivityLoading(cx)
				}
				return locales.DiffCommentsEmpty(cx)
			}, phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(12, 0)}), colors.Muted, 0))
		}},
		core.EachFunc(notes.Comments, func(m state.ReviewComment) string { return m.ID() }, workspace.EqualReviewComment, func(cx *core.Scope, item func() state.ReviewComment, _ func() int) core.Node {
			id := core.Untracked(cx, item).ID()
			return core.Group{base.Button{TestID: "review-comment-" + id, LabelFunc: func() string { return item().Location() + ", " + item().Body() }, OnPress: func(core.PressEvent) { c.show(id) },
				Style: core.Style{Gap: 2, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(10, phone.Inset)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
					phone.Label(func() string { return item().Body() }, phone.TypeBody, func() core.Color {
						if item().Resolved() {
							return colors.Muted()
						}
						return colors.Text()
					}, 3),
					phone.Label(func() string { return c.commentDetail(cx, item()) }, phone.TypeMeta, colors.Faint, 1),
				}}, phone.Hairline(cx, phone.Inset)}
		}),
		phone.Actions(cx,
			closing(c.comments, phone.ActionRow{TestID: "btn-send-review-to", Icon: lucide.Send, Text: func() string { return locales.DiffSendToChoose(cx) }, Push: true, Disabled: func() bool { return len(notes.Sendable()) == 0 }, OnPress: func() { c.targets.Set(true) }}),
			phone.ActionRow{TestID: "review-notes-clear", Icon: lucide.Trash, Danger: true, Text: func() string { return locales.DiffNotesClearAll(cx) }, Disabled: func() bool { return len(notes.Selected()) == 0 }, OnPress: func() { clearing.Set(true) }},
		),
		phoneConfirm(cx, "review-notes-clear", clearing, locales.DiffNotesClearTitle, locales.DiffNotesClearAll, app.ReviewNotes.ClearAll),
	}
}

// commentDetail is where a comment stands, who wrote it and what became of it.
func (c *phoneChanges) commentDetail(cx *core.Scope, m state.ReviewComment) string {
	parts := []string{}
	if m.Author() != "" {
		parts = append(parts, m.Author())
	}
	_, line := m.Lines()
	at := path.Base(m.File())
	if line > 0 {
		at += ":" + strconv.Itoa(line)
	}
	parts = append(parts, at)
	switch {
	case m.Thread != nil && m.Thread.IsResolved:
		parts = append(parts, locales.DiffNoteResolved(cx))
	case m.Thread != nil && m.Thread.IsOutdated:
		parts = append(parts, locales.GitPRThreadOutdated(cx))
	case m.Note != nil && c.noteState(cx, *m.Note) != "":
		parts = append(parts, c.noteState(cx, *m.Note))
	}
	return strings.Join(parts, " · ")
}

// one is the comment its sheet is about, an empty note once it is gone (tracked).
func (c *phoneChanges) one() state.ReviewComment {
	id := c.chosen.Get()
	for _, m := range c.app.ReviewNotes.Comments() {
		if m.ID() == id {
			return m
		}
	}
	return state.ReviewComment{Note: &protocol.ReviewNote{}}
}

// commentActions is one comment in full with what can be done about it.
func (c *phoneChanges) commentActions(cx *core.Scope) core.Node {
	app, notes, colors := c.app, c.app.ReviewNotes, c.colors
	thread := func() bool { return c.one().Thread != nil }
	id := c.chosen.GetUntracked
	busy := func() bool { return !phone.Online(app) || notes.ThreadPending(c.chosen.Get()) }
	message := func(author, body func() string) core.Node {
		return core.View{Style: core.Style{Gap: 1}, Children: []core.Node{
			core.Show{When: func() bool { return author() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(author, phone.TypeMeta, colors.Faint, 1) }},
			phone.Label(body, phone.TypeBody, colors.Text, 0),
		}}
	}
	return core.Group{
		phone.Pad(10,
			message(func() string { return c.one().Author() }, func() string { return c.one().Body() }),
			core.Each(func() []protocol.PRTimelineItem {
				if th := c.one().Thread; th != nil && len(th.Comments) > 1 {
					return th.Comments[1:]
				}
				return nil
			}, func(m protocol.PRTimelineItem) string { return m.ID }, func(cx *core.Scope, m func() protocol.PRTimelineItem, _ func() int) core.Node {
				return message(func() string { return m().Author }, func() string { return strings.TrimSpace(m().Body) })
			}),
			core.Show{When: thread, Then: func(cx *core.Scope) core.Node {
				empty := func() bool { return strings.TrimSpace(c.reply.Get()) == "" }
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 8}, Children: []core.Node{
					phone.Field{TestID: "pr-thread-reply-input", Value: c.reply.Get, OnChange: c.reply.Set, Placeholder: reviewdata.Saying(cx, locales.GitPRThreadReplyPlaceholder), Multiline: true},
					phone.SendButton(cx, "btn-pr-thread-send", reviewdata.Saying(cx, locales.GitPRThreadSend), func() bool { return empty() || busy() }, func() {
						to, text := id(), c.reply.GetUntracked()
						c.reply.Set("")
						notes.ReplyToThread(to, text, func(ok bool) {
							if !ok && id() == to {
								c.reply.Set(text)
							}
						})
					}),
				}}
			}},
		),
		phone.Actions(cx,
			closing(c.comment, phone.ActionRow{TestID: "review-comment-open", Icon: lucide.FileDiff, Text: func() string { return path.Base(c.one().File()) }, Push: true, OnPress: func() { app.SelectedDiffPath.Set(core.Untracked(cx, c.one).File()) }}),
			closing(c.comment, phone.ActionRow{TestID: "review-comment-quote", Icon: lucide.TextQuote, Text: reviewdata.Saying(cx, locales.DiffCommentToComposerLabel), OnPress: func() {
				notes.QuoteToComposer(core.Untracked(cx, c.one))
				app.NotifyInfo(locales.DiffCommentQuoted(cx))
			}}),
			phone.ActionRow{TestID: "review-comment-resolve", Icon: lucide.CircleCheck, Disabled: busy, Text: func() string {
				if c.one().Resolved() {
					return locales.DiffNoteReopen(cx)
				}
				return locales.DiffNoteResolve(cx)
			}, OnPress: func() {
				m := core.Untracked(cx, c.one)
				c.comment.Set(false)
				if m.Thread != nil {
					notes.SetThreadResolved(m.ID(), !m.Resolved())
				} else {
					notes.SetResolved(m.ID(), !m.Resolved())
				}
			}},
		),
		core.Show{When: thread, Then: func(cx *core.Scope) core.Node {
			return phone.Actions(cx, closing(c.comment, phone.ActionRow{TestID: "btn-pr-thread-session", Icon: lucide.Send, Text: func() string { return locales.DiffSendTo(cx, c.recipient()) }, Disabled: busy, OnPress: func() { notes.SendThread(id()) }}))
		}, Else: func(cx *core.Scope) core.Node {
			return phone.Actions(cx, closing(c.comment, phone.ActionRow{TestID: "review-comment-delete", Icon: lucide.Trash, Danger: true, Text: reviewdata.Saying(cx, locales.ActionDelete), Disabled: busy, OnPress: func() { notes.Delete(id()) }}))
		}},
	}
}

// targetRows is whom the open comments can go to: a session of the workspace, a new one, or the pull request.
func (c *phoneChanges) targetRows(cx *core.Scope) core.Node {
	app, notes := c.app, c.app.ReviewNotes
	return core.Group{
		core.EachFunc(notes.TargetSessions, func(a protocol.SessionSnapshot) string { return a.ID }, workspace.EqualSessionSnapshot, func(cx *core.Scope, a func() protocol.SessionSnapshot, _ func() int) core.Node {
			id, provider := core.Untracked(cx, a).ID, func() string { return a().Provider }
			return core.Group{closing(c.targets, phone.ActionRow{TestID: "review-send-session-" + id, Leading: phone.TileAvatar{Size: 24, Tint: func() core.Color { return theme.ProviderFill(provider(), app.ProviderExtends(provider())) }, Provider: provider, Extends: func() string { return app.ProviderExtends(provider()) }}, Text: func() string { return cmp.Or(a().Title, a().Provider) }, Checked: func() bool { return app.SelectedSessionID.Get() == id }, OnPress: func() { notes.SendTo(id) }}), phone.Hairline(cx, 50)}
		}),
		phone.Actions(cx, closing(c.targets, phone.ActionRow{TestID: "review-send-new-session", Icon: lucide.Plus, Text: func() string { return locales.DiffSendNotesNewSession(cx) }, OnPress: func() { notes.SendTo("") }})),
		core.Show{When: notes.CanPostPRReview, Then: func(cx *core.Scope) core.Node {
			return phone.Actions(cx, closing(c.targets, phone.ActionRow{TestID: "review-send-pr-review", Icon: lucide.GitPullRequest, Text: func() string { return locales.DiffPostPRReview(cx) }, Disabled: c.posting.Get, OnPress: func() {
				if pr := core.Untracked(cx, notes.PR); pr != nil {
					c.posting.Set(true)
					notes.PostAsPRReview(pr.Number, func() { c.posting.Set(false) })
				}
			}}))
		}},
	}
}

// reviewRows picks what another session checks the changes for.
func (c *phoneChanges) reviewRows(cx *core.Scope) core.Node {
	reviews := c.app.Reviews
	return core.Group{
		phone.Actions(cx, phone.ActionRow{TestID: "review-check-all", Text: func() string { return locales.DiffReviewSessionAllChecks(cx) }, Checked: func() bool { return len(reviews.Picked.Get()) == 0 }, OnPress: func() { reviews.Picked.Set(nil) }}),
		core.Each(reviews.Checks.Get, func(k protocol.ReviewCheck) string { return k.Name }, func(cx *core.Scope, k func() protocol.ReviewCheck, _ func() int) core.Node {
			name := core.Untracked(cx, k).Name
			return core.Group{phone.ActionRow{TestID: "review-check-" + name, Text: func() string { return name }, Checked: func() bool { return slices.Contains(reviews.Picked.Get(), name) }, OnPress: func() { reviews.TogglePicked(name) }}, phone.Hairline(cx, phone.Inset)}
		}),
		phone.Pad(8,
			core.Show{When: func() bool { return reviews.ChecksError.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.Label(func() string { return locales.DiffReviewSessionChecksSkipped(cx) }, phone.TypeMeta, c.colors.Waiting, 0)
			}},
			core.Show{When: func() bool { return c.app.ActiveRepository() != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.Label(func() string { return locales.ReviewNeedsWorkspace(cx) }, phone.TypeMeta, c.colors.Muted, 0)
			}},
			phone.Button{TestID: "review-run", Kind: phone.Primary, Text: func() string { return locales.DiffReviewSessionRun(cx) }, Disabled: func() bool { return c.app.ActiveRepository() != "" }, OnPress: func() {
				c.review.Set(false)
				reviews.StartFromDiff()
			}},
		),
	}
}

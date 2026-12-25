package state

// reviewShortcuts move through the Review pane and send its comments. The pane binds them itself while it shows (shortcuts.ScopedBindings), so the letter keys work only there and leave text inputs alone.
var reviewShortcuts = []ShortcutAction{
	{ID: "review.file.next", Default: "j", Group: ShortcutGroupWorkspace, Scope: ScopeReview, Run: reviewPaneKey("review.file.next")},
	{ID: "review.file.prev", Default: "k", Group: ShortcutGroupWorkspace, Scope: ScopeReview, Run: reviewPaneKey("review.file.prev")},
	{ID: "review.hunk.next", Default: "n", Group: ShortcutGroupWorkspace, Scope: ScopeReview, Run: reviewPaneKey("review.hunk.next")},
	{ID: "review.hunk.prev", Default: "p", Group: ShortcutGroupWorkspace, Scope: ScopeReview, Run: reviewPaneKey("review.hunk.prev")},
	{ID: "review.comment", Default: "c", Group: ShortcutGroupWorkspace, Scope: ScopeReview, Run: reviewPaneKey("review.comment")},
	{ID: "review.sendNotes", Default: "mod+enter", Group: ShortcutGroupWorkspace, Scope: ScopeReview, Run: func(app *AppState) bool {
		return app.ReviewNotes.SendTo(app.SelectedSessionID.GetUntracked())
	}},
	{ID: "review.sendNotesTo", Default: "mod+shift+enter", Group: ShortcutGroupWorkspace, Scope: ScopeReview, Run: func(app *AppState) bool {
		if app.SelectedWorkspaceID.GetUntracked() == "" {
			return false
		}
		app.ShowReviewPane()
		app.ReviewNotes.SendMenuOpen.Set(true)
		return true
	}},
}

// reviewPaneKey returns the action that runs key id in the Review pane.
func reviewPaneKey(id string) func(app *AppState) bool {
	return func(app *AppState) bool { return app.DiffReview.RunKey(id) }
}

// BindKeys makes run perform the Review keys while the pane that calls it shows; the returned func unbinds it. A key the command center ran before the pane showed runs now.
func (d *DiffReviewState) BindKeys(run func(id string) bool) func() {
	d.keys = run
	d.keysGen++
	gen := d.keysGen
	if id := d.pendingKey; id != "" {
		d.pendingKey = ""
		d.app.Scope.Post(func() {
			if d.keys != nil {
				d.keys(id)
			}
		})
	}
	return func() {
		// A pane mounted since, as the split's, keeps its binding.
		if d.keysGen == gen {
			d.keys = nil
		}
	}
}

// RunKey performs Review key id in the pane on screen. With no Review pane showing, as from the command center elsewhere, it opens the pane and runs the key there once it shows.
func (d *DiffReviewState) RunKey(id string) bool {
	if d.keys != nil {
		return d.keys(id)
	}
	if d.app.SelectedWorkspaceID.GetUntracked() == "" {
		return false
	}
	d.pendingKey = id
	d.app.ShowReviewPane()
	return true
}

// ShowReviewPane brings the Review pane on screen: the split's when it already shows there, else the workspace's main pane.
func (s *AppState) ShowReviewPane() {
	s.ActiveNav.Set(NavWorkspace)
	if s.SplitPane.GetUntracked() != PaneDiff {
		s.ActivePane.Set(PaneDiff)
	}
}

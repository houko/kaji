package gitview

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-onegit/gitview/gitlfs"
)

// opLFS is the Git write running a Git LFS command.
const opLFS = "lfs"

const (
	lfsTabPatterns = iota
	lfsTabFiles
	lfsTabLocks
)

type lfsDialog struct {
	open       bool
	loading    bool
	generation uint64
	tab        int
	version    string
	available  bool
	patterns   []string
	files      []gitlfs.FileStatus
	locks      []gitlfs.Lock
	newPattern string
	err        string
}

func (v *View) lfsClient() gitlfs.Client {
	return gitlfs.Client{Runner: v.opts.LFSRunner, Host: v.git.host()}
}

// openLFSDialog opens the Git LFS management dialog and refreshes its data off-engine.
func (v *View) openLFSDialog() {
	if !v.available() {
		return
	}
	v.lfs.open = true
	v.reloadLFS()
}

// reloadLFS reads LFS availability, tracked patterns, files, and locks off-engine.
func (v *View) reloadLFS() {
	v.lfs.generation++
	gen := v.lfs.generation
	v.lfs.loading = true
	v.lfs.err = ""
	v.invalidate()
	worktree := v.path
	client := v.lfsClient()
	go func() {
		ctx := context.Background()
		ver, avail := client.Available(ctx)
		var patterns []string
		var status gitlfs.StatusResult
		var locks []gitlfs.Lock
		var errText string
		if avail {
			var err error
			if patterns, err = client.TrackedPatterns(ctx, worktree); err != nil {
				errText = err.Error()
			}
			if st, stErr := client.Status(ctx, worktree); stErr == nil {
				status = st
			} else if errText == "" && !errors.Is(stErr, gitlfs.ErrUnavailable) {
				errText = stErr.Error()
			}
			if lk, lkErr := client.Locks(ctx, worktree); lkErr == nil {
				locks = lk
			}
		}
		v.dispatch(func() {
			if gen != v.lfs.generation || v.closed {
				return
			}
			v.lfs.loading = false
			v.lfs.version = ver
			v.lfs.available = avail
			v.lfs.patterns = patterns
			v.lfs.files = status.Files
			v.lfs.locks = locks
			v.lfs.err = errText
			v.invalidate()
		})
	}()
}

// lfsLockFile locks relPath on the Git LFS server.
func (v *View) lfsLockFile(relPath string) {
	client := v.lfsClient()
	v.run(opLFS, v.text("lfs_lock_failed"), func(_ Git, path string) error {
		return client.LockFile(context.Background(), path, relPath)
	})
}

// lfsUnlockFile unlocks relPath on the Git LFS server.
func (v *View) lfsUnlockFile(relPath string, force bool) {
	client := v.lfsClient()
	v.write(opLFS, v.text("lfs_unlock_failed"), func(_ Git, path string) error {
		return client.UnlockFile(context.Background(), path, relPath, force)
	}, func() {
		if v.lfs.open {
			v.reloadLFS()
		}
	})
}

// runLFSAction executes a repository-level Git LFS command (pull, fetch, prune).
func (v *View) runLFSAction(fn func(c gitlfs.Client, path string) error) {
	if !v.canSync() {
		return
	}
	client := v.lfsClient()
	v.write(opLFS, v.text("lfs_action_failed"), func(_ Git, path string) error {
		return fn(client, path)
	}, func() {
		if v.lfs.open {
			v.reloadLFS()
		}
	})
}

// lfsDialogView displays Tracked Patterns, Files, and Locks tabs for Git LFS.
func (v *View) lfsDialogView(cx *core.Scope) core.Node {
	d := &v.lfs
	runAndRefresh := func(failedKey string, fn func(c gitlfs.Client, path string) error) {
		client := v.lfsClient()
		v.write(opLFS, v.text(failedKey), func(_ Git, path string) error {
			return fn(client, path)
		}, func() {
			if d.open {
				v.reloadLFS()
			}
		})
	}
	trackPattern := func() {
		pat := strings.TrimSpace(d.newPattern)
		if pat == "" || !v.canSync() {
			return
		}
		d.newPattern = ""
		v.edited()
		runAndRefresh("lfs_track_failed", func(c gitlfs.Client, path string) error {
			return c.Track(context.Background(), path, pat)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 640, height: 480, testID: "lfs-dialog",
		title:       func() string { return v.text("lfs_title") },
		description: func() string { return v.text("lfs_description") },
		body: func(cx *core.Scope) []core.Node {
			tabs := ui.Tabs[int]{
				Variant: ui.TabsSegmented, Label: v.text("lfs_title"), TestID: "lfs-tabs",
				Options: []ui.Option[int]{
					{Value: lfsTabPatterns, Label: v.text("lfs_tab_patterns")},
					{Value: lfsTabFiles, Label: v.text("lfs_tab_files")},
					{Value: lfsTabLocks, Label: v.text("lfs_tab_locks")},
				},
				Value: func() int { v.track(); return d.tab },
				OnChange: func(t int) {
					d.tab = t
					v.invalidate()
				},
			}
			refreshBtn := v.iconButton(v.text("refresh"), lucide.RefreshCw, 26, nil,
				v.is(func() bool { return d.loading }), v.reloadLFS, "lfs-refresh")
			header := row(8, tabs, core.Spacer(), refreshBtn)
			// The content rebuilds only when what it shows changes, so a
			// window update keeps the field being typed in and the button
			// being pressed.
			key := func() string {
				v.track()
				return fmt.Sprint(d.loading, d.available, d.tab, d.patterns, d.files, d.locks, d.err)
			}
			content := region(cx, key, func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				if d.loading {
					return centered(busyNote(cx, v.text("loading_changes")))
				}
				if !d.available {
					return centered(muted(cx, v.text("lfs_unavailable"), 13))
				}
				switch d.tab {
				case lfsTabFiles:
					actions := row(6,
						ui.Button{Text: v.text("lfs_pull"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "lfs-pull",
							Disabled: v.is(func() bool { return !v.canSync() }),
							OnPress: func() {
								runAndRefresh("lfs_action_failed", func(c gitlfs.Client, path string) error {
									return c.Pull(context.Background(), path)
								})
							}},
						ui.Button{Text: v.text("lfs_fetch"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "lfs-fetch",
							Disabled: v.is(func() bool { return !v.canSync() }),
							OnPress: func() {
								runAndRefresh("lfs_action_failed", func(c gitlfs.Client, path string) error {
									return c.Fetch(context.Background(), path)
								})
							}},
						ui.Button{Text: v.text("lfs_prune"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "lfs-prune",
							Disabled: v.is(func() bool { return !v.canSync() }),
							OnPress: func() {
								runAndRefresh("lfs_action_failed", func(c gitlfs.Client, path string) error {
									return c.Prune(context.Background(), path)
								})
							}},
					)
					var rows []core.Node
					for _, f := range d.files {
						oid := f.OID
						if len(oid) > 10 {
							oid = oid[:10]
						}
						stateText := v.text("lfs_pointer")
						stateColor := colors.Muted
						if f.Downloaded {
							stateText = v.text("lfs_downloaded")
							stateColor = colors.Up
						}
						pathText := line(f.Path, 12.5, ui.Medium, colors.Text)
						pathText.Style.FlexGrow = 1
						meta := line(formatBytes(f.Size)+" · "+oid, 11.5, ui.Regular, colors.Muted)
						meta.Style.FontFamily = ui.Mono
						badge := line(stateText, 11, ui.Bold, stateColor)
						rows = append(rows, row(8, pathText, meta, badge))
					}
					if len(rows) == 0 {
						rows = append(rows, muted(cx, v.text("lfs_no_files"), 12.5))
					}
					var fileChildren []core.Node
					if !v.opts.ReadOnly {
						fileChildren = append(fileChildren, actions)
					}
					fileChildren = append(fileChildren, ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 6, Padding: core.All(4)}, Children: rows})
					return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: fileChildren}
				case lfsTabLocks:
					var rows []core.Node
					for i, l := range d.locks {
						lock := l
						idx := i
						p := line(lock.Path, 12.5, ui.Medium, colors.Text)
						p.Style.FlexGrow = 1
						owner := line(lock.Owner, 11.5, ui.Regular, colors.Muted)
						unlockBtn := ui.Button{Text: v.text("lfs_unlock"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
							TestID:   "lfs-unlock-" + strconv.Itoa(idx),
							Disabled: v.is(func() bool { return !v.canSync() }),
							OnPress:  func() { v.lfsUnlockFile(lock.Path, false) }}
						forceBtn := ui.Button{Text: v.text("lfs_force_unlock"), Variant: ui.ButtonGhost, Size: ui.SizeSmall,
							TestID:   "lfs-force-unlock-" + strconv.Itoa(idx),
							Disabled: v.is(func() bool { return !v.canSync() }),
							OnPress:  func() { v.lfsUnlockFile(lock.Path, true) }}
						lockItems := []core.Node{tintedIcon(lucide.Lock, 13, colors.Warn), p, owner}
						if !v.opts.ReadOnly {
							lockItems = append(lockItems, unlockBtn, forceBtn)
						}
						rows = append(rows, row(6, lockItems...))
					}
					if len(rows) == 0 {
						rows = append(rows, muted(cx, v.text("lfs_no_locks"), 12.5))
					}
					return ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 6, Padding: core.All(4)}, Children: rows}
				default:
					addRow := row(6,
						v.textField(&d.newPattern, v.text("lfs_pattern_label"), "*.psd", false, trackPattern, "lfs-pattern-input"),
						ui.Button{Text: v.text("lfs_track"), Variant: ui.ButtonPrimary, Size: ui.SizeSmall, TestID: "lfs-track-btn",
							Disabled: v.is(func() bool { return !v.canSync() || strings.TrimSpace(d.newPattern) == "" }),
							OnPress:  trackPattern},
					)
					var rows []core.Node
					for i, pat := range d.patterns {
						p := pat
						idx := i
						label := line(p, 12.5, ui.Regular, colors.Text)
						label.Style.FontFamily = ui.Mono
						label.Style.FlexGrow = 1
						untrack := ui.Button{Text: v.text("lfs_untrack"), Variant: ui.ButtonGhost, Size: ui.SizeSmall,
							TestID:   "lfs-untrack-" + strconv.Itoa(idx),
							Disabled: v.is(func() bool { return !v.canSync() }),
							OnPress: func() {
								runAndRefresh("lfs_untrack_failed", func(c gitlfs.Client, path string) error {
									return c.Untrack(context.Background(), path, p)
								})
							}}
						if v.opts.ReadOnly {
							rows = append(rows, row(8, label))
						} else {
							rows = append(rows, row(8, label, untrack))
						}
					}
					if len(rows) == 0 {
						rows = append(rows, muted(cx, v.text("lfs_no_patterns"), 12.5))
					}
					var errNode core.Node
					if d.err != "" {
						errNode = dialogNote(d.err, 12, colors.Danger)
					}
					var patChildren []core.Node
					if !v.opts.ReadOnly {
						patChildren = append(patChildren, addRow)
					}
					patChildren = append(patChildren, errNode, ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 4, Padding: core.All(4)}, Children: rows})
					return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: patChildren}
				}
			})
			return []core.Node{header, hairline(cx), content}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{ui.Button{Text: v.text("close_details"), Variant: ui.ButtonPrimary, TestID: "close", OnPress: v.closeDialog(&d.open)}}
		}})
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

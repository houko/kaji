package sidebar

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
)

// sidebarAnchors maps the places the workspace list can be scrolled to (section headers, time bucket sub-headers and rows, named as state.SidebarScrubber names them) to their mounted views, for the scrubber and PageUp/PageDown.
type sidebarAnchors struct {
	scroll, content *core.Ref
	refs            map[string]*core.Ref
}

func newSidebarAnchors() *sidebarAnchors {
	return &sidebarAnchors{scroll: &core.Ref{}, content: &core.Ref{}, refs: map[string]*core.Ref{}}
}

// ref returns a reference for the view of anchor key, registered while cx lives.
func (a *sidebarAnchors) ref(cx *core.Scope, key string) *core.Ref {
	r := &core.Ref{}
	a.refs[key] = r
	cx.Cleanup(func() {
		if a.refs[key] == r {
			delete(a.refs, key)
		}
	})
	return r
}

// top is where the view of anchor key sits in the list's content, false while it is not mounted. A bucket sub-header of a collapsed project section falls back to the section's header.
func (a *sidebarAnchors) top(key string) (core.Points, bool) {
	r, ok := a.refs[key]
	if !ok {
		section, _, nested := strings.Cut(key, "/")
		if !nested {
			return 0, false
		}
		if r, ok = a.refs[section]; !ok {
			return 0, false
		}
	}
	at, ok := r.Bounds()
	content, ok2 := a.content.Bounds()
	if !ok || !ok2 {
		return 0, false
	}
	return at.Origin.Y - content.Origin.Y, true
}

// scrollTo brings the view of anchor key to the top of the list.
func (a *sidebarAnchors) scrollTo(key string) {
	if y, ok := a.top(key); ok {
		a.scroll.ScrollTo(core.Point{Y: max(y-4, 0)}, true)
	}
}

// page scrolls to the next time bucket header below the top of the list (dir 1) or the previous one above it (dir -1), for PageDown and PageUp.
func (a *sidebarAnchors) page(headers []string, dir int) {
	view, ok := a.scroll.Bounds()
	content, ok2 := a.content.Bounds()
	if !ok || !ok2 {
		return
	}
	// The content moves up by the scroll offset, so the offset is how far its top sits above the list's.
	offset := view.Origin.Y - content.Origin.Y
	var target string
	for _, key := range headers {
		y, ok := a.top(key)
		if !ok {
			continue
		}
		y = max(y-4, 0)
		if dir > 0 && y > offset+2 {
			target = key
			break
		}
		if dir < 0 && y < offset-2 {
			target = key
		}
	}
	if target != "" {
		a.scrollTo(target)
	}
}

// bucketHeaders lists the time bucket headers of sections top to bottom: the ungrouped list's time sections, or the bucket sub-headers inside project sections (a collapsed section's header standing for them).
func bucketHeaders(sh *state.ShellUIState, sections []state.SidebarSection) []string {
	var keys []string
	for _, sec := range sections {
		switch sec.Kind {
		case "time":
			keys = append(keys, sec.Key)
		case "project":
			if sh.SectionCollapsed(sec.Key) {
				keys = append(keys, sec.Key)
				continue
			}
			for _, b := range sec.Buckets {
				keys = append(keys, state.SidebarBucketAnchor(sec.Key, b.Key))
			}
		}
	}
	return keys
}

// scrubberShown reports whether the list gets the scrubber: on wide layouts, while it lists rows by time, ungrouped or by project, in more than one time bucket.
func scrubberShown(app *state.AppState, compact bool, ticks func() []state.SidebarScrubberTick) bool {
	if compact || app.CompactLayout.Get() || inboxMode(app) || app.Shell.SidebarGroupMode.Get() == state.SidebarGroupStatus {
		return false
	}
	return len(ticks()) > 1
}

// scrubberRail is the thin rail on the sidebar's right edge (Alma's sidebar scrubber): a tick per time bucket with its row count. Hovering a tick lists the bucket's projects with a heat square each; choosing a tick or a project scrolls the list there, and dragging along the rail scrolls through the buckets.
func scrubberRail(cx *core.Scope, app *state.AppState, ticks func() []state.SidebarScrubberTick, anchors *sidebarAnchors) core.Node {
	colors := ui.ColorsOf(cx)
	var height core.Points
	dragged := ""
	return core.View{
		TestID: "sidebar-scrubber",
		Style: core.Style{
			Width:      core.Pt(22),
			FlexShrink: core.NoShrink,
			Padding:    core.Symmetric(8, 0),
			Borders:    core.Edges{Left: 1},
		},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}} },
		OnLayout:  func(b core.Bounds) { height = b.Size.Height },
		OnMouseMove: func(ev core.MouseEvent) {
			list := core.Untracked(cx, ticks)
			if ev.PressedButton != core.MouseButtonLeft || len(list) == 0 || height <= 16 {
				dragged = ""
				return
			}
			i := int((ev.Position.Y - 8) / ((height - 16) / core.Points(len(list))))
			i = min(max(i, 0), len(list)-1)
			if list[i].Bucket != dragged {
				dragged = list[i].Bucket
				anchors.scrollTo(list[i].Anchor)
			}
		},
		Children: []core.Node{
			core.Each(ticks, func(tk state.SidebarScrubberTick) string { return tk.Bucket },
				func(cx *core.Scope, tick func() state.SidebarScrubberTick, _ func() int) core.Node {
					return scrubberTick(cx, app, tick, anchors)
				}),
		},
	}
}

func scrubberTick(cx *core.Scope, app *state.AppState, tick func() state.SidebarScrubberTick, anchors *sidebarAnchors) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	title := func() string { return bucketTitle(cx, tick().Bucket) }
	return ui.HoverCard{
		TestID:       "sidebar-scrubber-card-" + tick().Bucket,
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Placement:    core.PlaceRight,
		Trigger: base.Button{
			TestID:    "sidebar-scrubber-tick-" + tick().Bucket,
			LabelFunc: func() string { return title() + " " + fmt.Sprint(tick().Count) },
			OnPress:   func(core.PressEvent) { anchors.scrollTo(tick().Anchor) },
			Style:     core.Style{FlexGrow: 1, MinHeight: core.Pt(18), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 2},
			Children: []core.Node{
				core.View{
					Style:     core.Style{Width: core.Pt(8), Height: core.Pt(2), CornerRadius: 1},
					StyleFunc: func() core.Style { return core.Style{Background: colors.Faint()} },
				},
				core.Text{
					ContentFunc: func() string { return fmt.Sprint(tick().Count) },
					Style:       core.Style{FontSize: 9, FontFamily: ui.Mono},
					StyleFunc:   ui.Colored(colors.Muted),
				},
			},
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: ui.Colored(colors.Text)},
					core.Text{ContentFunc: func() string { return fmt.Sprint(tick().Count) }, Style: core.Style{FontSize: 11, FontFamily: ui.Mono}, StyleFunc: ui.Colored(colors.Faint)},
				},
			},
			core.View{
				Style: core.Style{Gap: 2},
				Children: []core.Node{
					core.Each(func() []state.SidebarScrubberProject { return tick().Projects }, func(p state.SidebarScrubberProject) string { return p.ProjectID },
						func(cx *core.Scope, p func() state.SidebarScrubberProject, _ func() int) core.Node {
							return scrubberProject(cx, app, tick, p, func(anchor string) {
								open.Set(false)
								anchors.scrollTo(anchor)
							})
						}),
				},
			},
		},
	}
}

// scrubberProject is a project's line in a tick's popover: a square shaded by its share of the bucket's rows (the busiest project's darkest), its name and its count.
func scrubberProject(cx *core.Scope, app *state.AppState, tick func() state.SidebarScrubberTick, p func() state.SidebarScrubberProject, choose func(anchor string)) core.Node {
	colors := ui.ColorsOf(cx)
	name := func() string {
		pr := p()
		if pr.Name != "" {
			return pr.Name
		}
		for _, proj := range app.Projects.Get() {
			if proj.ID == pr.ProjectID && proj.Name != "" {
				return proj.Name
			}
		}
		return locales.ShellNoProject(cx)
	}
	heat := func() float32 {
		top := 1
		for _, other := range tick().Projects {
			top = max(top, other.Count)
		}
		return 0.25 + 0.75*float32(p().Count)/float32(top)
	}
	return base.Button{
		TestID:    "sidebar-scrubber-project-" + tick().Bucket + "-" + p().ProjectID,
		LabelFunc: name,
		OnPress:   func(core.PressEvent) { choose(p().Anchor) },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 6), CornerRadius: 6},
		StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
		Children: []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 2, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Accent(), Opacity: core.Alpha(heat())}
				},
			},
			core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1)}},
			core.Text{ContentFunc: func() string { return fmt.Sprint(p().Count) }, Style: core.Style{FontSize: 11, FontFamily: ui.Mono}, StyleFunc: ui.Colored(colors.Faint)},
		},
	}
}

// pageKeys binds PageUp and PageDown to jumping between time bucket headers, for as long as cx lives, which the sidebar keeps while the keyboard focus is inside it. The filter field keeps the keys for itself.
func pageKeys(cx *core.Scope, app *state.AppState, sections func() []state.SidebarSection, anchors *sidebarAnchors) core.Node {
	jump := func(dir int) {
		anchors.page(bucketHeaders(app.Shell, core.Untracked(cx, sections)), dir)
	}
	cx.OnKeyWith("pageup", core.KeyOptions{When: core.KeyNotEditing}, func() { jump(-1) })
	cx.OnKeyWith("pagedown", core.KeyOptions{When: core.KeyNotEditing}, func() { jump(1) })
	return core.Group{}
}

// withScrubber lays the workspace list out beside the scrubber rail, which shows while scrubberShown says so.
func withScrubber(cx *core.Scope, app *state.AppState, compact bool, ticks func() []state.SidebarScrubberTick, anchors *sidebarAnchors, list core.Node) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			list,
			core.Show{
				When: func() bool { return scrubberShown(app, compact, ticks) },
				Then: func(cx *core.Scope) core.Node { return scrubberRail(cx, app, ticks, anchors) },
			},
		},
	}
}

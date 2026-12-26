// Package beach draws a walkable shoreline with a perspective camera and layered vector scenery.
package beach

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

var locationLabels = [3]func(*core.Scope) string{locales.BeachPier, locales.BeachCove, locales.BeachHuts}

const stopDistance = 10

type point = math3d.Vec3

type walk struct {
	pos, target point
	yaw, tilt   float32
	steering    bool
}

func (w *walk) aim(x, z float32) {
	w.target = point{X: max(-12, min(x, 12)), Y: 2.6, Z: max(4.2, min(z, 9.6))}
}

func (w *walk) step(dt, dx, dz float32, reduced bool) {
	if dx != 0 || dz != 0 {
		w.steering = true
		w.aim(w.pos.X+dx*cos(w.yaw)-dz*sin(w.yaw), w.pos.Z+dz*cos(w.yaw)+dx*sin(w.yaw))
	} else if w.steering {
		w.steering = false
		w.target = w.pos
	}
	diff := w.target.Sub(w.pos)
	if dist := diff.Len(); dist <= dt*5 || (reduced && dx == 0 && dz == 0) {
		w.pos = w.target
	} else {
		w.pos = w.pos.Add(diff.Scale(dt * 5 / dist))
	}
}

func (w *walk) look(yaw, tilt float32) {
	w.yaw = max(-.6, min(.6, yaw))
	w.tilt = max(-.12, min(.18, tilt))
}

func (w walk) camera(width, height float32) *scene3d.Camera {
	pos := w.pos
	// Pull back on narrow displays while keeping the waterline below the horizon.
	extra := max(0, 1.24*height/width-1) * 6.4
	pos.Z += extra
	pos.Y += extra * .32
	cam := scene3d.NewPerspectiveCamera(pos, .96, width/height, .05, 400)
	cam.LookAt(pos.Add(point{X: sin(w.yaw), Y: -.17 - w.tilt, Z: -cos(w.yaw)}), point{Y: 1})
	return cam
}

// viewProj builds the perspective view-projection matrix on the stack with zero heap allocations.
func (w walk) viewProj(width, height, sy, cy float32) (math3d.Mat4, point) {
	pos := w.pos
	extra := max(0, 1.24*height/width-1) * 6.4
	pos.Z += extra
	pos.Y += extra * .32
	cam := scene3d.Camera{
		Pos:        pos,
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.PerspectiveProjection(.96, width/height, .05, 400),
		LayerMask:  scene3d.LayerAll,
	}
	cam.LookAt(pos.Add(point{X: sy, Y: -.17 - w.tilt, Z: -cy}), point{Y: 1})
	return cam.ViewProj(), pos
}

func (w *walk) tap(x, y, width, height float32) {
	if width <= 0 || height <= 0 {
		return
	}
	r := w.camera(width, height).ScreenRay(x, y, width, height)
	if r.Dir.Y >= -.01 {
		return
	}
	hit := r.At(-r.Origin.Y / r.Dir.Y)
	w.steering = false
	w.aim(hit.X, hit.Z+4)
}

// View owns the clock and input bindings only for the duration of the visit.
func View(cx *core.Scope, back func(*core.Scope) string, leave func()) core.Node {
	cx.OnBackPress(func() bool { leave(); return true })
	w := walk{}
	w.aim(0, 7.4)
	w.pos = w.target
	dusk := core.NewSignal(cx, false)
	location := core.NewSignal(cx, 0)
	frame := core.NewSignal(cx, 0)
	keys := input.NewActions()
	for _, k := range []string{"a", "d", "w", "s", "m", "q", "e"} {
		keys.Bind(k, input.Key(k))
	}
	keys.BindAxis("x", "a", "d")
	keys.BindAxis("z", "w", "s")
	keys.BindAxis("look", "q", "e")
	keys.WatchKeys(cx)
	var elapsed, width, height float32
	loop := gameloop.Loop{Rate: 30, OnDemand: true, MatchDisplayToRate: true, AllowDisplaySleep: true, Update: func(dt time.Duration) {
		keys.Step()
		if keys.JustPressed("m") {
			leave()
			return
		}
		seconds := float32(dt.Seconds())
		reduced := cx.Env().ReduceMotion()
		last := w
		w.look(w.yaw+float32(keys.Axis("look"))*seconds, w.tilt)
		w.step(seconds, float32(keys.Axis("x")), float32(keys.Axis("z")), reduced)
		if reduced && last == w {
			return
		}
		if !reduced {
			elapsed += seconds
		}
		location.Set(int(math.Round(float64(w.pos.X) / stopDistance)))
		frame.Set(frame.GetUntracked() + 1)
	}}
	loop.Run(cx)
	motion.RestWhileAway(cx, &loop)
	var startYaw, startTilt float32
	view := core.View{TestID: "beach-scene", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Overflow: core.Hidden}, OnPan: func(e core.PanEvent) {
		if e.Phase == core.GestureBegan {
			startYaw, startTilt = w.yaw, w.tilt
		}
		if height > 0 {
			w.look(startYaw-float32(e.Translation.X)*1.22/height, startTilt-float32(e.Translation.Y)*.64/height)
			frame.Set(frame.GetUntracked() + 1)
		}
	}}
	paper := core.RGBA(0xf7f1e8, .95)
	ink := func() core.Color { return core.RGB(0x39221e) }
	control := func(id string, icon func() *core.SVG, label func() string, show bool, press func()) core.Node {
		items := []core.Node{theme.Icon(icon, 18, ink)}
		if show {
			items = append(items, theme.Textf(label, 14, ui.Medium, ink))
		}
		return motion.Button{TestID: "beach-" + id, LabelFunc: label, Style: core.Style{Height: core.Pt(44), MinWidth: core.Pt(44), Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(0, 16), Background: paper, CornerRadius: 24, Hover: &core.Style{Background: core.RGB(0xffffff)}}, OnPress: func(core.PressEvent) { press() }, Children: items}
	}
	stop := func(i int) {
		n := int(math.Round(float64(w.target.X)/stopDistance)) + i
		if n > 1 {
			n = -1
		} else if n < -1 {
			n = 1
		}
		w.steering = false
		w.look(0, 0)
		w.aim(float32(n)*stopDistance, 7.4)
		frame.Set(frame.GetUntracked() + 1)
	}
	view.Children = []core.Node{
		core.Canvas{TestID: "beach-waterfront", Label: locales.BeachTitle(cx), Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Top: core.Pt(0)},
			OnPress: func(e core.PressEvent) { w.tap(float32(e.Position.X), float32(e.Position.Y), width, height) },
			Draw: func(d *core.Drawing, size core.Size) {
				frame.Get()
				width, height = float32(size.Width), float32(size.Height)
				if width > 0 && height > 0 {
					draw(d, width, height, w, elapsed, dusk.Get())
				}
			}},
		core.View{StyleFunc: func() core.Style {
			return core.Style{Position: core.Absolute, Top: core.Pt(cx.Env().TitleBar().Top + 16), Left: core.Pt(24), Right: core.Pt(24), Direction: core.Row, AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone}
		}, Children: []core.Node{
			control("map", lucide.ArrowLeft, func() string { return back(cx) }, true, leave),
			core.View{Style: core.Style{FlexGrow: 1, PointerEvents: core.PointerEventsNone}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				sun, label := lucide.Sunset, locales.BeachSunset
				if dusk.Get() {
					sun, label = lucide.Sun, locales.BeachDaylight
				}
				return control("time", sun, func() string { return label(cx) }, true, func() { dusk.Update(func(b bool) bool { return !b }) })
			}),
		}},
		core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(26), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, PointerEvents: core.PointerEventsBoxNone}, Children: []core.Node{
			control("west", lucide.ChevronLeft, func() string { return locales.BeachWest(cx) }, false, func() { stop(-1) }),
			core.View{Style: core.Style{Background: paper, CornerRadius: 24, Width: core.Pt(156), Height: core.Pt(44), JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter}, Children: []core.Node{
				theme.Textf(func() string {
					return locationLabels[location.Get()+1](cx)
				}, 15, ui.Semibold, ink),
			}},
			control("east", lucide.ChevronRight, func() string { return locales.BeachEast(cx) }, false, func() { stop(1) }),
		}},
	}
	return view
}

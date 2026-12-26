package modelview

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// View owns loading and GPU resources for one mounted file revision.
func View(cx *core.Scope, read func(context.Context) ([]byte, error)) core.Node {
	loaded := core.NewSignal[*model](cx, nil)
	failure := core.NewSignal(cx, "")
	ctx, cancel := context.WithTimeout(cx.Context(), 90*time.Second)
	cx.Cleanup(cancel)
	go func() {
		defer cancel()
		data, err := read(ctx)
		if errors.Is(ctx.Err(), context.Canceled) {
			return
		}
		message := locales.ModelReadError
		var m *model
		if err == nil {
			message = locales.ModelInvalid
			m, err = decode(data)
		}
		if errors.Is(err, protocol.ErrKilnModelTooLarge) {
			message = locales.ModelTooLarge
		}
		cx.Post(func() {
			if err != nil {
				failure.Set(message(cx))
				return
			}
			loaded.Set(m)
		})
	}()
	return core.Dynamic(func(sc *core.Scope) core.Node {
		msg := failure.Get()
		if msg == "" {
			if m := loaded.Get(); m != nil {
				return viewport(sc, m, func() { failure.Set(locales.ModelRenderError(cx)) })
			}
			msg = locales.ModelLoading(cx)
		}
		return Status(sc, msg)
	})
}

func Status(cx *core.Scope, msg string) core.Node {
	return core.View{TestID: "model-status", Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(14)},
		Children: []core.Node{theme.Text(msg, 13, ui.Regular, ui.ColorsOf(cx).Muted)}}
}

func viewport(cx *core.Scope, m *model, fail func()) core.Node {
	o := home()
	dirty := true
	zoom := core.NewSignal(cx, o.zoom)
	update := func() {
		zoom.Set(o.zoom)
		dirty = true
	}
	var pan core.Point
	var pinch float32
	canvas := core.View{
		TestID: "model-orbit",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		OnPan: func(e core.PanEvent) {
			if e.Phase == core.GestureBegan {
				pan = core.Point{}
			}
			o.drag(float32(e.Translation.X-pan.X), float32(e.Translation.Y-pan.Y))
			pan = e.Translation
			dirty = true
		},
		OnWheel: func(e core.WheelEvent) bool {
			if e.Phase != core.GestureEnded && e.Phase != core.GestureCancelled {
				o.scale(float32(math.Exp(-float64(e.Delta.Y) * .003)))
				update()
			}
			return true
		},
		OnPinch: func(e core.GestureEvent) {
			if e.Phase == core.GestureBegan {
				pinch = 1
			}
			if pinch > 0 && e.Value > 0 && e.Phase != core.GestureCancelled {
				o.scale(e.Value / pinch)
				pinch = e.Value
				update()
			}
		},
	}
	samples := core.NewSignal(cx, 4)
	canvas.Children = []core.Node{core.Dynamic(func(sc *core.Scope) core.Node {
		count := samples.Get()
		var renderer *scenemodel.Renderer
		return gpu.View(sc, gpu.ViewProps{
			TestID:      "model-gpu",
			Style:       core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)},
			DepthFormat: gpu.FormatDepth24Plus, SampleCount: count,
			OnReady: func(dev *gpu.Device) {
				if supported := render3d.ClampSampleCount(dev, count); supported != count {
					samples.Set(supported)
					return
				}
				var err error
				renderer, err = scenemodel.NewRenderer(sc, dev, m.scene, scenemodel.RendererOptions{Label: "GLB preview", SampleCount: count})
				if err != nil {
					fail()
					return
				}
				dirty = true
			},
			OnResize:     func(int, int) { dirty = true },
			OnResume:     func() { dirty = true },
			OnDeviceLost: func(gpu.DeviceLostEvent) { renderer = nil },
			OnError:      func(gpu.Error) { fail() },
			OnFrame: func(frame *gpu.Frame) {
				w, h := frame.Size()
				if !dirty || renderer == nil || w <= 0 || h <= 0 {
					return
				}
				renderer.SetViewport(float32(w), float32(h))
				if _, err := renderer.Prepare(o.camera(m, float32(w)/float32(h)), lights); err != nil {
					fail()
					return
				}
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "GLB preview"})
				pass.ClearColor(core.RGB(0x192638))
				pass.ClearDepth(1)
				renderer.Draw(pass)
				pass.End()
				frame.Submit()
				dirty = false
			},
		})
	})}
	colors := ui.ColorsOf(cx)
	bar := core.View{TestID: "model-zoom", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(4)},
		Children: []core.Node{
			motion.IconButton{TestID: "model-minus", Icon: lucide.Minus, LabelFunc: func() string { return locales.ModelZoomOut(cx) }, OnPress: func() { o.scale(.8); update() }},
			theme.Textf(func() string { return formatZoom(zoom.Get()) }, 13, ui.Semibold, colors.Text),
			motion.IconButton{TestID: "model-plus", Icon: lucide.Plus, LabelFunc: func() string { return locales.ModelZoomIn(cx) }, OnPress: func() { o.scale(1.25); update() }},
			motion.IconButton{TestID: "model-reset", Icon: lucide.RotateCcw, LabelFunc: func() string { return locales.ModelReset(cx) }, OnPress: func() { o = home(); update() }},
		},
	}
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{canvas, bar}}
}

var zoomPercentCache [801]string

func init() {
	for i := range zoomPercentCache {
		zoomPercentCache[i] = strconv.Itoa(i) + "%"
	}
}

// formatZoom formats a zoom factor as "%.0f%%" without fmt.Sprintf overhead.
func formatZoom(z float32) string {
	pct := math.RoundToEven(float64(z * 100))
	if pct >= 0 && pct <= 800 && !math.Signbit(pct) {
		return zoomPercentCache[int(pct)]
	}
	var buf [32]byte
	b := strconv.AppendFloat(buf[:0], float64(z*100), 'f', 0, 64)
	b = append(b, '%')
	return string(b)
}

var lights = render3d.LightRig{
	Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: .42, Y: .46, Z: .55}, Intensity: 1},
	Directional: []render3d.DirectionalLight{
		{Direction: math3d.Vec3{X: -.48, Y: -.78, Z: -.4}, Color: math3d.Vec3{X: 1, Y: .96, Z: .88}, Intensity: 3},
		{Direction: math3d.Vec3{X: .6, Y: -.3, Z: .75}, Color: math3d.Vec3{X: .65, Y: .8, Z: 1}, Intensity: 1.75},
	},
}

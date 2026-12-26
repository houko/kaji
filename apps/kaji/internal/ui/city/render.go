package city

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

type cameraView struct {
	pos                      vec
	yaw, tilt, width, height float32
}

func (v cameraView) walker() walker { return walker{pos: v.pos, yaw: v.yaw, tilt: v.tilt} }
func (v cameraView) camera() *scene3d.Camera {
	if v.width <= 0 || v.height <= 0 {
		return nil
	}
	return v.walker().camera(v.width / v.height)
}

// viewProj builds the camera's view-projection matrix on the stack with zero heap allocations,
// avoiding per-point ViewProj recomputation inside Camera.WorldToScreen.
func (v cameraView) viewProj() (math3d.Mat4, bool) {
	if v.width <= 0 || v.height <= 0 {
		return math3d.Mat4{}, false
	}
	aspect := v.width / v.height
	pos := v.pos.Add(vec{Y: eye})
	cam := scene3d.Camera{
		Pos:        pos,
		Rot:        math3d.QuatIdentity(),
		Projection: scene3d.PerspectiveProjection(min(1.58, 1.07+max(0, 1-aspect)*.89), aspect, .045, 155),
		LayerMask:  scene3d.LayerAll,
	}
	st, ct := sin(v.tilt), cos(v.tilt)
	cam.LookAt(pos.Add(vec{X: sin(v.yaw) * ct, Y: st, Z: -cos(v.yaw) * ct}), vec{Y: 1})
	return cam.ViewProj(), true
}

func (v cameraView) projectVP(vp math3d.Mat4, p vec) (float32, float32, bool) {
	clip := vp.MulVec4(p.Vec4(1))
	if clip.W <= 1e-6 {
		return 0, 0, false
	}
	invW := 1 / clip.W
	ndcX := clip.X * invW
	ndcY := clip.Y * invW
	ndcZ := clip.Z * invW
	sx := (ndcX + 1) * 0.5 * v.width
	sy := (1 - ndcY) * 0.5 * v.height
	inView := ndcX >= -1 && ndcX <= 1 && ndcY >= -1 && ndcY <= 1 && ndcZ >= 0 && ndcZ <= 1
	return sx, sy, inView
}

func (v cameraView) projectWith(cam *scene3d.Camera, p vec) (float32, float32, bool) {
	if cam == nil {
		return 0, 0, false
	}
	xy, _, visible := cam.WorldToScreen(p, v.width, v.height)
	return xy.X, xy.Y, visible
}
func (v cameraView) project(p vec) (float32, float32, bool) {
	vp, ok := v.viewProj()
	if !ok {
		return 0, 0, false
	}
	return v.projectVP(vp, p)
}

func render(cx *core.Scope, view *core.Signal[cameraView], clock *float32, night bool, campus *CampusLink) core.Node {
	scene, err := build(night)
	if err == nil && campus != nil {
		err = campus.Connect(scene.Built)
	}
	if err != nil {
		return renderError(err)
	}
	software := core.NewSignal(cx, false)
	samples := core.NewSignal(cx, 4)
	painted := core.NewSignal(cx, false)
	surface := core.Dynamic(func(cx *core.Scope) core.Node {
		if software.Get() {
			return cpuView(cx, view, scene, painted)
		}
		n := samples.Get()
		var r *scenemodel.Renderer
		// last is what the last frame showed. The street stands still under the tram map and with reduced motion.
		var last struct {
			clock         float32
			view          cameraView
			width, height int
		}
		fail := func(err error) { fmt.Printf("City GPU: %v\n", err); software.Set(true) }
		ready := func(dev *gpu.Device) {
			if dev.Adapter().API == gpu.APISoftware {
				software.Set(true)
				return
			}
			if got := render3d.ClampSampleCount(dev, n); got != n {
				samples.Set(got)
				return
			}
			last.width = 0
			var err error
			r, err = scenemodel.NewRenderer(cx, dev, scene.Built, scenemodel.RendererOptions{ShadowResolution: 2048, SampleCount: n})
			if err != nil {
				fail(err)
			}
		}
		// A lost device calls OnReady again, which builds the renderer anew, so the view keeps no copies of its textures and buffers in memory.
		return gpu.View(cx, gpu.ViewProps{TestID: "city-gpu", Style: cover, DepthFormat: gpu.FormatDepth24Plus, SampleCount: n,
			OnReady: ready, OnError: func(err gpu.Error) { fail(err) }, OnDeviceLost: func(gpu.DeviceLostEvent) { r = nil }, OnSuspend: func() { last.width = 0 },
			OnFrame: func(f *gpu.Frame) {
				width, height := f.Size()
				if r == nil || width < 1 || height < 1 {
					return
				}
				now := last
				now.clock, now.view, now.width, now.height = *clock, view.GetUntracked(), width, height
				if now == last {
					return
				}
				last = now
				animate(scene, *clock, view.GetUntracked().pos)
				r.SetViewport(float32(width), float32(height))
				cam := view.GetUntracked().walker().camera(float32(width) / float32(height))
				if _, err := r.PrepareScene(cam); err != nil {
					fail(err)
					return
				}
				r.RecordShadows(f)
				if err := r.RecordDepthPrepass(f); err != nil {
					fail(err)
					return
				}
				pass := f.BeginRenderPass(gpu.RenderPassDesc{Label: "City"})
				pass.ClearColor(core.RGB(0x91d8ff))
				pass.ClearDepth(1)
				r.DrawSky(pass)
				r.Draw(pass)
				pass.End()
				f.Submit()
				if !painted.GetUntracked() {
					painted.Set(true)
				}
			},
		})
	})
	return core.View{Style: cover, Children: []core.Node{
		surface, core.Show{When: func() bool { return !painted.Get() }, Then: func(cx *core.Scope) core.Node {
			style := cover
			style.Background = core.RGBA(0x192843, .9)
			style.AlignItems = core.AlignCenter
			style.JustifyContent = core.JustifyCenter
			style.PointerEvents = core.PointerEventsNone
			return core.View{TestID: "city-loading", Style: style, Children: []core.Node{core.Text{Content: locales.CityTitle(cx), Style: core.Style{FontSize: 22, Color: gold}}}}
		}},
	}}
}

func renderError(err error) core.Node {
	return core.Text{Content: err.Error(), Style: core.Style{Color: paper, Background: dark}}
}

// Coalesce camera updates on software devices. A slow frame must never block the input loop or queue the entire walk.
func cpuView(cx *core.Scope, view *core.Signal[cameraView], scene *district, painted *core.Signal[bool]) core.Node {
	frames := core.NewSignal(cx, (*core.ImageSource)(nil))
	failure := core.NewSignal(cx, "")
	requests := make(chan cameraView, 1)
	cx.Cleanup(func() { close(requests) })
	cx.Effect(func() {
		v := view.Get()
		if v.width <= 0 || v.height <= 0 {
			return
		}
		select {
		case <-requests:
		default:
		}
		requests <- v
	})
	go func() {
		animate(scene, 0, vec{})
		scene.Lights = nil
		var ir *scenemodel.ImageRenderer
		var lastW, lastH int
		defer func() {
			if ir != nil {
				ir.Close()
			}
		}()
		report := func(err error) { cx.Post(func() { failure.Set(err.Error()); painted.Set(true) }) }
		for v := range requests {
			scale := min(1, 400/max(v.width, v.height))
			w, h := max(1, int(v.width*scale)), max(1, int(v.height*scale))
			if ir == nil || w != lastW || h != lastH {
				if ir != nil {
					ir.Close()
				}
				var err error
				ir, err = scenemodel.NewImageRenderer(scene.Built, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: scenemodel.ShadingUnlit})
				if err != nil {
					report(err)
					return
				}
				lastW, lastH = w, h
			}
			img, err := ir.Render(v.walker().camera(v.width / v.height))
			if err != nil {
				report(err)
				return
			}
			cx.Post(func() { frames.Set(&core.ImageSource{Pixels: img}); painted.Set(true) })
		}
	}()
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if msg := failure.Get(); msg != "" {
			return core.Text{Content: msg, Style: core.Style{Color: paper, Background: dark}}
		}
		return core.Image{TestID: "city-software", SourceFunc: func() core.ImageSource {
			if src := frames.Get(); src != nil {
				return *src
			}
			return core.ImageSource{}
		}, Style: cover}
	})
}

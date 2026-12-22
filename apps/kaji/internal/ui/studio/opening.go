package studio

import (
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	studioassets "github.com/yldm-ai/kaji-assets/runtime/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/city"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
)

var openingLogo = sync.OnceValue(func() *core.SVG { return core.MustParseSVG(studioassets.Wordmark) })

func openingStar(d *core.Drawing, x, y, r float32, c core.Color) {
	d.Save().Translate(x, y).SetFillColor(c).BeginPath().MoveTo(0, -r)
	d.LineTo(.19*r, -.19*r).LineTo(.83*r, 0).LineTo(.19*r, .19*r).LineTo(0, r)
	d.LineTo(-.19*r, .19*r).LineTo(-.83*r, 0).LineTo(-.19*r, -.19*r).Fill().Restore()
}

func drawOpening(d *core.Drawing, size core.Size, t float32) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	drawWaterfront(d, w, h)
	d.SetFillGradient(core.CanvasLinear(0, 0, 0, h,
		core.GradientStop{Offset: 0, Color: core.RGBA(0x081632, .16)},
		core.GradientStop{Offset: .46, Color: core.RGBA(0x101c43, .42)},
		core.GradientStop{Offset: 1, Color: core.RGBA(0x060f29, .94)})).FillRect(0, 0, w, h)
	k := min(w/540, h/500, 1.35)
	x, y := w*.5, h*.47
	d.SetFillGradient(core.CanvasRadial(x, y, 0, x, y, 270*k,
		core.GradientStop{Offset: 0, Color: core.RGBA(0x071832, .89)},
		core.GradientStop{Offset: 1, Color: core.RGBA(0x071832, 0)})).FillRect(0, 0, w, h)
	for i := 1; i <= 48; i++ {
		phase := float32(i) * 2.47
		px := float32(i*673%997) / 997 * w
		py := float32(i*i*41%991)/991*h - 6*k*sin(t+phase)
		if absf(px-x) < 155*k && absf(py-y) < 48*k {
			continue
		}
		light := .5 + .5*sin(phase+1.9*t)
		openingStar(d, px, py, k*(1+light*float32(1+i%4)), core.RGBA(0xffebbb, .22+.64*light))
	}
	d.Save().Translate(x, y).Scale(k, k)
	d.DrawSVGIn(openingLogo(), -122, -36, 244, 244*201.0/688)
	d.Save().Rotate(-.21)
	// Sample the ellipse in screen space so the moving star retains its silhouette.
	d.Save().Scale(1, .36).SetLineWidth(1.4).SetStrokeColor(core.RGBA(0xffe8ae, .57)).BeginPath().Arc(0, 0, 195, 0, 2*math.Pi, false).Stroke().Restore()
	angle := t*1.94 - .65
	for i := range 20 {
		a := angle - float32(i)*.028
		b := a - .031
		d.SetLineWidth(1.8).SetStrokeColor(core.RGBA(0xffebbb, 1-float32(i)/20)).BeginPath().MoveTo(195*cos(a), 70.2*sin(a)).LineTo(195*cos(b), 70.2*sin(b)).Stroke()
	}
	sx, sy := 195*cos(angle), 70.2*sin(angle)
	d.SetFillGradient(core.CanvasRadial(sx, sy, 0, sx, sy, 25, core.GradientStop{Color: core.RGBA(0xffda78, .72)}, core.GradientStop{Offset: 1, Color: core.RGBA(0xffda78, 0)})).FillRect(sx-25, sy-25, 50, 50)
	openingStar(d, sx, sy, 11, core.RGB(0xfff7da))
	openingStar(d, -sx, -sy, 5, motion.Gilt())
	d.Restore().Restore()

	d.Save().Translate(x, h*.875).Scale(k, k)
	const caption = "L O A D I N G"
	font := core.Font{Size: 11, Weight: core.FontWeightSemibold}
	d.SetFillColor(core.RGB(0xfff1d4)).FillText(caption, -float32(d.TextMetrics(caption, font).Width)/2, -15, font)
	d.SetFillColor(core.RGBA(0xffde9a, .44)).FillRect(-85, 7, 170, 1)
	for _, edge := range []float32{-88, 88} {
		openingStar(d, edge, 7.5, 4, motion.Gilt())
	}
	openingStar(d, 80*sin(t*2.2), 7.5, 7, core.RGB(0xffefbd))
	d.Restore()
}

func drawWaterfront(d *core.Drawing, w, h float32) {
	const aspect = 16.0 / 9
	width := max(w, h*aspect)
	d.SetFillColor(motion.Deep()).FillRect(0, 0, w, h)
	d.DrawImageIn(core.ImageSource{Data: city.Cover}, (w-width)/2, (h-width/aspect)/2, width, width/aspect)
}

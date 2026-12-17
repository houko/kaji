// Command kaji-stage renders a GLB turntable in a dedicated process.
package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/nsgo-dev/nsgo-stage/audio"
	"github.com/nsgo-dev/nsgo-stage/motion"
	"github.com/nsgo-dev/nsgo-stage/stage3d"
	"github.com/nsgo-dev/nsgo/core"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: kaji-stage model.glb")
		os.Exit(2)
	}
	if err := render(context.Background(), os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func render(ctx context.Context, model string) error {
	scene, err := stage3d.OpenContext(ctx, model, stage3d.Options{Width: 720, Height: 720, MSAA: 4, StudioLighting: true})
	if err != nil {
		return err
	}
	defer scene.Close()
	clip := turntable(scene)
	if err = motion.Image(ctx, clip, "cover.png", motion.Options{Workers: 1}); err != nil {
		return err
	}
	clip.Sound, err = audio.Render(ctx, score())
	if err != nil {
		return err
	}
	return motion.Video(ctx, clip, "turntable.mp4", motion.Options{Workers: 1, Progress: func(p motion.Progress) {
		if p.Done%6 == 0 {
			fmt.Println(100 * p.Done / p.Total)
		}
	}})
}

func score() audio.Composition {
	keys := &audio.Track{Name: "keys", Instrument: audio.Celesta, Volume: 0.48, Reverb: 0.36}
	pad := &audio.Track{Name: "pad", Instrument: audio.Pad, Volume: 0.55}
	return audio.Composition{Tempo: 120, Bars: 2, Duration: 4 * time.Second, FadeOut: 600 * time.Millisecond, Tracks: []*audio.Track{pad, keys},
		Compose: func(s *audio.Sheet, b audio.Bar) {
			if b.Index == 0 {
				s.Chord(pad, 0, 4, []int{48, 55, 62, 64}, 0.45)
				s.Note(keys, 0, 1, 67, 0.7)
				s.Note(keys, 1.5, 1, 74, 0.5)
				s.Note(keys, 2, 1.5, 76, 0.6)
			} else {
				s.Chord(pad, 0, 3, []int{43, 55, 59, 62}, 0.4)
				s.Note(keys, 0, 1.5, 71, 0.6)
				s.Note(keys, 1, 2, 67, 0.5)
			}
		}}
}

func turntable(scene *stage3d.Scene) motion.Composition {
	return motion.Composition{Width: 1280, Height: 720, Scale: 2, FPS: 30, Frames: 120, Draw: func(d *core.Drawing, f motion.Frame) {
		gold := core.RGB(0xffd184)
		bg := f.Picture(640, 360, func(p *core.Drawing) {
			p.SetFillGradient(core.CanvasLinear(0, 0, 640, 360, core.GradientStop{Offset: 0, Color: core.RGB(0x0b1429)}, core.GradientStop{Offset: 0.6, Color: core.RGB(0x253e59)}, core.GradientStop{Offset: 1, Color: core.RGB(0x101c33)})).FillRect(0, 0, 640, 360)
			p.SetFillColor(gold).FillRect(28, 27, 4, 13)
			p.SetFillColor(core.RGB(0xf6f8ff)).FillText("KAJI   /   DESIGN", 41, 38, core.Font{Size: 12, Weight: core.FontWeightBold})
			p.SetFillColor(core.RGB(0xb8cfdf)).FillText("TURNTABLE", 540, 38, core.Font{Size: 11, Weight: core.FontWeightBold})
			for i := 0; i <= 72; i++ {
				h := float32(3)
				if i%9 == 0 {
					h = 9
				}
				p.FillRect(28+float32(i)*8, 332-h, 1, h)
			}
		})
		d.DrawImageIn(bg, 0, 0, 640, 360)
		t := f.Seconds() / 4
		scene.Draw(d, f, 140, -4, 360, 360, stage3d.DrawOptions{Orbit: &stage3d.Orbit{AzimuthDeg: float32(26 + 360*t), ElevationDeg: float32(14 + 5*math.Sin(2*math.Pi*t))}})
		d.SetFillColor(gold).FillRect(28+float32(t)*576, 318, 2, 16)
		d.FillText(fmt.Sprintf("%03d°", int(math.Round(360*t))), 28, 300, core.Font{Size: 22, Weight: core.FontWeightBold})
	}}
}

// Command kaji-stage renders a GLB turntable in a dedicated process.
package main

import (
	"bufio"
	"context"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/nsgo-dev/nsgo-stage/audio"
	"github.com/nsgo-dev/nsgo-stage/motion"
	"github.com/nsgo-dev/nsgo-stage/stage3d"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	turntableGold      = core.RGB(0xffd184)
	turntableTitleText = core.RGB(0xf6f8ff)
	turntableSubText   = core.RGB(0xb8cfdf)
	turntableTitleFont = core.Font{Size: 12, Weight: core.FontWeightBold}
	turntableSubFont   = core.Font{Size: 11, Weight: core.FontWeightBold}
	turntableDegFont   = core.Font{Size: 22, Weight: core.FontWeightBold}
	turntableBGGrad    = core.CanvasLinear(
		0, 0, 640, 360,
		core.GradientStop{Offset: 0, Color: core.RGB(0x0b1429)},
		core.GradientStop{Offset: 0.6, Color: core.RGB(0x253e59)},
		core.GradientStop{Offset: 1, Color: core.RGB(0x101c33)},
	)
	degreeLabels = func() [361]string {
		var out [361]string
		for i := range out {
			out[i] = fmt.Sprintf("%03d°", i)
		}
		return out
	}()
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

func videoWorkers() int {
	return min(max(runtime.GOMAXPROCS(0), 2), 4)
}

func writePNGAtomic(path string, img image.Image) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".cover-*.png")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	bw := bufio.NewWriterSize(tmp, 256<<10)
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(bw, img); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	keep = true
	return nil
}

func render(ctx context.Context, model string) error {
	// Synthesize the soundtrack concurrently with 3D asset loading and frame-0 cover rendering.
	audioCtx, cancelAudio := context.WithCancel(ctx)
	defer cancelAudio()
	type audioResult struct {
		sound *audio.Sound
		err   error
	}
	audioCh := make(chan audioResult, 1)
	go func() {
		s, err := audio.Render(audioCtx, score())
		audioCh <- audioResult{sound: s, err: err}
	}()

	scene, err := stage3d.OpenContext(ctx, model, stage3d.Options{Width: 720, Height: 720, MSAA: 4, StudioLighting: true})
	if err != nil {
		return err
	}
	defer scene.Close()
	clip := turntable(scene)

	// Render frame 0 once (which also warms stage3d's frame-0 cache) and encode cover.png concurrently with video encoding.
	var coverImg *image.RGBA
	if err := motion.Frames(ctx, clip, motion.Options{From: 0, To: 1, Workers: 1}, func(_ int, img *image.RGBA) error {
		coverImg = img
		return nil
	}); err != nil {
		return err
	}
	coverErrCh := make(chan error, 1)
	go func() {
		coverErrCh <- writePNGAtomic("cover.png", coverImg)
	}()

	ar := <-audioCh
	if ar.err != nil {
		<-coverErrCh
		return ar.err
	}
	clip.Sound = ar.sound

	videoErr := motion.Video(ctx, clip, "turntable.mp4", motion.Options{
		Workers: videoWorkers(),
		Progress: func(p motion.Progress) {
			if p.Done%6 == 0 {
				fmt.Println(100 * p.Done / p.Total)
			}
		},
	})
	coverErr := <-coverErrCh
	if videoErr != nil {
		return videoErr
	}
	return coverErr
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

func drawBackdrop(p *core.Drawing) {
	p.SetFillGradient(turntableBGGrad).FillRect(0, 0, 640, 360)
	p.SetFillColor(turntableGold).FillRect(28, 27, 4, 13)
	p.SetFillColor(turntableTitleText).FillText("KAJI   /   DESIGN", 41, 38, turntableTitleFont)
	p.SetFillColor(turntableSubText).FillText("TURNTABLE", 540, 38, turntableSubFont)
	for i := 0; i <= 72; i++ {
		h := float32(3)
		if i%9 == 0 {
			h = 9
		}
		p.FillRect(28+float32(i)*8, 332-h, 1, h)
	}
}

func degreeLabel(deg int) string {
	if deg >= 0 && deg < len(degreeLabels) {
		return degreeLabels[deg]
	}
	return fmt.Sprintf("%03d°", deg)
}

func turntable(scene *stage3d.Scene) motion.Composition {
	return motion.Composition{Width: 1280, Height: 720, Scale: 2, FPS: 30, Frames: 120, Draw: func(d *core.Drawing, f motion.Frame) {
		bg := f.Picture(640, 360, drawBackdrop)
		d.DrawImageIn(bg, 0, 0, 640, 360)
		t := f.Seconds() / 4
		scene.Draw(d, f, 140, -4, 360, 360, stage3d.DrawOptions{Orbit: &stage3d.Orbit{AzimuthDeg: float32(26 + 360*t), ElevationDeg: float32(14 + 5*math.Sin(2*math.Pi*t))}})
		d.SetFillColor(turntableGold).FillRect(28+float32(t)*576, 318, 2, 16)
		d.FillText(degreeLabel(int(math.Round(360*t))), 28, 300, turntableDegFont)
	}}
}

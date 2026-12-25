package main

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-stage/audio"
	"github.com/nsgo-dev/nsgo/core"
)

func TestDegreeLabelAndWritePNG(t *testing.T) {
	if got := degreeLabel(0); got != "000°" {
		t.Fatalf("degreeLabel(0) = %q, want 000°", got)
	}
	if got := degreeLabel(360); got != "360°" {
		t.Fatalf("degreeLabel(360) = %q, want 360°", got)
	}
	out := filepath.Join(t.TempDir(), "cover.png")
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	if err := writePNGAtomic(out, img); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(out)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("cover.png not written: %v", err)
	}
}

func BenchmarkAudioRender(b *testing.B) {
	ctx := context.Background()
	comp := score()
	b.ResetTimer()
	for range b.N {
		s, err := audio.Render(ctx, comp)
		if err != nil {
			b.Fatal(err)
		}
		if len(s.Samples()) == 0 {
			b.Fatal("empty audio")
		}
	}
}

func BenchmarkWritePNGAtomic1280x720(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = byte(i)
		img.Pix[i+1] = byte(i >> 3)
		img.Pix[i+2] = 0x33
		img.Pix[i+3] = 0xff
	}
	out := filepath.Join(b.TempDir(), "cover.png")
	b.ResetTimer()
	for range b.N {
		if err := writePNGAtomic(out, img); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTurntableRecord120Frames(b *testing.B) {
	clip := turntable(nil)
	b.ReportAllocs()
	for range b.N {
		var d core.Drawing
		for range clip.Frames {
			drawBackdrop(&d)
			d.FillText(degreeLabel(180), 28, 300, turntableDegFont)
			d.Ops = d.Ops[:0]
			d.Images = d.Images[:0]
		}
	}
}

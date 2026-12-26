//go:build !js

package iossim

import (
	"bufio"
	"image"
	"io"
	"testing"
)

func BenchmarkTurnBGRA_Portrait_1080p(b *testing.B) {
	benchTurnBGRA(b, 1080, 1920, 0)
}

func BenchmarkTurnBGRA_LandscapeLeft_1080p(b *testing.B) {
	benchTurnBGRA(b, 1080, 1920, 1)
}

func BenchmarkTurnBGRA_UpsideDown_1080p(b *testing.B) {
	benchTurnBGRA(b, 1080, 1920, 2)
}

func BenchmarkTurnBGRA_LandscapeRight_1080p(b *testing.B) {
	benchTurnBGRA(b, 1080, 1920, 3)
}

func benchTurnBGRA(b *testing.B, w, h, turns int) {
	stride := w*4 + 64 // realistic IOSurface row alignment padding
	src := make([]byte, stride*h)
	for i := range src {
		src[i] = byte(i)
	}
	b.ReportAllocs()
	b.SetBytes(int64(w * h * 4))
	b.ResetTimer()
	for b.Loop() {
		pic := turnBGRA(src, stride, w, h, turns)
		if pic.Pix[0] == 0 && pic.Pix[3] == 0 {
			b.Fatal("unexpected")
		}
	}
}

type benchScreen struct {
	pic *image.RGBA
}

func (s *benchScreen) do(op Op) (*image.RGBA, error) {
	if op.Op == OpCapture {
		return s.pic, nil
	}
	return nil, nil
}

func BenchmarkCallRoundTrip_Touch(b *testing.B) {
	s := &benchScreen{}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serve(inR, outW, s) }()
	b.Cleanup(func() {
		_ = inW.Close()
		_ = outW.Close()
		<-done
	})
	r := bufio.NewReaderSize(outR, 64<<10)
	op := Op{Op: OpTouch, X: 0.421875, Y: 0.65625, Up: false}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Call(inW, r, op); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCallRoundTrip_Capture_720p(b *testing.B) {
	pic := image.NewRGBA(image.Rect(0, 0, 720, 1280))
	for i := range pic.Pix {
		pic.Pix[i] = byte(i)
	}
	s := &benchScreen{pic: pic}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serve(inR, outW, s) }()
	b.Cleanup(func() {
		_ = inW.Close()
		_ = outW.Close()
		<-done
	})
	r := bufio.NewReaderSize(outR, 1<<20)
	op := Op{Op: OpCapture}

	b.ReportAllocs()
	b.SetBytes(int64(len(pic.Pix)))
	b.ResetTimer()
	for b.Loop() {
		got, err := Call(inW, r, op)
		if err != nil || got == nil {
			b.Fatal(err)
		}
	}
}

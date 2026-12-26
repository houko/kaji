//go:build !js

package iossim

import (
	"bufio"
	"errors"
	"image"
	"io"
	"slices"
	"testing"
)

type fakeScreen struct{ ops []Op }

func (f *fakeScreen) do(op Op) (*image.RGBA, error) {
	f.ops = append(f.ops, op)
	switch op.Op {
	case OpCapture:
		pic := image.NewRGBA(image.Rect(0, 0, 3, 2))
		pic.Pix[23] = 7
		return pic, nil
	case OpRotate:
		return nil, errors.New("did not turn")
	}
	return nil, nil
}

func TestCall(t *testing.T) {
	s := &fakeScreen{}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- serve(inR, outW, s) }()
	r := bufio.NewReader(outR)
	pic, err := Call(inW, r, Op{Op: OpCapture})
	if err != nil || pic.Bounds() != image.Rect(0, 0, 3, 2) || pic.Pix[23] != 7 {
		t.Fatalf("capture = %+v, %v", pic, err)
	}
	touch := Op{Op: OpTouch, X: 0.25, Y: 1, Up: true}
	if pic, err := Call(inW, r, touch); err != nil || pic != nil {
		t.Fatalf("touch = %v, %v", pic, err)
	}
	// A refused operation does not end the process.
	var refused *Refusal
	if _, err := Call(inW, r, Op{Op: OpRotate, Orientation: LandscapeLeft}); !errors.As(err, &refused) || refused.Reason != "did not turn" {
		t.Fatalf("rotate = %v", err)
	}
	if _, err := Call(inW, r, Op{Op: OpHome}); err != nil {
		t.Fatal(err)
	}
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if want := []Op{{Op: OpCapture}, touch, {Op: OpRotate, Orientation: LandscapeLeft}, {Op: OpHome}}; !slices.Equal(s.ops, want) {
		t.Fatalf("ops = %+v", s.ops)
	}
	_ = outW.Close()
	if _, err := Call(io.Discard, r, Op{Op: OpHome}); err == nil {
		t.Fatal("a call without a process succeeded")
	}
}

// Each turn shows the pixels where a touch on the turned picture finds them.
func TestTurn(t *testing.T) {
	const w, h, stride = 3, 2, 3*4 + 8
	src := make([]byte, stride*h)
	for y := range h {
		for x := range w {
			copy(src[y*stride+x*4:], []byte{byte(x), byte(y), 200, 0})
		}
	}
	for turns := range 4 {
		pic := turnBGRA(src, stride, w, h, turns)
		b := pic.Bounds()
		if wide := b.Dx() == w; wide != (turns%2 == 0) {
			t.Fatalf("%d turns: %v", turns, b)
		}
		for y := range b.Dy() {
			for x := range b.Dx() {
				fx, fy := unturn(turns, (float64(x)+0.5)/float64(b.Dx()), (float64(y)+0.5)/float64(b.Dy()))
				c := pic.RGBAAt(x, y)
				if int(c.B) != int(fx*w) || int(c.G) != int(fy*h) || c.R != 200 || c.A != 255 {
					t.Errorf("%d turns: pixel %d,%d is %v, a touch lands on %d,%d", turns, x, y, c, int(fx*w), int(fy*h))
				}
			}
		}
	}
}

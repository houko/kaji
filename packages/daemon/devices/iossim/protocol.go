//go:build !js

// Package iossim operates the screen of a booted iOS simulator through Xcode's private CoreSimulator and SimulatorKit frameworks, without Simulator.app and without a display.
//
// Those frameworks change with Xcode and can crash, so Serve runs in a process of its own (`kaji _ios-simulator`), which answers one operation after the other on its standard input and output. The calls are those of alma's SimTool (github.com/yetone/alma, MIT).
package iossim

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
)

// Kinds of Op.
const (
	OpCapture = "capture"
	// OpTouch puts the finger at X, Y, moves it there or lifts it there.
	OpTouch = "touch"
	OpHome  = "home"
	OpKey   = "key"
	// OpRotate turns the device to Orientation.
	OpRotate = "rotate"
)

// Orientations of a device, as UIDeviceOrientation numbers them.
const (
	Portrait       = 1
	UpsideDown     = 2
	LandscapeLeft  = 3
	LandscapeRight = 4
)

// Op is one operation, sent as a line of JSON.
type Op struct {
	Op string `json:"op"`
	// X and Y are fractions of the picture as it is turned now.
	X  float64 `json:"x,omitempty"`
	Y  float64 `json:"y,omitempty"`
	Up bool    `json:"up,omitempty"`
	// Usage is a key of the USB HID keyboard page.
	Usage       uint32 `json:"usage,omitempty"`
	Orientation int    `json:"orientation,omitempty"`
}

// Kinds of answer, the first byte of each; a length of four bytes and the content follow.
const (
	answerOK = iota
	answerError
	// answerPicture is width and height in four bytes each and the pixels in RGBA.
	answerPicture
)

const maxAnswer = 256 << 20

func writeAnswer(w io.Writer, kind byte, parts ...[]byte) error {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	head := binary.BigEndian.AppendUint32([]byte{kind}, uint32(n))
	for _, p := range append([][]byte{head}, parts...) {
		if _, err := w.Write(p); err != nil {
			return err
		}
	}
	return nil
}

// Call sends op over rw and reads its answer; the picture is nil for all but OpCapture.
func Call(w io.Writer, r *bufio.Reader, op Op) (*image.RGBA, error) {
	line, err := json.Marshal(op)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(append(line, '\n')); err != nil {
		return nil, err
	}
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxAnswer {
		return nil, fmt.Errorf("an answer of %d bytes", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	switch head[0] {
	case answerOK:
		return nil, nil
	case answerError:
		return nil, &Refusal{string(body)}
	case answerPicture:
		if len(body) < 8 {
			return nil, errors.New("a picture without a size")
		}
		w, h := int(binary.BigEndian.Uint32(body)), int(binary.BigEndian.Uint32(body[4:]))
		pix := body[8:]
		if w <= 0 || h <= 0 || len(pix)%(w*4) != 0 || len(pix)/(w*4) != h {
			return nil, fmt.Errorf("%d bytes for a %dx%d picture", len(pix), w, h)
		}
		return &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, nil
	}
	return nil, fmt.Errorf("an answer of the unknown kind %d", head[0])
}

// Refusal is an operation the simulator did not take; the process goes on.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return r.Reason }

// screen is a simulator as Serve drives it.
type screen interface {
	do(op Op) (*image.RGBA, error)
}

// serve answers operations until in ends.
func serve(in io.Reader, out io.Writer, s screen) error {
	lines := bufio.NewScanner(in)
	for lines.Scan() {
		var op Op
		err := json.Unmarshal(lines.Bytes(), &op)
		var pic *image.RGBA
		if err == nil {
			pic, err = s.do(op)
		}
		switch {
		case err != nil:
			err = writeAnswer(out, answerError, []byte(err.Error()))
		case pic != nil:
			size := binary.BigEndian.AppendUint32(nil, uint32(pic.Rect.Dx()))
			err = writeAnswer(out, answerPicture, binary.BigEndian.AppendUint32(size, uint32(pic.Rect.Dy())), pic.Pix)
		default:
			err = writeAnswer(out, answerOK)
		}
		if err != nil {
			return err
		}
	}
	return lines.Err()
}

// quarterTurns is how often the picture of the framebuffer, which stays upright, is turned counterclockwise.
func quarterTurns(orientation int) int {
	switch orientation {
	case UpsideDown:
		return 2
	case LandscapeLeft:
		return 1
	case LandscapeRight:
		return 3
	}
	return 0
}

// unturn finds a point of the turned picture on the framebuffer; both are fractions.
func unturn(turns int, x, y float64) (float64, float64) {
	switch turns {
	case 1:
		return 1 - y, x
	case 2:
		return 1 - x, 1 - y
	case 3:
		return y, 1 - x
	}
	return x, y
}

// turnBGRA copies a framebuffer of w by h pixels in BGRA into an upright picture.
func turnBGRA(src []byte, stride, w, h, turns int) *image.RGBA {
	outW, outH := w, h
	if turns%2 == 1 {
		outW, outH = h, w
	}
	pic := image.NewRGBA(image.Rect(0, 0, outW, outH))
	// Where the picture's first pixel is in src, and the way to the next one in a row and to the next row.
	start, right, down := 0, 4, stride
	switch turns {
	case 1:
		start, right, down = (w-1)*4, stride, -4
	case 2:
		start, right, down = (h-1)*stride+(w-1)*4, -4, -stride
	case 3:
		start, right, down = (h-1)*stride, -stride, 4
	}
	to := 0
	for y := range outH {
		from := start + y*down
		for range outW {
			p := src[from : from+4 : from+4]
			q := pic.Pix[to : to+4 : to+4]
			q[0], q[1], q[2], q[3] = p[2], p[1], p[0], 0xff
			from += right
			to += 4
		}
	}
	return pic
}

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
	"math"
	"strconv"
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
	var head [5]byte
	head[0] = kind
	binary.BigEndian.PutUint32(head[1:], uint32(n))
	if n == 0 {
		_, err := w.Write(head[:])
		return err
	}
	if n <= 251 {
		var buf [256]byte
		copy(buf[:5], head[:])
		off := 5
		for _, p := range parts {
			off += copy(buf[off:], p)
		}
		_, err := w.Write(buf[:off])
		return err
	}
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		if _, err := w.Write(p); err != nil {
			return err
		}
	}
	return nil
}

func writePictureAnswer(w io.Writer, pic *image.RGBA) error {
	var head [13]byte
	head[0] = answerPicture
	binary.BigEndian.PutUint32(head[1:5], uint32(8+len(pic.Pix)))
	binary.BigEndian.PutUint32(head[5:9], uint32(pic.Rect.Dx()))
	binary.BigEndian.PutUint32(head[9:13], uint32(pic.Rect.Dy()))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	if len(pic.Pix) == 0 {
		return nil
	}
	_, err := w.Write(pic.Pix)
	return err
}

func isSimpleJSONString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' || c >= 0x7f {
			return false
		}
	}
	return true
}

func appendOpJSON(dst []byte, op Op) ([]byte, bool) {
	if !isSimpleJSONString(op.Op) || math.IsNaN(op.X) || math.IsInf(op.X, 0) || math.IsNaN(op.Y) || math.IsInf(op.Y, 0) {
		return nil, false
	}
	dst = append(dst, `{"op":"`...)
	dst = append(dst, op.Op...)
	dst = append(dst, '"')
	if op.X != 0 {
		dst = append(dst, `,"x":`...)
		dst = strconv.AppendFloat(dst, op.X, 'g', -1, 64)
	}
	if op.Y != 0 {
		dst = append(dst, `,"y":`...)
		dst = strconv.AppendFloat(dst, op.Y, 'g', -1, 64)
	}
	if op.Up {
		dst = append(dst, `,"up":true`...)
	}
	if op.Usage != 0 {
		dst = append(dst, `,"usage":`...)
		dst = strconv.AppendUint(dst, uint64(op.Usage), 10)
	}
	if op.Orientation != 0 {
		dst = append(dst, `,"orientation":`...)
		dst = strconv.AppendInt(dst, int64(op.Orientation), 10)
	}
	dst = append(dst, '}', '\n')
	return dst, true
}

func parseOpFast(raw []byte) (Op, bool) {
	var op Op
	n := len(raw)
	i := 0
	for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
		i++
	}
	if i >= n || raw[i] != '{' {
		return op, false
	}
	i++
	for {
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
			i++
		}
		if i >= n {
			return op, false
		}
		if raw[i] == '}' {
			i++
			for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
				i++
			}
			return op, i == n
		}
		if raw[i] != '"' {
			return op, false
		}
		i++
		kStart := i
		for i < n && raw[i] != '"' {
			if raw[i] == '\\' || raw[i] < 0x20 {
				return op, false
			}
			i++
		}
		if i >= n {
			return op, false
		}
		key := raw[kStart:i]
		i++
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
			i++
		}
		if i >= n || raw[i] != ':' {
			return op, false
		}
		i++
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
			i++
		}
		if i >= n {
			return op, false
		}
		switch string(key) {
		case "op":
			if raw[i] != '"' {
				return op, false
			}
			i++
			vStart := i
			for i < n && raw[i] != '"' {
				if raw[i] == '\\' || raw[i] < 0x20 {
					return op, false
				}
				i++
			}
			if i >= n {
				return op, false
			}
			val := raw[vStart:i]
			i++
			switch string(val) {
			case OpCapture:
				op.Op = OpCapture
			case OpTouch:
				op.Op = OpTouch
			case OpHome:
				op.Op = OpHome
			case OpKey:
				op.Op = OpKey
			case OpRotate:
				op.Op = OpRotate
			default:
				op.Op = string(val)
			}
		case "x", "y":
			vStart := i
			for i < n && raw[i] != ',' && raw[i] != '}' && raw[i] != ' ' && raw[i] != '\t' && raw[i] != '\r' && raw[i] != '\n' {
				i++
			}
			f, err := strconv.ParseFloat(string(raw[vStart:i]), 64)
			if err != nil {
				return op, false
			}
			if key[0] == 'x' {
				op.X = f
			} else {
				op.Y = f
			}
		case "up":
			if i+4 <= n && string(raw[i:i+4]) == "true" {
				op.Up = true
				i += 4
			} else if i+5 <= n && string(raw[i:i+5]) == "false" {
				op.Up = false
				i += 5
			} else {
				return op, false
			}
		case "usage":
			vStart := i
			for i < n && raw[i] >= '0' && raw[i] <= '9' {
				i++
			}
			if i == vStart {
				return op, false
			}
			u, err := strconv.ParseUint(string(raw[vStart:i]), 10, 32)
			if err != nil {
				return op, false
			}
			op.Usage = uint32(u)
		case "orientation":
			vStart := i
			if i < n && raw[i] == '-' {
				i++
			}
			dStart := i
			for i < n && raw[i] >= '0' && raw[i] <= '9' {
				i++
			}
			if i == dStart {
				return op, false
			}
			v, err := strconv.ParseInt(string(raw[vStart:i]), 10, 64)
			if err != nil {
				return op, false
			}
			op.Orientation = int(v)
		default:
			return op, false
		}
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\r' || raw[i] == '\n') {
			i++
		}
		if i < n && raw[i] == ',' {
			i++
			continue
		}
		if i < n && raw[i] == '}' {
			continue
		}
		return op, false
	}
}

// Call sends op over rw and reads its answer; the picture is nil for all but OpCapture.
func Call(w io.Writer, r *bufio.Reader, op Op) (*image.RGBA, error) {
	var stack [128]byte
	if line, ok := appendOpJSON(stack[:0], op); ok {
		if _, err := w.Write(line); err != nil {
			return nil, err
		}
	} else {
		line, err := json.Marshal(op)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			return nil, err
		}
	}
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxAnswer {
		return nil, fmt.Errorf("an answer of %d bytes", n)
	}
	switch head[0] {
	case answerOK:
		if n > 0 {
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return nil, err
			}
		}
		return nil, nil
	case answerError:
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, err
		}
		return nil, &Refusal{string(body)}
	case answerPicture:
		if n < 8 {
			if n > 0 {
				if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
					return nil, err
				}
			}
			return nil, errors.New("a picture without a size")
		}
		var dims [8]byte
		if _, err := io.ReadFull(r, dims[:]); err != nil {
			return nil, err
		}
		w, h := int(binary.BigEndian.Uint32(dims[0:4])), int(binary.BigEndian.Uint32(dims[4:8]))
		pixLen := int(n) - 8
		if w <= 0 || h <= 0 || pixLen%(w*4) != 0 || pixLen/(w*4) != h {
			if pixLen > 0 {
				if _, err := io.CopyN(io.Discard, r, int64(pixLen)); err != nil {
					return nil, err
				}
			}
			return nil, fmt.Errorf("%d bytes for a %dx%d picture", pixLen, w, h)
		}
		pix := make([]byte, pixLen)
		if _, err := io.ReadFull(r, pix); err != nil {
			return nil, err
		}
		return &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, nil
	}
	if n > 0 {
		if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
			return nil, err
		}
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
		raw := lines.Bytes()
		op, ok := parseOpFast(raw)
		var err error
		if !ok {
			err = json.Unmarshal(raw, &op)
		}
		var pic *image.RGBA
		if err == nil {
			pic, err = s.do(op)
		}
		switch {
		case err != nil:
			err = writeAnswer(out, answerError, []byte(err.Error()))
		case pic != nil:
			err = writePictureAnswer(out, pic)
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

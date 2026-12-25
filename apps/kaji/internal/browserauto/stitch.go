package browserauto

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

type pngEncoderPool struct {
	pool sync.Pool
}

func (p *pngEncoderPool) Get() *png.EncoderBuffer {
	if v := p.pool.Get(); v != nil {
		return v.(*png.EncoderBuffer)
	}
	return nil
}

func (p *pngEncoderPool) Put(b *png.EncoderBuffer) {
	p.pool.Put(b)
}

var (
	sharedPNGEncoder = png.Encoder{
		CompressionLevel: png.DefaultCompression,
		BufferPool:       &pngEncoderPool{},
	}
	// fastPNGEncoder uses BestSpeed for multi-frame stitched screenshots where encoding speed dominates.
	fastPNGEncoder = png.Encoder{
		CompressionLevel: png.BestSpeed,
		BufferPool:       &pngEncoderPool{},
	}
	canvasPixPool = sync.Pool{}
	encodeBufPool = sync.Pool{
		New: func() any {
			return &bytes.Buffer{}
		},
	}
	errBudgetExceeded = errors.New("png budget exceeded")
)

type limitWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.limit {
		return 0, errBudgetExceeded
	}
	return w.buf.Write(p)
}

func getCanvas(width, height int) (*image.RGBA, *[]byte) {
	need := width * height * 4
	var bp *[]byte
	if v := canvasPixPool.Get(); v != nil {
		p := v.(*[]byte)
		if cap(*p) >= need {
			bp = p
		} else {
			canvasPixPool.Put(p)
		}
	}
	if bp == nil {
		s := make([]byte, need)
		bp = &s
	} else {
		*bp = (*bp)[:need]
	}
	return &image.RGBA{
		Pix:    *bp,
		Stride: width * 4,
		Rect:   image.Rect(0, 0, width, height),
	}, bp
}

func putCanvas(bp *[]byte) {
	if bp != nil && cap(*bp) <= 16<<20 {
		canvasPixPool.Put(bp)
	}
}

func getEncodeBuf(minCap int) *bytes.Buffer {
	buf := encodeBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if minCap > 0 && buf.Cap() < minCap {
		buf.Grow(minCap)
	}
	return buf
}

func putEncodeBuf(buf *bytes.Buffer) {
	if buf != nil && buf.Cap() <= 4<<20 {
		buf.Reset()
		encodeBufPool.Put(buf)
	}
}

func getCanvasNRGBA(width, height int) (*image.NRGBA, *[]byte) {
	need := width * height * 4
	var bp *[]byte
	if v := canvasPixPool.Get(); v != nil {
		p := v.(*[]byte)
		if cap(*p) >= need {
			bp = p
		} else {
			canvasPixPool.Put(p)
		}
	}
	if bp == nil {
		s := make([]byte, need)
		bp = &s
	} else {
		*bp = (*bp)[:need]
	}
	return &image.NRGBA{
		Pix:    *bp,
		Stride: width * 4,
		Rect:   image.Rect(0, 0, width, height),
	}, bp
}

func blitFrameNRGBA(dst *image.NRGBA, y int, src image.Image) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if r, ok := src.(*image.NRGBA); ok && w == dst.Rect.Dx() && y >= 0 && y+h <= dst.Rect.Dy() && r.Stride == dst.Stride {
		srcOff := (b.Min.Y-r.Rect.Min.Y)*r.Stride + (b.Min.X-r.Rect.Min.X)*4
		dstOff := y * dst.Stride
		copy(dst.Pix[dstOff:dstOff+h*dst.Stride], r.Pix[srcOff:srcOff+h*r.Stride])
		return
	}
	draw.Draw(dst, image.Rect(0, y, w, y+h), src, b.Min, draw.Src)
}

func allNRGBA(frames []image.Image) bool {
	for _, f := range frames {
		if _, ok := f.(*image.NRGBA); !ok {
			return false
		}
	}
	return len(frames) > 0
}

func blitFrame(dst *image.RGBA, y int, src image.Image) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if r, ok := src.(*image.RGBA); ok && w == dst.Rect.Dx() && y >= 0 && y+h <= dst.Rect.Dy() && r.Stride == dst.Stride {
		srcOff := (b.Min.Y-r.Rect.Min.Y)*r.Stride + (b.Min.X-r.Rect.Min.X)*4
		dstOff := y * dst.Stride
		copy(dst.Pix[dstOff:dstOff+h*dst.Stride], r.Pix[srcOff:srcOff+h*r.Stride])
		return
	}
	draw.Draw(dst, image.Rect(0, y, w, y+h), src, b.Min, draw.Src)
}

func decodeSegments(segments []Segment) ([]image.Image, error) {
	frames := make([]image.Image, len(segments))
	if len(segments) == 1 {
		img, err := png.Decode(bytes.NewReader(segments[0].PNG))
		if err != nil {
			return nil, err
		}
		frames[0] = img
		return frames, nil
	}
	workers := min(len(segments), runtime.GOMAXPROCS(0))
	if workers < 1 {
		workers = 1
	}
	var (
		wg       sync.WaitGroup
		nextIdx  atomic.Int32
		errOnce  sync.Once
		firstErr error
	)
	runWorker := func() {
		var rd bytes.Reader
		for {
			i := int(nextIdx.Add(1) - 1)
			if i >= len(segments) {
				return
			}
			rd.Reset(segments[i].PNG)
			img, err := png.Decode(&rd)
			if err != nil {
				errOnce.Do(func() { firstErr = err })
				return
			}
			frames[i] = img
		}
	}
	wg.Add(workers - 1)
	for w := 1; w < workers; w++ {
		go func() {
			defer wg.Done()
			runWorker()
		}()
	}
	runWorker()
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return frames, nil
}

// MaxFullPageSegments caps how many viewport frames a full-page screenshot stitches, which keeps the PNG within the session frame budget. Frames are stitched only where the target cannot render a whole page itself (core.Ref.Snapshot answers core.CodeUnavailable).
const MaxFullPageSegments = 12

// Segment is one viewport capture taken with the page scrolled to OffsetY CSS pixels.
type Segment struct {
	PNG     []byte
	OffsetY float64
}

// FullPageOffsets returns the scroll offsets that cover a page of scrollHeight CSS pixels with viewports of viewportHeight, the last one aligned to the bottom, and whether the page was longer than MaxFullPageSegments viewports.
func FullPageOffsets(scrollHeight, viewportHeight float64) ([]float64, bool) {
	if viewportHeight <= 0 || scrollHeight <= viewportHeight {
		return []float64{0}, false
	}
	n := int(math.Ceil(scrollHeight / viewportHeight))
	truncated := false
	if n > MaxFullPageSegments {
		n, truncated = MaxFullPageSegments, true
	}
	offsets := make([]float64, 0, n)
	for i := 0; i < n; i++ {
		y := float64(i) * viewportHeight
		if !truncated && y+viewportHeight > scrollHeight {
			y = scrollHeight - viewportHeight
		}
		offsets = append(offsets, y)
	}
	return offsets, truncated
}

// StitchPNG draws viewport captures into one image of the page's full height. viewportHeight converts CSS pixels to the captures' device pixels.
func StitchPNG(segments []Segment, viewportHeight float64) ([]byte, int, int, error) {
	if len(segments) == 0 || viewportHeight <= 0 {
		return nil, 0, 0, errors.New("no frames to stitch")
	}
	frames, err := decodeSegments(segments)
	if err != nil {
		return nil, 0, 0, err
	}
	first := frames[0].Bounds()
	scale := float64(first.Dy()) / viewportHeight
	last := segments[len(segments)-1]
	height := int(math.Round(last.OffsetY*scale)) + frames[len(frames)-1].Bounds().Dy()
	estBytes := 0
	for i := range segments {
		estBytes += len(segments[i].PNG)
	}
	var buf bytes.Buffer
	buf.Grow(estBytes + estBytes/4 + 1024)
	if allNRGBA(frames) {
		canvas, bp := getCanvasNRGBA(first.Dx(), height)
		defer putCanvas(bp)
		for i, f := range frames {
			y := int(math.Round(segments[i].OffsetY * scale))
			blitFrameNRGBA(canvas, y, f)
		}
		if err := fastPNGEncoder.Encode(&buf, canvas); err != nil {
			return nil, 0, 0, err
		}
		return buf.Bytes(), canvas.Bounds().Dx(), canvas.Bounds().Dy(), nil
	}
	canvas, bp := getCanvas(first.Dx(), height)
	defer putCanvas(bp)
	for i, f := range frames {
		y := int(math.Round(segments[i].OffsetY * scale))
		blitFrame(canvas, y, f)
	}
	if err := fastPNGEncoder.Encode(&buf, canvas); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), canvas.Bounds().Dx(), canvas.Bounds().Dy(), nil
}

// PNGSize returns a PNG's pixel size.
func PNGSize(data []byte) (int, int, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, err
	}
	return cfg.Width, cfg.Height, nil
}

// StitchPNGWithin stitches segments into one PNG of at most maxBytes, dropping frames from the bottom of the page until it fits, and reports whether any were dropped. A single frame that is still too large is an error.
func StitchPNGWithin(segments []Segment, viewportHeight float64, maxBytes int) ([]byte, int, int, bool, error) {
	if len(segments) == 0 || viewportHeight <= 0 {
		return nil, 0, 0, false, errors.New("no frames to stitch")
	}
	if len(segments) == 1 {
		data := segments[0].PNG
		w, h, err := PNGSize(data)
		if err != nil {
			return nil, 0, 0, false, err
		}
		if len(data) <= maxBytes {
			return data, w, h, false, nil
		}
		return nil, 0, 0, false, fmt.Errorf("the captured frame is larger than the %d MB screenshot limit", maxBytes>>20)
	}

	// Decode all frames once in parallel instead of re-decoding on every halving step.
	frames, err := decodeSegments(segments)
	if err != nil {
		return nil, 0, 0, false, err
	}
	first := frames[0].Bounds()
	width := first.Dx()
	scale := float64(first.Dy()) / viewportHeight
	var ysBuf [MaxFullPageSegments]int
	var ys []int
	if len(frames) <= len(ysBuf) {
		ys = ysBuf[:len(frames)]
	} else {
		ys = make([]int, len(frames))
	}
	hasOverlap := false
	for i := range frames {
		ys[i] = int(math.Round(segments[i].OffsetY * scale))
		if i > 0 && ys[i] < ys[i-1]+frames[i-1].Bounds().Dy() {
			hasOverlap = true
		}
	}
	fullHeight := ys[len(frames)-1] + frames[len(frames)-1].Bounds().Dy()
	useNRGBA := allNRGBA(frames)
	var (
		canvasRGBA  *image.RGBA
		canvasNRGBA *image.NRGBA
		bp          *[]byte
	)
	if useNRGBA {
		canvasNRGBA, bp = getCanvasNRGBA(width, fullHeight)
		defer putCanvas(bp)
		if !hasOverlap {
			for i, f := range frames {
				blitFrameNRGBA(canvasNRGBA, ys[i], f)
			}
		}
	} else {
		canvasRGBA, bp = getCanvas(width, fullHeight)
		defer putCanvas(bp)
		if !hasOverlap {
			for i, f := range frames {
				blitFrame(canvasRGBA, ys[i], f)
			}
		}
	}

	buf := getEncodeBuf(min(maxBytes+4096, 1<<20))
	defer putEncodeBuf(buf)
	lw := limitWriter{buf: buf, limit: maxBytes}
	for n := len(segments); n > 0; n /= 2 {
		if n == 1 {
			data := segments[0].PNG
			if len(data) <= maxBytes {
				return data, width, first.Dy(), n < len(segments), nil
			}
			continue
		}
		h := ys[n-1] + frames[n-1].Bounds().Dy()
		var img image.Image
		if useNRGBA {
			if !hasOverlap {
				img = canvasNRGBA.SubImage(image.Rect(0, 0, width, h))
			} else {
				subCanvas := canvasNRGBA.SubImage(image.Rect(0, 0, width, h)).(*image.NRGBA)
				for i := 0; i < n; i++ {
					blitFrameNRGBA(subCanvas, ys[i], frames[i])
				}
				img = subCanvas
			}
		} else if !hasOverlap {
			img = canvasRGBA.SubImage(image.Rect(0, 0, width, h))
		} else {
			subCanvas := canvasRGBA.SubImage(image.Rect(0, 0, width, h)).(*image.RGBA)
			for i := 0; i < n; i++ {
				blitFrame(subCanvas, ys[i], frames[i])
			}
			img = subCanvas
		}
		buf.Reset()
		err := fastPNGEncoder.Encode(&lw, img)
		if errors.Is(err, errBudgetExceeded) {
			continue
		}
		if err != nil {
			return nil, 0, 0, false, err
		}
		if buf.Len() <= maxBytes {
			out := make([]byte, buf.Len())
			copy(out, buf.Bytes())
			return out, width, h, n < len(segments), nil
		}
	}
	return nil, 0, 0, false, fmt.Errorf("the captured frame is larger than the %d MB screenshot limit", maxBytes>>20)
}

// CropPNGWithin returns a PNG of at most maxBytes: data itself when it fits, else its top part, halving the height until it fits, and reports whether it was cropped. An image a row high that is still too large is an error.
func CropPNGWithin(data []byte, maxBytes int) ([]byte, int, int, bool, error) {
	if len(data) <= maxBytes {
		w, h, err := PNGSize(data)
		return data, w, h, false, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, false, err
	}
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, 0, 0, false, fmt.Errorf("cannot crop a %T", img)
	}
	b := img.Bounds()
	buf := getEncodeBuf(min(len(data), maxBytes+4096))
	defer putEncodeBuf(buf)
	lw := limitWriter{buf: buf, limit: maxBytes}
	for h := b.Dy() / 2; h > 0; h /= 2 {
		buf.Reset()
		err := sharedPNGEncoder.Encode(&lw, sub.SubImage(image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+h)))
		if errors.Is(err, errBudgetExceeded) {
			continue
		}
		if err != nil {
			return nil, 0, 0, false, err
		}
		if buf.Len() <= maxBytes {
			out := make([]byte, buf.Len())
			copy(out, buf.Bytes())
			return out, b.Dx(), h, true, nil
		}
	}
	return nil, 0, 0, false, fmt.Errorf("the captured page is larger than the %d MB screenshot limit", maxBytes>>20)
}

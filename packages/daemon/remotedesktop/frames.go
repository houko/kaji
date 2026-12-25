package remotedesktop

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// flushableBuffer implements jpeg's internal writer interface (io.Writer + io.ByteWriter + Flush() error)
// so image/jpeg.Encode writes directly into the pooled bytes.Buffer without allocating a 4 KiB bufio.Writer.
type flushableBuffer struct {
	*bytes.Buffer
}

func (flushableBuffer) Flush() error { return nil }

// tileSize is the side of the squares compared between frames to find what changed.
const tileSize = 64

// keyShare is the share of changed tiles past which a frame is sent whole: one JPEG of the screen is smaller than many of most of it.
const keyShare = 0.6

// parallelScaleMinPixels is the destination pixel count above which scaleInto splits rows across workers.
const parallelScaleMinPixels = 256 * 256

var jpegBufPool = sync.Pool{
	New: func() any {
		b := new(bytes.Buffer)
		b.Grow(64 * 1024)
		return b
	},
}

type scaleXTaps struct {
	x0 []int
	x1 []int
	wx []uint32
}

var scaleTapPool = sync.Pool{
	New: func() any { return &scaleXTaps{} },
}

func putJPEGBuf(b *bytes.Buffer) {
	if b.Cap() <= 2*1024*1024 {
		jpegBufPool.Put(b)
	}
}

// frameSize fits a capture of w by h pixels into maxW by maxH, keeping its shape and never enlarging it; zero limits leave that side free.
func frameSize(w, h, maxW, maxH int) (int, int) {
	scale := 1.0
	if maxW > 0 && w > maxW {
		scale = float64(maxW) / float64(w)
	}
	if maxH > 0 && float64(h)*scale > float64(maxH) {
		scale = float64(maxH) / float64(h)
	}
	fw, fh := max(int(float64(w)*scale), 1), max(int(float64(h)*scale), 1)
	return fw, fh
}

// scaleInto draws src into dst, resized to dst's bounds.
func scaleInto(dst *image.RGBA, src *image.RGBA) {
	sb := src.Bounds()
	db := dst.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dstW, dstH := db.Dx(), db.Dy()
	if dstW <= 0 || dstH <= 0 || srcW <= 0 || srcH <= 0 {
		return
	}
	if dstW == srcW && dstH == srcH {
		if dst.Stride == src.Stride && db.Min == sb.Min && len(dst.Pix) == len(src.Pix) {
			copy(dst.Pix, src.Pix)
			return
		}
		rowBytes := dstW * 4
		for y := 0; y < dstH; y++ {
			so := src.PixOffset(sb.Min.X, sb.Min.Y+y)
			do := dst.PixOffset(db.Min.X, db.Min.Y+y)
			copy(dst.Pix[do:do+rowBytes], src.Pix[so:so+rowBytes])
		}
		return
	}
	if srcW == dstW*2 && srcH == dstH*2 {
		scaleBox2xRGBA(dst, src)
		return
	}
	scaleBilinearRGBA(dst, src)
}

func runRowStripes(dstH, totalPixels int, fn func(yStart, yEnd int)) {
	workers := 1
	if totalPixels >= parallelScaleMinPixels {
		workers = min(runtime.GOMAXPROCS(0), 8, dstH/16)
	}
	if workers <= 1 {
		fn(0, dstH)
		return
	}
	var wg sync.WaitGroup
	wg.Add(workers - 1)
	for w := 1; w < workers; w++ {
		y0 := w * dstH / workers
		y1 := (w + 1) * dstH / workers
		go func(start, end int) {
			defer wg.Done()
			fn(start, end)
		}(y0, y1)
	}
	fn(0, dstH/workers)
	wg.Wait()
}

// scaleBox2xRGBA performs an exact 2x2 box downscale for Retina displays using SWAR 64/32-bit lane arithmetic.
func scaleBox2xRGBA(dst, src *image.RGBA) {
	sb, db := src.Bounds(), dst.Bounds()
	dstW, dstH := db.Dx(), db.Dy()
	srcStride, dstStride := src.Stride, dst.Stride
	srcBase := src.PixOffset(sb.Min.X, sb.Min.Y)
	dstBase := dst.PixOffset(db.Min.X, db.Min.Y)
	sPix, dPix := src.Pix, dst.Pix

	runRowStripes(dstH, dstW*dstH, func(yStart, yEnd int) {
		for y := yStart; y < yEnd; y++ {
			s0 := srcBase + (y*2)*srcStride
			s1 := s0 + srcStride
			d := dstBase + y*dstStride
			row0 := sPix[s0 : s0+dstW*8]
			row1 := sPix[s1 : s1+dstW*8]
			dRow := dPix[d : d+dstW*4]
			for x := 0; x < dstW; x++ {
				sx := x * 8
				dx := x * 4
				q0 := binary.LittleEndian.Uint64(row0[sx:])
				q1 := binary.LittleEndian.Uint64(row1[sx:])
				p00, p01 := uint32(q0), uint32(q0>>32)
				p10, p11 := uint32(q1), uint32(q1>>32)
				rb := (((p00 & 0x00ff00ff) + (p01 & 0x00ff00ff) + (p10 & 0x00ff00ff) + (p11 & 0x00ff00ff) + 0x00020002) >> 2) & 0x00ff00ff
				ga := ((((p00 >> 8) & 0x00ff00ff) + ((p01 >> 8) & 0x00ff00ff) + ((p10 >> 8) & 0x00ff00ff) + ((p11 >> 8) & 0x00ff00ff) + 0x00020002) >> 2) & 0x00ff00ff
				binary.LittleEndian.PutUint32(dRow[dx:], rb|(ga<<8))
			}
		}
	})
}

// scaleBilinearRGBA scales src into dst using 8-bit fixed-point bilinear interpolation.
func scaleBilinearRGBA(dst, src *image.RGBA) {
	sb, db := src.Bounds(), dst.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dstW, dstH := db.Dx(), db.Dy()

	taps := scaleTapPool.Get().(*scaleXTaps)
	if cap(taps.x0) < dstW {
		taps.x0 = make([]int, dstW)
		taps.x1 = make([]int, dstW)
		taps.wx = make([]uint32, dstW)
	} else {
		taps.x0 = taps.x0[:dstW]
		taps.x1 = taps.x1[:dstW]
		taps.wx = taps.wx[:dstW]
	}
	defer scaleTapPool.Put(taps)

	x0Tab, x1Tab, wxTab := taps.x0, taps.x1, taps.wx
	xRatio := float64(srcW) / float64(dstW)
	maxSX := srcW - 1
	for x := 0; x < dstW; x++ {
		fx := (float64(x)+0.5)*xRatio - 0.5
		if fx <= 0 {
			x0Tab[x], x1Tab[x], wxTab[x] = 0, 0, 0
			continue
		}
		if fx >= float64(maxSX) {
			off := maxSX * 4
			x0Tab[x], x1Tab[x], wxTab[x] = off, off, 0
			continue
		}
		ix := int(fx)
		x0Tab[x] = ix * 4
		x1Tab[x] = (ix + 1) * 4
		wxTab[x] = uint32(math.Round((fx - float64(ix)) * 256))
	}

	srcStride, dstStride := src.Stride, dst.Stride
	srcBase := src.PixOffset(sb.Min.X, sb.Min.Y)
	dstBase := dst.PixOffset(db.Min.X, db.Min.Y)
	sPix, dPix := src.Pix, dst.Pix
	yRatio := float64(srcH) / float64(dstH)
	maxSY := srcH - 1
	srcRowLen := srcW * 4

	runRowStripes(dstH, dstW*dstH, func(yStart, yEnd int) {
		for y := yStart; y < yEnd; y++ {
			fy := (float64(y)+0.5)*yRatio - 0.5
			var y0, y1 int
			var wy uint32
			if fy <= 0 {
				y0, y1, wy = 0, 0, 0
			} else if fy >= float64(maxSY) {
				y0, y1, wy = maxSY, maxSY, 0
			} else {
				y0 = int(fy)
				y1 = y0 + 1
				wy = uint32(math.Round((fy - float64(y0)) * 256))
			}
			iwy64 := uint64(256 - wy)
			wy64 := uint64(wy)
			sRow0 := sPix[srcBase+y0*srcStride : srcBase+y0*srcStride+srcRowLen]
			sRow1 := sPix[srcBase+y1*srcStride : srcBase+y1*srcStride+srcRowLen]
			dRow := dPix[dstBase+y*dstStride : dstBase+y*dstStride+dstW*4]
			for x := 0; x < dstW; x++ {
				o0 := x0Tab[x]
				o1 := x1Tab[x]
				wx := uint64(wxTab[x])
				iwx := 256 - wx
				dx := x * 4

				p00 := uint64(binary.LittleEndian.Uint32(sRow0[o0:]))
				p01 := uint64(binary.LittleEndian.Uint32(sRow0[o1:]))
				p10 := uint64(binary.LittleEndian.Uint32(sRow1[o0:]))
				p11 := uint64(binary.LittleEndian.Uint32(sRow1[o1:]))

				// Pack R in bits 0..31 and B in bits 32..63 (each <= 255*256*256+32768 < 2^25, zero lane carry).
				rb0 := ((p00 & 0xff) | ((p00 & 0x00ff0000) << 16))*iwx + ((p01 & 0xff) | ((p01 & 0x00ff0000) << 16))*wx
				rb1 := ((p10 & 0xff) | ((p10 & 0x00ff0000) << 16))*iwx + ((p11 & 0xff) | ((p11 & 0x00ff0000) << 16))*wx
				rb := (rb0*iwy64 + rb1*wy64 + 0x00008000_00008000) >> 16

				// Pack G in bits 0..31 and A in bits 32..63.
				ga0 := (((p00 >> 8) & 0xff) | ((p00 & 0xff000000) << 8))*iwx + (((p01 >> 8) & 0xff) | ((p01 & 0xff000000) << 8))*wx
				ga1 := (((p10 >> 8) & 0xff) | ((p10 & 0xff000000) << 8))*iwx + (((p11 >> 8) & 0xff) | ((p11 & 0xff000000) << 8))*wx
				ga := (ga0*iwy64 + ga1*wy64 + 0x00008000_00008000) >> 16

				px := uint32(rb&0xff) | uint32((ga&0xff)<<8) | uint32((rb>>16)&0x00ff0000) | uint32((ga>>8)&0xff000000)
				binary.LittleEndian.PutUint32(dRow[dx:], px)
			}
		}
	})
}

// changedRects compares cur with prev, both frames of the same size, and returns the rectangles to send: runs of changed tiles along each row of tiles, or the whole frame when prev is nil or most tiles changed. key is whether it is the whole frame.
func changedRects(prev, cur *image.RGBA) (rects []image.Rectangle, key bool) {
	b := cur.Bounds()
	if prev == nil || prev.Bounds() != b {
		return []image.Rectangle{b}, true
	}
	w, h := b.Dx(), b.Dy()
	contiguous := prev.Stride == cur.Stride && prev.Stride == w*4 && b.Min == (image.Point{})
	if contiguous && bytes.Equal(prev.Pix, cur.Pix) {
		return nil, false
	}

	cols, rows := (w+tileSize-1)/tileSize, (h+tileSize-1)/tileSize
	keyThreshold := keyShare * float64(cols*rows)
	changed := 0
	stride := cur.Stride
	for ty := range rows {
		y0 := ty * tileSize
		y1 := min(y0+tileSize, h)
		if contiguous {
			bandStart := y0 * stride
			bandEnd := y1 * stride
			if bytes.Equal(prev.Pix[bandStart:bandEnd], cur.Pix[bandStart:bandEnd]) {
				continue
			}
		}
		runStart := -1
		for tx := 0; tx <= cols; tx++ {
			dirty := tx < cols && tileDiffers(prev, cur, b, tx, ty, y0, y1)
			if dirty {
				changed++
				if float64(changed) > keyThreshold {
					return []image.Rectangle{b}, true
				}
				if runStart < 0 {
					runStart = tx
				}
				continue
			}
			if runStart >= 0 {
				r := image.Rect(b.Min.X+runStart*tileSize, b.Min.Y+y0, b.Min.X+min(tx*tileSize, w), b.Min.Y+y1)
				rects = append(rects, r)
				runStart = -1
			}
		}
	}
	if len(rects) <= 1 {
		return rects, false
	}
	return mergeColumns(rects), false
}

// mergeColumns joins a run with the one right below it when they span the same columns, so a changed block becomes one rectangle rather than one per row of tiles.
func mergeColumns(rects []image.Rectangle) []image.Rectangle {
	out := rects[:0]
	for _, r := range rects {
		merged := false
		// Rects arrive in non-decreasing Min.Y order; scan backwards while candidates can still touch r.Min.Y.
		for i := len(out) - 1; i >= 0; i-- {
			if out[i].Max.Y < r.Min.Y {
				break
			}
			if out[i].Min.X == r.Min.X && out[i].Max.X == r.Max.X && out[i].Max.Y == r.Min.Y {
				out[i].Max.Y = r.Max.Y
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, r)
		}
	}
	return out
}

func tileDiffers(prev, cur *image.RGBA, b image.Rectangle, tx, ty, y0, y1 int) bool {
	x0 := tx * tileSize
	x1 := min(x0+tileSize, b.Dx())
	rowBytes := (x1 - x0) * 4
	pOff := prev.PixOffset(b.Min.X+x0, b.Min.Y+y0)
	cOff := cur.PixOffset(b.Min.X+x0, b.Min.Y+y0)
	pStride, cStride := prev.Stride, cur.Stride
	pPix, cPix := prev.Pix, cur.Pix
	for y := y0; y < y1; y++ {
		if !bytes.Equal(pPix[pOff:pOff+rowBytes], cPix[cOff:cOff+rowBytes]) {
			return true
		}
		pOff += pStride
		cOff += cStride
	}
	return false
}

// encodeRects encodes each rectangle of frame as a JPEG at quality.
func encodeRects(frame *image.RGBA, rects []image.Rectangle, quality int) ([]protocol.RemoteDesktopRect, [][]byte, error) {
	n := len(rects)
	if n == 0 {
		return nil, nil, nil
	}
	out := make([]protocol.RemoteDesktopRect, n)
	jpegs := make([][]byte, n)
	opts := &jpeg.Options{Quality: quality}

	// Sequential fast path for single rect or tiny total area: encode into one pooled buffer.
	totalPixels := 0
	for i, r := range rects {
		out[i] = protocol.RemoteDesktopRect{X: r.Min.X, Y: r.Min.Y, W: r.Dx(), H: r.Dy()}
		totalPixels += r.Dx() * r.Dy()
	}
	if n == 1 || totalPixels < 64*64*4 {
		buf := jpegBufPool.Get().(*bytes.Buffer)
		defer putJPEGBuf(buf)
		buf.Reset()
		fw := flushableBuffer{buf}
		var offBuf [16]int
		offsets := offBuf[:0]
		if n+1 > len(offBuf) {
			offsets = make([]int, n+1)
		} else {
			offsets = offBuf[:n+1]
		}
		offsets[0] = 0
		for i, r := range rects {
			if err := jpeg.Encode(fw, frame.SubImage(r), opts); err != nil {
				return nil, nil, err
			}
			offsets[i+1] = buf.Len()
		}
		slab := bytes.Clone(buf.Bytes())
		for i := range n {
			jpegs[i] = slab[offsets[i]:offsets[i+1]]
		}
		return out, jpegs, nil
	}

	// Parallel JPEG encoding across dirty rectangles.
	workers := min(n, runtime.GOMAXPROCS(0))
	var (
		wg       sync.WaitGroup
		nextIdx  atomic.Int32
		errOnce  sync.Once
		firstErr error
	)
	runWorker := func() {
		buf := jpegBufPool.Get().(*bytes.Buffer)
		defer putJPEGBuf(buf)
		fw := flushableBuffer{buf}
		for {
			idx := int(nextIdx.Add(1) - 1)
			if idx >= n {
				return
			}
			buf.Reset()
			if err := jpeg.Encode(fw, frame.SubImage(rects[idx]), opts); err != nil {
				errOnce.Do(func() { firstErr = err })
				return
			}
			jpegs[idx] = bytes.Clone(buf.Bytes())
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
		return nil, nil, firstErr
	}
	return out, jpegs, nil
}

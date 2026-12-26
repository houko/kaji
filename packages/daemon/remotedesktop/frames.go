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
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var hostLittleEndian = func() bool {
	var v uint16 = 1
	return *(*byte)(unsafe.Pointer(&v)) == 1
}()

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

type bilinearTap struct {
	off0 uint32
	off1 uint32
	wx   uint32
	_    uint32
}

type scaleXTaps struct {
	taps []bilinearTap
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

// scaleBox2xRGBA performs an exact 2x2 box downscale for Retina displays using SWAR 64-bit lane arithmetic.
func scaleBox2xRGBA(dst, src *image.RGBA) {
	sb, db := src.Bounds(), dst.Bounds()
	dstW, dstH := db.Dx(), db.Dy()
	srcStride, dstStride := src.Stride, dst.Stride
	srcBase := src.PixOffset(sb.Min.X, sb.Min.Y)
	dstBase := dst.PixOffset(db.Min.X, db.Min.Y)
	sPix, dPix := src.Pix, dst.Pix

	runRowStripes(dstH, dstW*dstH, func(yStart, yEnd int) {
		const mask64 = 0x00ff00ff00ff00ff
		if hostLittleEndian {
			sBasePtr := unsafe.Pointer(unsafe.SliceData(sPix))
			dBasePtr := unsafe.Pointer(unsafe.SliceData(dPix))
			for y := yStart; y < yEnd; y++ {
				s0 := srcBase + (y*2)*srcStride
				s1 := s0 + srcStride
				d := dstBase + y*dstStride
				r0 := unsafe.Add(sBasePtr, s0)
				r1 := unsafe.Add(sBasePtr, s1)
				dr := unsafe.Add(dBasePtr, d)
				x := 0
				for ; x+3 < dstW; x += 4 {
					sx := uintptr(x * 8)
					dx := uintptr(x * 4)
					q0a := *(*uint64)(unsafe.Add(r0, sx))
					q1a := *(*uint64)(unsafe.Add(r1, sx))
					rb01a := (q0a & mask64) + (q1a & mask64)
					ga01a := ((q0a >> 8) & mask64) + ((q1a >> 8) & mask64)
					rba := ((uint32(rb01a) + uint32(rb01a>>32) + 0x00020002) >> 2) & 0x00ff00ff
					gaa := ((uint32(ga01a) + uint32(ga01a>>32) + 0x00020002) >> 2) & 0x00ff00ff
					pxa := rba | (gaa << 8)

					q0b := *(*uint64)(unsafe.Add(r0, sx+8))
					q1b := *(*uint64)(unsafe.Add(r1, sx+8))
					rb01b := (q0b & mask64) + (q1b & mask64)
					ga01b := ((q0b >> 8) & mask64) + ((q1b >> 8) & mask64)
					rbb := ((uint32(rb01b) + uint32(rb01b>>32) + 0x00020002) >> 2) & 0x00ff00ff
					gab := ((uint32(ga01b) + uint32(ga01b>>32) + 0x00020002) >> 2) & 0x00ff00ff
					pxb := rbb | (gab << 8)

					*(*uint64)(unsafe.Add(dr, dx)) = uint64(pxa) | (uint64(pxb) << 32)

					q0c := *(*uint64)(unsafe.Add(r0, sx+16))
					q1c := *(*uint64)(unsafe.Add(r1, sx+16))
					rb01c := (q0c & mask64) + (q1c & mask64)
					ga01c := ((q0c >> 8) & mask64) + ((q1c >> 8) & mask64)
					rbc := ((uint32(rb01c) + uint32(rb01c>>32) + 0x00020002) >> 2) & 0x00ff00ff
					gac := ((uint32(ga01c) + uint32(ga01c>>32) + 0x00020002) >> 2) & 0x00ff00ff
					pxc := rbc | (gac << 8)

					q0d := *(*uint64)(unsafe.Add(r0, sx+24))
					q1d := *(*uint64)(unsafe.Add(r1, sx+24))
					rb01d := (q0d & mask64) + (q1d & mask64)
					ga01d := ((q0d >> 8) & mask64) + ((q1d >> 8) & mask64)
					rbd := ((uint32(rb01d) + uint32(rb01d>>32) + 0x00020002) >> 2) & 0x00ff00ff
					gad := ((uint32(ga01d) + uint32(ga01d>>32) + 0x00020002) >> 2) & 0x00ff00ff
					pxd := rbd | (gad << 8)

					*(*uint64)(unsafe.Add(dr, dx+8)) = uint64(pxc) | (uint64(pxd) << 32)
				}
				for ; x < dstW; x++ {
					sx := uintptr(x * 8)
					q0 := *(*uint64)(unsafe.Add(r0, sx))
					q1 := *(*uint64)(unsafe.Add(r1, sx))
					rb01 := (q0 & mask64) + (q1 & mask64)
					ga01 := ((q0 >> 8) & mask64) + ((q1 >> 8) & mask64)
					rb := ((uint32(rb01) + uint32(rb01>>32) + 0x00020002) >> 2) & 0x00ff00ff
					ga := ((uint32(ga01) + uint32(ga01>>32) + 0x00020002) >> 2) & 0x00ff00ff
					*(*uint32)(unsafe.Add(dr, uintptr(x*4))) = rb | (ga << 8)
				}
			}
			return
		}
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
				rb01 := (q0 & mask64) + (q1 & mask64)
				ga01 := ((q0 >> 8) & mask64) + ((q1 >> 8) & mask64)
				rb := ((uint32(rb01) + uint32(rb01>>32) + 0x00020002) >> 2) & 0x00ff00ff
				ga := ((uint32(ga01) + uint32(ga01>>32) + 0x00020002) >> 2) & 0x00ff00ff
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

	tapsBuf := scaleTapPool.Get().(*scaleXTaps)
	if cap(tapsBuf.taps) < dstW {
		tapsBuf.taps = make([]bilinearTap, dstW)
	} else {
		tapsBuf.taps = tapsBuf.taps[:dstW]
	}
	defer scaleTapPool.Put(tapsBuf)

	taps := tapsBuf.taps
	xRatio := float64(srcW) / float64(dstW)
	maxSX := srcW - 1
	fastStart := dstW
	fastEnd := 0
	for x := 0; x < dstW; x++ {
		fx := (float64(x)+0.5)*xRatio - 0.5
		if fx <= 0 {
			taps[x] = bilinearTap{off0: 0, off1: 0, wx: 0}
			continue
		}
		if fx >= float64(maxSX) {
			off := uint32(maxSX * 4)
			taps[x] = bilinearTap{off0: off, off1: off, wx: 0}
			continue
		}
		ix := int(fx)
		taps[x] = bilinearTap{
			off0: uint32(ix * 4),
			off1: uint32((ix + 1) * 4),
			wx:   uint32(math.Round((fx - float64(ix)) * 256)),
		}
		if fastStart == dstW {
			fastStart = x
		}
		fastEnd = x + 1
	}

	srcStride, dstStride := src.Stride, dst.Stride
	srcBase := src.PixOffset(sb.Min.X, sb.Min.Y)
	dstBase := dst.PixOffset(db.Min.X, db.Min.Y)
	sPix, dPix := src.Pix, dst.Pix
	yRatio := float64(srcH) / float64(dstH)
	maxSY := srcH - 1
	srcRowLen := srcW * 4

	runRowStripes(dstH, dstW*dstH, func(yStart, yEnd int) {
		if hostLittleEndian {
			sBasePtr := unsafe.Pointer(unsafe.SliceData(sPix))
			dBasePtr := unsafe.Pointer(unsafe.SliceData(dPix))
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
				r0Ptr := unsafe.Add(sBasePtr, srcBase+y0*srcStride)
				dPtr := unsafe.Add(dBasePtr, dstBase+y*dstStride)
				if wy == 0 {
					for x := 0; x < fastStart; x++ {
						t := taps[x]
						*(*uint32)(unsafe.Add(dPtr, uintptr(x*4))) = *(*uint32)(unsafe.Add(r0Ptr, uintptr(t.off0)))
					}
					for x := fastStart; x < fastEnd; x++ {
						t := taps[x]
						wx := t.wx
						iwx := 256 - wx
						q0 := *(*uint64)(unsafe.Add(r0Ptr, uintptr(t.off0)))
						p00, p01 := uint32(q0), uint32(q0>>32)
						rb := ((p00&0x00ff00ff)*iwx + (p01&0x00ff00ff)*wx + 0x00800080) >> 8
						ga := (((p00>>8)&0x00ff00ff)*iwx + ((p01>>8)&0x00ff00ff)*wx + 0x00800080) >> 8
						*(*uint32)(unsafe.Add(dPtr, uintptr(x*4))) = (rb & 0x00ff00ff) | ((ga & 0x00ff00ff) << 8)
					}
					for x := fastEnd; x < dstW; x++ {
						t := taps[x]
						*(*uint32)(unsafe.Add(dPtr, uintptr(x*4))) = *(*uint32)(unsafe.Add(r0Ptr, uintptr(t.off0)))
					}
					continue
				}
				r1Ptr := unsafe.Add(sBasePtr, srcBase+y1*srcStride)
				iwy32 := 256 - wy
				iwy64 := uint64(iwy32)
				wy64 := uint64(wy)
				for x := 0; x < fastStart; x++ {
					t := taps[x]
					p00 := *(*uint32)(unsafe.Add(r0Ptr, uintptr(t.off0)))
					p10 := *(*uint32)(unsafe.Add(r1Ptr, uintptr(t.off0)))
					rb := ((p00&0x00ff00ff)*iwy32 + (p10&0x00ff00ff)*wy + 0x00800080) >> 8
					ga := (((p00>>8)&0x00ff00ff)*iwy32 + ((p10>>8)&0x00ff00ff)*wy + 0x00800080) >> 8
					*(*uint32)(unsafe.Add(dPtr, uintptr(x*4))) = (rb & 0x00ff00ff) | ((ga & 0x00ff00ff) << 8)
				}
				x := fastStart
				for ; x+1 < fastEnd; x += 2 {
					ta := taps[x]
					wxa := ta.wx
					iwxa := 256 - wxa
					q0a := *(*uint64)(unsafe.Add(r0Ptr, uintptr(ta.off0)))
					q1a := *(*uint64)(unsafe.Add(r1Ptr, uintptr(ta.off0)))
					p00a, p01a := uint32(q0a), uint32(q0a>>32)
					p10a, p11a := uint32(q1a), uint32(q1a>>32)
					rb0a := (p00a&0x00ff00ff)*iwxa + (p01a&0x00ff00ff)*wxa
					rb1a := (p10a&0x00ff00ff)*iwxa + (p11a&0x00ff00ff)*wxa
					rba := ((uint64(rb0a&0xffff)|uint64(rb0a&0xffff0000)<<16)*iwy64 + (uint64(rb1a&0xffff)|uint64(rb1a&0xffff0000)<<16)*wy64 + 0x00008000_00008000) >> 16
					ga0a := ((p00a>>8)&0x00ff00ff)*iwxa + ((p01a>>8)&0x00ff00ff)*wxa
					ga1a := ((p10a>>8)&0x00ff00ff)*iwxa + ((p11a>>8)&0x00ff00ff)*wxa
					gaa := ((uint64(ga0a&0xffff)|uint64(ga0a&0xffff0000)<<16)*iwy64 + (uint64(ga1a&0xffff)|uint64(ga1a&0xffff0000)<<16)*wy64 + 0x00008000_00008000) >> 16
					pxa := uint32(rba&0xff) | uint32((gaa&0xff)<<8) | uint32((rba>>16)&0x00ff0000) | uint32((gaa>>8)&0xff000000)

					tb := taps[x+1]
					wxb := tb.wx
					iwxb := 256 - wxb
					q0b := *(*uint64)(unsafe.Add(r0Ptr, uintptr(tb.off0)))
					q1b := *(*uint64)(unsafe.Add(r1Ptr, uintptr(tb.off0)))
					p00b, p01b := uint32(q0b), uint32(q0b>>32)
					p10b, p11b := uint32(q1b), uint32(q1b>>32)
					rb0b := (p00b&0x00ff00ff)*iwxb + (p01b&0x00ff00ff)*wxb
					rb1b := (p10b&0x00ff00ff)*iwxb + (p11b&0x00ff00ff)*wxb
					rbb := ((uint64(rb0b&0xffff)|uint64(rb0b&0xffff0000)<<16)*iwy64 + (uint64(rb1b&0xffff)|uint64(rb1b&0xffff0000)<<16)*wy64 + 0x00008000_00008000) >> 16
					ga0b := ((p00b>>8)&0x00ff00ff)*iwxb + ((p01b>>8)&0x00ff00ff)*wxb
					ga1b := ((p10b>>8)&0x00ff00ff)*iwxb + ((p11b>>8)&0x00ff00ff)*wxb
					gab := ((uint64(ga0b&0xffff)|uint64(ga0b&0xffff0000)<<16)*iwy64 + (uint64(ga1b&0xffff)|uint64(ga1b&0xffff0000)<<16)*wy64 + 0x00008000_00008000) >> 16
					pxb := uint32(rbb&0xff) | uint32((gab&0xff)<<8) | uint32((rbb>>16)&0x00ff0000) | uint32((gab>>8)&0xff000000)

					*(*uint64)(unsafe.Add(dPtr, uintptr(x*4))) = uint64(pxa) | (uint64(pxb) << 32)
				}
				if x < fastEnd {
					t := taps[x]
					wx := t.wx
					iwx := 256 - wx
					q0 := *(*uint64)(unsafe.Add(r0Ptr, uintptr(t.off0)))
					q1 := *(*uint64)(unsafe.Add(r1Ptr, uintptr(t.off0)))
					p00, p01 := uint32(q0), uint32(q0>>32)
					p10, p11 := uint32(q1), uint32(q1>>32)
					rb0 := (p00&0x00ff00ff)*iwx + (p01&0x00ff00ff)*wx
					rb1 := (p10&0x00ff00ff)*iwx + (p11&0x00ff00ff)*wx
					rb := ((uint64(rb0&0xffff)|uint64(rb0&0xffff0000)<<16)*iwy64 + (uint64(rb1&0xffff)|uint64(rb1&0xffff0000)<<16)*wy64 + 0x00008000_00008000) >> 16
					ga0 := ((p00>>8)&0x00ff00ff)*iwx + ((p01>>8)&0x00ff00ff)*wx
					ga1 := ((p10>>8)&0x00ff00ff)*iwx + ((p11>>8)&0x00ff00ff)*wx
					ga := ((uint64(ga0&0xffff)|uint64(ga0&0xffff0000)<<16)*iwy64 + (uint64(ga1&0xffff)|uint64(ga1&0xffff0000)<<16)*wy64 + 0x00008000_00008000) >> 16
					px := uint32(rb&0xff) | uint32((ga&0xff)<<8) | uint32((rb>>16)&0x00ff0000) | uint32((ga>>8)&0xff000000)
					*(*uint32)(unsafe.Add(dPtr, uintptr(x*4))) = px
				}
				for x := fastEnd; x < dstW; x++ {
					t := taps[x]
					p00 := *(*uint32)(unsafe.Add(r0Ptr, uintptr(t.off0)))
					p10 := *(*uint32)(unsafe.Add(r1Ptr, uintptr(t.off0)))
					rb := ((p00&0x00ff00ff)*iwy32 + (p10&0x00ff00ff)*wy + 0x00800080) >> 8
					ga := (((p00>>8)&0x00ff00ff)*iwy32 + ((p10>>8)&0x00ff00ff)*wy + 0x00800080) >> 8
					*(*uint32)(unsafe.Add(dPtr, uintptr(x*4))) = (rb & 0x00ff00ff) | ((ga & 0x00ff00ff) << 8)
				}
			}
			return
		}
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
				t := taps[x]
				o0 := int(t.off0)
				o1 := int(t.off1)
				wx := uint64(t.wx)
				iwx := 256 - wx
				dx := x * 4

				p00 := uint64(binary.LittleEndian.Uint32(sRow0[o0:]))
				p01 := uint64(binary.LittleEndian.Uint32(sRow0[o1:]))
				p10 := uint64(binary.LittleEndian.Uint32(sRow1[o0:]))
				p11 := uint64(binary.LittleEndian.Uint32(sRow1[o1:]))

				rb0 := ((p00&0xff)|((p00&0x00ff0000)<<16))*iwx + ((p01&0xff)|((p01&0x00ff0000)<<16))*wx
				rb1 := ((p10&0xff)|((p10&0x00ff0000)<<16))*iwx + ((p11&0xff)|((p11&0x00ff0000)<<16))*wx
				rb := (rb0*iwy64 + rb1*wy64 + 0x00008000_00008000) >> 16

				ga0 := (((p00>>8)&0xff)|((p00&0xff000000)<<8))*iwx + (((p01>>8)&0xff)|((p01&0xff000000)<<8))*wx
				ga1 := (((p10>>8)&0xff)|((p10&0xff000000)<<8))*iwx + (((p11>>8)&0xff)|((p11&0xff000000)<<8))*wx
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
	cols, rows := (w+tileSize-1)/tileSize, (h+tileSize-1)/tileSize
	keyThreshold := keyShare * float64(cols*rows)
	contiguous := prev.Stride == cur.Stride && prev.Stride == w*4 && b.Min == (image.Point{})
	stride := cur.Stride

	// Fast parallel band+tile pass for contiguous frames up to 4096x4096 (64x64 tiles).
	// Probe band 0 first: when band 0 is heavily dirty (typical of scrolling/keyframes), stay
	// sequential so keyframe early-exit pays zero goroutine-launch overhead; otherwise fan out
	// remaining bands across workers so each dirty band's tile bitmask is resolved while hot in cache.
	if contiguous && len(cur.Pix) >= 2<<20 && rows >= 4 && rows <= 64 && cols <= 64 {
		pPix, cPix := prev.Pix, cur.Pix
		var bandMasks [64]uint64
		keyLimit := int32(math.Floor(keyThreshold))

		scanOneBand := func(ty int) (uint64, int) {
			y0 := ty * tileSize
			y1 := min(y0+tileSize, h)
			if bytes.Equal(pPix[y0*stride:y1*stride], cPix[y0*stride:y1*stride]) {
				return 0, 0
			}
			var mask uint64
			bandChanged := 0
			rowBase := y0 * stride
			for y := y0; y < y1; y++ {
				if !bytes.Equal(pPix[rowBase:rowBase+stride], cPix[rowBase:rowBase+stride]) {
					for tx := 0; tx < cols; tx++ {
						bit := uint64(1) << uint(tx)
						if mask&bit != 0 {
							continue
						}
						x0 := tx * tileSize
						x1 := min(x0+tileSize, w)
						off := x0 * 4
						rowBytes := (x1 - x0) * 4
						if !bytes.Equal(pPix[rowBase+off:rowBase+off+rowBytes], cPix[rowBase+off:rowBase+off+rowBytes]) {
							mask |= bit
							bandChanged++
						}
					}
					if bandChanged == cols {
						break
					}
				}
				rowBase += stride
			}
			return mask, bandChanged
		}

		mask0, changed0 := scanOneBand(0)
		bandMasks[0] = mask0
		if int32(changed0) > keyLimit {
			return []image.Rectangle{b}, true
		}

		var total int32
		if changed0 >= cols/2 {
			// Heavily dirty top band: scan remaining bands sequentially for fastest keyframe early-abort.
			total = int32(changed0)
			for ty := 1; ty < rows; ty++ {
				m, c := scanOneBand(ty)
				bandMasks[ty] = m
				total += int32(c)
				if total > keyLimit {
					return []image.Rectangle{b}, true
				}
			}
		} else {
			var totalChanged atomic.Int32
			if changed0 > 0 {
				totalChanged.Store(int32(changed0))
			}
			var keyAbort atomic.Bool
			workers := min(runtime.GOMAXPROCS(0), 6, rows-1)
			rem := rows - 1
			scanBandRange := func(start, end int) {
				for ty := start; ty < end; ty++ {
					if keyAbort.Load() {
						return
					}
					m, c := scanOneBand(ty)
					if c == 0 {
						continue
					}
					bandMasks[ty] = m
					if totalChanged.Add(int32(c)) > keyLimit {
						keyAbort.Store(true)
						return
					}
				}
			}
			var wg sync.WaitGroup
			wg.Add(workers - 1)
			for wk := 1; wk < workers; wk++ {
				s := 1 + wk*rem/workers
				e := 1 + (wk+1)*rem/workers
				go func(start, end int) {
					defer wg.Done()
					scanBandRange(start, end)
				}(s, e)
			}
			scanBandRange(1, 1+rem/workers)
			wg.Wait()
			if keyAbort.Load() {
				return []image.Rectangle{b}, true
			}
			total = totalChanged.Load()
		}

		if total == 0 {
			return nil, false
		}
		for ty := range rows {
			mask := bandMasks[ty]
			if mask == 0 {
				continue
			}
			y0 := ty * tileSize
			y1 := min(y0+tileSize, h)
			runStart := -1
			for tx := 0; tx <= cols; tx++ {
				if tx < cols && (mask&(uint64(1)<<uint(tx))) != 0 {
					if runStart < 0 {
						runStart = tx
					}
					continue
				}
				if runStart >= 0 {
					rects = append(rects, image.Rect(runStart*tileSize, y0, min(tx*tileSize, w), y1))
					runStart = -1
				}
			}
		}
		if len(rects) <= 1 {
			return rects, false
		}
		return mergeColumns(rects), false
	}

	changed := 0
	var tileMaskBuf [64]bool
	var tileMask []bool
	if cols <= len(tileMaskBuf) {
		tileMask = tileMaskBuf[:cols]
	} else {
		tileMask = make([]bool, cols)
	}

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

		// Row-major single pass across the dirty band: cache-friendly sequential memory access.
		clear(tileMask)
		bandChanged := 0
		pPix, cPix := prev.Pix, cur.Pix
		pStride, cStride := prev.Stride, cur.Stride
		pRowBase := prev.PixOffset(b.Min.X, b.Min.Y+y0)
		cRowBase := cur.PixOffset(b.Min.X, b.Min.Y+y0)
		for y := y0; y < y1; y++ {
			if contiguous && bytes.Equal(pPix[pRowBase:pRowBase+stride], cPix[cRowBase:cRowBase+stride]) {
				pRowBase += pStride
				cRowBase += cStride
				continue
			}
			for tx := 0; tx < cols; tx++ {
				if tileMask[tx] {
					continue
				}
				x0 := tx * tileSize
				x1 := min(x0+tileSize, w)
				off := x0 * 4
				rowBytes := (x1 - x0) * 4
				if !bytes.Equal(pPix[pRowBase+off:pRowBase+off+rowBytes], cPix[cRowBase+off:cRowBase+off+rowBytes]) {
					tileMask[tx] = true
					bandChanged++
					if float64(changed+bandChanged) > keyThreshold {
						return []image.Rectangle{b}, true
					}
				}
			}
			if bandChanged == cols {
				break
			}
			pRowBase += pStride
			cRowBase += cStride
		}
		changed += bandChanged
		runStart := -1
		for tx := 0; tx <= cols; tx++ {
			if tx < cols && tileMask[tx] {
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
		var sub image.RGBA
		for i, r := range rects {
			ir := r.Intersect(frame.Rect)
			if ir.Empty() {
				sub = image.RGBA{}
			} else {
				sub = image.RGBA{Pix: frame.Pix[frame.PixOffset(ir.Min.X, ir.Min.Y):], Stride: frame.Stride, Rect: ir}
			}
			if err := jpeg.Encode(fw, &sub, opts); err != nil {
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
		var sub image.RGBA
		for {
			idx := int(nextIdx.Add(1) - 1)
			if idx >= n {
				return
			}
			buf.Reset()
			ir := rects[idx].Intersect(frame.Rect)
			if ir.Empty() {
				sub = image.RGBA{}
			} else {
				sub = image.RGBA{Pix: frame.Pix[frame.PixOffset(ir.Min.X, ir.Min.Y):], Stride: frame.Stride, Rect: ir}
			}
			if err := jpeg.Encode(fw, &sub, opts); err != nil {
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

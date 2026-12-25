//go:build !js

package canvas

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"
)

func fillWhite(pix []byte) {
	if len(pix) == 0 {
		return
	}
	const ff8 = ^uint64(0)
	// Seed first 64 bytes then double with copy (memmove), which uses SIMD/NEON on modern CPUs.
	n := len(pix)
	seed := min(n, 64)
	i := 0
	for ; i+8 <= seed; i += 8 {
		binary.LittleEndian.PutUint64(pix[i:], ff8)
	}
	for ; i < seed; i++ {
		pix[i] = 0xff
	}
	for bp := seed; bp < n; bp *= 2 {
		copy(pix[bp:], pix[:bp])
	}
}

type renderLine struct {
	layer  int
	col    color.RGBA
	r      float64
	rOut   float64
	rIn    float64
	rOutSq float64
	rInSq  float64
	maxCov float64
	u32    uint32
	u64    uint64
	yMin   int
	yMax   int
	points []Point
}

// Image is the picture as a worker looks at it, without pointers.
func (b *Board) Image() *image.RGBA {
	b.mu.Lock()
	totalPts := 0
	for _, l := range b.lines {
		totalPts += len(l.points)
	}
	lines := make([]renderLine, 0, len(b.lines))
	allPts := make([]Point, totalPts)
	off := 0
	var layerCounts [MaxLayer + 1]int
	sortedByLayer := true
	prevLayer := -1
	for _, l := range b.lines {
		n := len(l.points)
		if n == 0 {
			continue
		}
		end := off + n
		pts := allPts[off:end:end]
		copy(pts, l.points)
		off = end
		r := l.Width / 2
		rOut := r + 0.5
		rIn := max(0.0, r-0.5)
		col := hex(l.Color)
		u32 := uint32(col.R) | uint32(col.G)<<8 | uint32(col.B)<<16 | 255<<24
		loY, hiY := pts[0][1], pts[0][1]
		for _, p := range pts[1:] {
			if p[1] < loY {
				loY = p[1]
			}
			if p[1] > hiY {
				hiY = p[1]
			}
		}
		layer := min(max(l.Layer, 0), MaxLayer)
		layerCounts[layer]++
		if layer < prevLayer {
			sortedByLayer = false
		}
		prevLayer = layer
		lines = append(lines, renderLine{
			layer:  layer,
			col:    col,
			r:      r,
			rOut:   rOut,
			rIn:    rIn,
			rOutSq: rOut * rOut,
			rInSq:  rIn * rIn,
			maxCov: min(1.0, 2*r),
			u32:    u32,
			u64:    uint64(u32) | uint64(u32)<<32,
			yMin:   int(math.Floor(loY - rOut)),
			yMax:   int(math.Ceil(hiY + rOut)),
			points: pts,
		})
	}
	width, height := b.width, b.height
	b.mu.Unlock()

	// Stable O(N) counting sort across the small fixed layer domain 0..MaxLayer.
	if !sortedByLayer && len(lines) > 1 {
		var offsets [MaxLayer + 1]int
		acc := 0
		for i := range layerCounts {
			offsets[i] = acc
			acc += layerCounts[i]
		}
		var stackOrdered [64]renderLine
		var ordered []renderLine
		if len(lines) <= len(stackOrdered) {
			ordered = stackOrdered[:len(lines)]
		} else {
			ordered = make([]renderLine, len(lines))
		}
		for i := range lines {
			l := lines[i]
			pos := offsets[l.layer]
			ordered[pos] = l
			offsets[l.layer] = pos + 1
		}
		copy(lines, ordered)
	}

	img := image.NewRGBA(image.Rect(0, 0, width, height))

	workers := min(runtime.GOMAXPROCS(0), 8, height/64)
	if len(lines) < 8 || workers < 2 {
		fillWhite(img.Pix)
		for i := range lines {
			l := &lines[i]
			from := l.points[0]
			for _, to := range l.points[min(1, len(l.points)-1):] {
				drawOpaqueCapsuleSegment(img, l, from, to, 0, height)
				from = to
			}
		}
		return img
	}

	stride := img.Stride
	bandH := (height + workers - 1) / workers
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		y0 := w * bandH
		if y0 >= height {
			break
		}
		y1 := min(y0+bandH, height)
		fy0, fy1 := float64(y0), float64(y1)
		wg.Add(1)
		go func(y0, y1 int, fy0, fy1 float64) {
			defer wg.Done()
			fillWhite(img.Pix[y0*stride : y1*stride])
			for i := range lines {
				l := &lines[i]
				if l.yMax <= y0 || l.yMin >= y1 {
					continue
				}
				rOut := l.rOut
				from := l.points[0]
				for _, to := range l.points[min(1, len(l.points)-1):] {
					if max(from[1], to[1])+rOut > fy0 && min(from[1], to[1])-rOut < fy1 {
						drawOpaqueCapsuleSegment(img, l, from, to, y0, y1)
					}
					from = to
				}
			}
		}(y0, y1, fy0, fy1)
	}
	wg.Wait()
	return img
}

// drawOpaqueCapsuleSegment rasterizes one segment of an opaque (col.A == 255) line onto an
// opaque RGBA canvas (img.Pix alpha is 255), reusing precomputed line metrics.
func drawOpaqueCapsuleSegment(img *image.RGBA, l *renderLine, a, b Point, clipYMin, clipYMax int) {
	if l.r <= 0 {
		return
	}
	rOut, rIn := l.rOut, l.rIn
	rOutSq, rInSq, maxCov := l.rOutSq, l.rInSq, l.maxCov
	width, height := img.Rect.Max.X, img.Rect.Max.Y

	yMin := max(clipYMin, int(math.Floor(min(a[1], b[1])-rOut)))
	yMax := min(clipYMax, int(math.Ceil(max(a[1], b[1])+rOut)))
	if yMin >= yMax {
		return
	}
	xBoundMin := max(0, int(math.Floor(min(a[0], b[0])-rOut)))
	xBoundMax := min(width, int(math.Ceil(max(a[0], b[0])+rOut)))
	if xBoundMin >= xBoundMax {
		return
	}

	ax, ay := a[0], a[1]
	bx, by := b[0], b[1]
	dx, dy := bx-ax, by-ay
	lenSq := dx*dx + dy*dy
	var invLenSq float64
	var hasSides bool
	var a1x, a1y, a1yLo, a1yHi float64
	var a2x, a2y, a2yLo, a2yHi float64
	var ia1x, ia1y, ia1yLo, ia1yHi float64
	var ia2x, ia2y, ia2yLo, ia2yHi float64
	var slopeX float64
	if lenSq > 0 {
		invLenSq = 1.0 / lenSq
		if dy != 0 {
			hasSides = true
			invLen := 1.0 / math.Sqrt(lenSq)
			ux := -dy * invLen
			uy := dx * invLen
			nx, ny := ux*rOut, uy*rOut
			a1x, a1y = ax+nx, ay+ny
			b1y := by + ny
			a1yLo, a1yHi = min(a1y, b1y), max(a1y, b1y)
			a2x, a2y = ax-nx, ay-ny
			b2y := by - ny
			a2yLo, a2yHi = min(a2y, b2y), max(a2y, b2y)
			if rIn > 0 {
				inx, iny := ux*rIn, uy*rIn
				ia1x, ia1y = ax+inx, ay+iny
				ib1y := by + iny
				ia1yLo, ia1yHi = min(ia1y, ib1y), max(ia1y, ib1y)
				ia2x, ia2y = ax-inx, ay-iny
				ib2y := by - iny
				ia2yLo, ia2yHi = min(ia2y, ib2y), max(ia2y, ib2y)
			}
			slopeX = dx / dy
		}
	}

	pix := img.Pix
	stride := img.Stride
	col := l.col
	sr, sg, sb := uint32(col.R), uint32(col.G), uint32(col.B)
	u32, u64 := l.u32, l.u64
	hasInner := rIn > 0
	_ = height

	blendRange := func(rowOff int, vy, dyaSq, dyb, dybSq, vydy float64, x0, x1 int) {
		if x0 >= x1 {
			return
		}
		_ = pix[rowOff+(x1-x0)*4-1]
		for x := x0; x < x1; x++ {
			vx := float64(x) + 0.5 - ax
			var d2 float64
			if lenSq > 0 {
				t := (vx*dx + vydy) * invLenSq
				if t < 0 {
					d2 = vx*vx + dyaSq
				} else if t > 1 {
					ex := vx - dx
					d2 = ex*ex + dybSq
				} else {
					ex, ey := vx-t*dx, vy-t*dy
					d2 = ex*ex + ey*ey
				}
			} else {
				d2 = vx*vx + dyaSq
			}

			if d2 <= rInSq {
				pix[rowOff] = col.R
				pix[rowOff+1] = col.G
				pix[rowOff+2] = col.B
				pix[rowOff+3] = 255
			} else if d2 < rOutSq {
				cov := rOut - math.Sqrt(d2)
				if cov > maxCov {
					cov = maxCov
				}
				if cov > 0 {
					alpha := uint32(cov*255.0 + 0.5)
					if alpha >= 255 {
						pix[rowOff] = col.R
						pix[rowOff+1] = col.G
						pix[rowOff+2] = col.B
						pix[rowOff+3] = 255
					} else if alpha > 0 {
						inv := 255 - alpha
						pix[rowOff] = uint8((sr*alpha + uint32(pix[rowOff])*inv + 127) / 255)
						pix[rowOff+1] = uint8((sg*alpha + uint32(pix[rowOff+1])*inv + 127) / 255)
						pix[rowOff+2] = uint8((sb*alpha + uint32(pix[rowOff+2])*inv + 127) / 255)
						pix[rowOff+3] = 255
					}
				}
			}
			rowOff += 4
		}
	}

	for y := yMin; y < yMax; y++ {
		py := float64(y) + 0.5
		vy := py - ay
		dyaSq := vy * vy

		xLo := math.Inf(1)
		xHi := math.Inf(-1)

		if dyaSq <= rOutSq {
			half := math.Sqrt(rOutSq - dyaSq)
			xLo = min(xLo, ax-half)
			xHi = max(xHi, ax+half)
		}
		var dyb, dybSq float64
		if lenSq > 0 {
			dyb = py - by
			dybSq = dyb * dyb
			if dybSq <= rOutSq {
				half := math.Sqrt(rOutSq - dybSq)
				xLo = min(xLo, bx-half)
				xHi = max(xHi, bx+half)
			}
			if hasSides {
				if py >= a1yLo && py <= a1yHi {
					x := a1x + (py-a1y)*slopeX
					xLo = min(xLo, x)
					xHi = max(xHi, x)
				}
				if py >= a2yLo && py <= a2yHi {
					x := a2x + (py-a2y)*slopeX
					xLo = min(xLo, x)
					xHi = max(xHi, x)
				}
			}
		}
		if xLo > xHi {
			continue
		}

		xStart := max(xBoundMin, int(math.Floor(xLo)))
		xEnd := min(xBoundMax, int(math.Ceil(xHi)))
		if xStart >= xEnd {
			continue
		}

		baseOff := y * stride
		vydy := vy * dy

		if hasInner {
			inLo := math.Inf(1)
			inHi := math.Inf(-1)
			if dyaSq <= rInSq {
				half := math.Sqrt(rInSq - dyaSq)
				inLo = min(inLo, ax-half)
				inHi = max(inHi, ax+half)
			}
			if lenSq > 0 {
				if dybSq <= rInSq {
					half := math.Sqrt(rInSq - dybSq)
					inLo = min(inLo, bx-half)
					inHi = max(inHi, bx+half)
				}
				if hasSides {
					if py >= ia1yLo && py <= ia1yHi {
						x := ia1x + (py-ia1y)*slopeX
						inLo = min(inLo, x)
						inHi = max(inHi, x)
					}
					if py >= ia2yLo && py <= ia2yHi {
						x := ia2x + (py-ia2y)*slopeX
						inLo = min(inLo, x)
						inHi = max(inHi, x)
					}
				}
			}
			if inLo <= inHi {
				xInStart := max(xStart, int(math.Ceil(inLo-0.5+1e-6)))
				xInEnd := min(xEnd, int(math.Floor(inHi-0.5-1e-6))+1)
				if xInStart < xInEnd {
					if xStart < xInStart {
						blendRange(baseOff+xStart*4, vy, dyaSq, dyb, dybSq, vydy, xStart, xInStart)
					}
					inOff := baseOff + xInStart*4
					fillOpaqueSpanRGBA(pix[inOff:inOff+(xInEnd-xInStart)*4], u32, u64)
					if xInEnd < xEnd {
						blendRange(baseOff+xInEnd*4, vy, dyaSq, dyb, dybSq, vydy, xInEnd, xEnd)
					}
					continue
				}
			}
		}

		blendRange(baseOff+xStart*4, vy, dyaSq, dyb, dybSq, vydy, xStart, xEnd)
	}
}

func hexNibble(c byte) uint8 {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	default:
		return 0
	}
}

func hex(s string) color.RGBA {
	if len(s) < 7 {
		return color.RGBA{0, 0, 0, 255}
	}
	return color.RGBA{
		hexNibble(s[1])<<4 | hexNibble(s[2]),
		hexNibble(s[3])<<4 | hexNibble(s[4]),
		hexNibble(s[5])<<4 | hexNibble(s[6]),
		255,
	}
}

// capsule fills a line from a to b with round ends of radius r, clipped to img.
func capsule(img *image.RGBA, src image.Image, a, b Point, r float64) {
	c := color.RGBAModel.Convert(src.At(0, 0)).(color.RGBA)
	drawCapsuleRGBA(img, c, a, b, r)
}

// drawCapsuleRGBA rasterizes an antialiased capsule (segment a..b with round caps of radius r)
// directly into img, visiting only the tight horizontal x-span of each scanline.
func drawCapsuleRGBA(img *image.RGBA, col color.RGBA, a, b Point, r float64) {
	bounds := img.Bounds()
	if bounds.Empty() {
		return
	}
	drawCapsuleRGBAClip(img, col, a, b, r, bounds.Min.Y, bounds.Max.Y)
}

func fillOpaqueSpanRGBA(span []byte, u32 uint32, u64 uint64) {
	i := 0
	n := len(span)
	for ; i+8 <= n; i += 8 {
		binary.LittleEndian.PutUint64(span[i:], u64)
	}
	if i+4 <= n {
		binary.LittleEndian.PutUint32(span[i:], u32)
	}
}

func drawCapsuleRGBAClip(img *image.RGBA, col color.RGBA, a, b Point, r float64, clipYMin, clipYMax int) {
	if r <= 0 || col.A == 0 {
		return
	}
	bounds := img.Bounds()
	if bounds.Empty() {
		return
	}
	rOut := r + 0.5
	rIn := max(0.0, r-0.5)
	rOutSq := rOut * rOut
	rInSq := rIn * rIn
	maxCov := min(1.0, 2*r)

	yMin := max(max(bounds.Min.Y, clipYMin), int(math.Floor(min(a[1], b[1])-rOut)))
	yMax := min(min(bounds.Max.Y, clipYMax), int(math.Ceil(max(a[1], b[1])+rOut)))
	if yMin >= yMax {
		return
	}
	xBoundMin := max(bounds.Min.X, int(math.Floor(min(a[0], b[0])-rOut)))
	xBoundMax := min(bounds.Max.X, int(math.Ceil(max(a[0], b[0])+rOut)))
	if xBoundMin >= xBoundMax {
		return
	}

	ax, ay := a[0], a[1]
	bx, by := b[0], b[1]
	dx, dy := bx-ax, by-ay
	lenSq := dx*dx + dy*dy
	var invLenSq float64
	// Tangent endpoints of the capsule's two parallel side edges (expanded by rOut and rIn).
	var hasSides bool
	var a1x, a1y, b1y float64
	var a2x, a2y, b2y float64
	var ia1x, ia1y, ib1y float64
	var ia2x, ia2y, ib2y float64
	var slopeX float64 // dx / dy
	if lenSq > 0 {
		invLenSq = 1.0 / lenSq
		if dy != 0 {
			hasSides = true
			invLen := 1.0 / math.Sqrt(lenSq)
			ux := -dy * invLen
			uy := dx * invLen
			nx, ny := ux*rOut, uy*rOut
			a1x, a1y, b1y = ax+nx, ay+ny, by+ny
			a2x, a2y, b2y = ax-nx, ay-ny, by-ny
			if rIn > 0 {
				inx, iny := ux*rIn, uy*rIn
				ia1x, ia1y, ib1y = ax+inx, ay+iny, by+iny
				ia2x, ia2y, ib2y = ax-inx, ay-iny, by-iny
			}
			slopeX = dx / dy
		}
	}

	pix := img.Pix
	stride := img.Stride
	sr, sg, sb, sa := uint32(col.R), uint32(col.G), uint32(col.B), uint32(col.A)
	u32 := sr | sg<<8 | sb<<16 | 255<<24
	u64 := uint64(u32) | uint64(u32)<<32
	hasInner := rIn > 0
	saF := float64(sa)

	blendRange := func(rowOff int, vy float64, x0, x1 int) {
		for x := x0; x < x1; x++ {
			vx := float64(x) + 0.5 - ax
			var d2 float64
			if lenSq > 0 {
				t := (vx*dx + vy*dy) * invLenSq
				if t < 0 {
					d2 = vx*vx + vy*vy
				} else if t > 1 {
					ex, ey := vx-dx, vy-dy
					d2 = ex*ex + ey*ey
				} else {
					ex, ey := vx-t*dx, vy-t*dy
					d2 = ex*ex + ey*ey
				}
			} else {
				d2 = vx*vx + vy*vy
			}

			if d2 <= rInSq {
				if sa == 255 {
					pix[rowOff] = col.R
					pix[rowOff+1] = col.G
					pix[rowOff+2] = col.B
					pix[rowOff+3] = 255
				} else {
					inv := 255 - sa
					pix[rowOff] = uint8((sr*sa + uint32(pix[rowOff])*inv + 127) / 255)
					pix[rowOff+1] = uint8((sg*sa + uint32(pix[rowOff+1])*inv + 127) / 255)
					pix[rowOff+2] = uint8((sb*sa + uint32(pix[rowOff+2])*inv + 127) / 255)
					pix[rowOff+3] = uint8(sa + (uint32(pix[rowOff+3])*inv+127)/255)
				}
			} else if d2 < rOutSq {
				cov := rOut - math.Sqrt(d2)
				if cov > maxCov {
					cov = maxCov
				}
				if cov > 0 {
					alpha := uint32(cov*saF + 0.5)
					if alpha >= 255 {
						pix[rowOff] = col.R
						pix[rowOff+1] = col.G
						pix[rowOff+2] = col.B
						pix[rowOff+3] = 255
					} else if alpha > 0 {
						inv := 255 - alpha
						pix[rowOff] = uint8((sr*alpha + uint32(pix[rowOff])*inv + 127) / 255)
						pix[rowOff+1] = uint8((sg*alpha + uint32(pix[rowOff+1])*inv + 127) / 255)
						pix[rowOff+2] = uint8((sb*alpha + uint32(pix[rowOff+2])*inv + 127) / 255)
						pix[rowOff+3] = uint8(alpha + (uint32(pix[rowOff+3])*inv+127)/255)
					}
				}
			}
			rowOff += 4
		}
	}

	for y := yMin; y < yMax; y++ {
		py := float64(y) + 0.5
		vy := py - ay
		dyaSq := vy * vy

		// Compute exact horizontal span [xLo, xHi] of the expanded capsule at scanline py.
		xLo := math.Inf(1)
		xHi := math.Inf(-1)

		if dyaSq <= rOutSq {
			half := math.Sqrt(rOutSq - dyaSq)
			xLo = min(xLo, ax-half)
			xHi = max(xHi, ax+half)
		}
		var dybSq float64
		if lenSq > 0 {
			dyb := py - by
			dybSq = dyb * dyb
			if dybSq <= rOutSq {
				half := math.Sqrt(rOutSq - dybSq)
				xLo = min(xLo, bx-half)
				xHi = max(xHi, bx+half)
			}
			if hasSides {
				if (py >= a1y && py <= b1y) || (py >= b1y && py <= a1y) {
					x := a1x + (py-a1y)*slopeX
					xLo = min(xLo, x)
					xHi = max(xHi, x)
				}
				if (py >= a2y && py <= b2y) || (py >= b2y && py <= a2y) {
					x := a2x + (py-a2y)*slopeX
					xLo = min(xLo, x)
					xHi = max(xHi, x)
				}
			}
		}
		if xLo > xHi {
			continue
		}

		xStart := max(xBoundMin, int(math.Floor(xLo)))
		xEnd := min(xBoundMax, int(math.Ceil(xHi)))
		if xStart >= xEnd {
			continue
		}

		baseOff := (y - bounds.Min.Y) * stride

		// Fast path: compute exact guaranteed-interior span [xInStart, xInEnd) where d2 <= rInSq.
		if hasInner && sa == 255 {
			inLo := math.Inf(1)
			inHi := math.Inf(-1)
			if dyaSq <= rInSq {
				half := math.Sqrt(rInSq - dyaSq)
				inLo = min(inLo, ax-half)
				inHi = max(inHi, ax+half)
			}
			if lenSq > 0 {
				if dybSq <= rInSq {
					half := math.Sqrt(rInSq - dybSq)
					inLo = min(inLo, bx-half)
					inHi = max(inHi, bx+half)
				}
				if hasSides {
					if (py >= ia1y && py <= ib1y) || (py >= ib1y && py <= ia1y) {
						x := ia1x + (py-ia1y)*slopeX
						inLo = min(inLo, x)
						inHi = max(inHi, x)
					}
					if (py >= ia2y && py <= ib2y) || (py >= ib2y && py <= ia2y) {
						x := ia2x + (py-ia2y)*slopeX
						inLo = min(inLo, x)
						inHi = max(inHi, x)
					}
				}
			}
			if inLo <= inHi {
				// Pixel center is x + 0.5; shrink by tiny epsilon so boundary pixels use exact AA check.
				xInStart := max(xStart, int(math.Ceil(inLo-0.5+1e-6)))
				xInEnd := min(xEnd, int(math.Floor(inHi-0.5-1e-6))+1)
				if xInStart < xInEnd {
					if xStart < xInStart {
						blendRange(baseOff+(xStart-bounds.Min.X)*4, vy, xStart, xInStart)
					}
					inOff := baseOff + (xInStart-bounds.Min.X)*4
					fillOpaqueSpanRGBA(pix[inOff:inOff+(xInEnd-xInStart)*4], u32, u64)
					if xInEnd < xEnd {
						blendRange(baseOff+(xInEnd-bounds.Min.X)*4, vy, xInEnd, xEnd)
					}
					continue
				}
			}
		}

		blendRange(baseOff+(xStart-bounds.Min.X)*4, vy, xStart, xEnd)
	}
}

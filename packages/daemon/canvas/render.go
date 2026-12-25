//go:build !js

package canvas

import (
	"image"
	"image/color"
	"math"
	"slices"
)

// Image is the picture as a worker looks at it, without pointers.
func (b *Board) Image() *image.RGBA {
	b.mu.Lock()
	totalPts := 0
	for _, l := range b.lines {
		totalPts += len(l.points)
	}
	lines := make([]line, len(b.lines))
	allPts := make([]Point, totalPts)
	off := 0
	for i, l := range b.lines {
		end := off + len(l.points)
		copy(allPts[off:end], l.points)
		lines[i] = line{Line: l.Line, points: allPts[off:end:end]}
		off = end
	}
	width, height := b.width, b.height
	b.mu.Unlock()
	slices.SortStableFunc(lines, func(a, b line) int { return a.Layer - b.Layer })
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	// Fast white background fill (RGBA 255,255,255,255 -> all 0xff bytes).
	if pix := img.Pix; len(pix) > 0 {
		pix[0] = 0xff
		for bp := 1; bp < len(pix); bp *= 2 {
			copy(pix[bp:], pix[:bp])
		}
	}
	for _, l := range lines {
		if len(l.points) == 0 {
			continue
		}
		col := hex(l.Color)
		r := l.Width / 2
		from := l.points[0]
		for _, to := range l.points[min(1, len(l.points)-1):] {
			drawCapsuleRGBA(img, col, from, to, r)
			from = to
		}
	}
	return img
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

	yMin := max(bounds.Min.Y, int(math.Floor(min(a[1], b[1])-rOut)))
	yMax := min(bounds.Max.Y, int(math.Ceil(max(a[1], b[1])+rOut)))
	if yMin >= yMax {
		return
	}
	xBoundMin := max(bounds.Min.X, int(math.Floor(min(a[0], b[0])-rOut)))
	xBoundMax := min(bounds.Max.X, int(math.Ceil(max(a[0], b[0])+rOut)))
	if xBoundMin >= xBoundMax {
		return
	}

	ax, ay := a[0], a[1]
	dx, dy := b[0]-ax, b[1]-ay
	lenSq := dx*dx + dy*dy
	var invLenSq float64
	// Tangent endpoints of the capsule's two parallel side edges (expanded by rOut).
	var hasSides bool
	var a1x, a1y, b1y float64
	var a2x, a2y, b2y float64
	var invSideDY float64
	if lenSq > 0 {
		invLenSq = 1.0 / lenSq
		if dy != 0 {
			hasSides = true
			invLen := 1.0 / math.Sqrt(lenSq)
			nx := -dy * invLen * rOut
			ny := dx * invLen * rOut
			a1x, a1y, b1y = ax+nx, ay+ny, b[1]+ny
			a2x, a2y, b2y = ax-nx, ay-ny, b[1]-ny
			invSideDY = 1.0 / dy
		}
	}

	pix := img.Pix
	stride := img.Stride
	sr, sg, sb, sa := uint32(col.R), uint32(col.G), uint32(col.B), uint32(col.A)

	for y := yMin; y < yMax; y++ {
		py := float64(y) + 0.5

		// Compute exact horizontal span [xLo, xHi] of the expanded capsule at scanline py.
		xLo := math.Inf(1)
		xHi := math.Inf(-1)

		if dya := py - ay; dya*dya <= rOutSq {
			half := math.Sqrt(rOutSq - dya*dya)
			xLo = min(xLo, ax-half)
			xHi = max(xHi, ax+half)
		}
		if lenSq > 0 {
			if dyb := py - b[1]; dyb*dyb <= rOutSq {
				half := math.Sqrt(rOutSq - dyb*dyb)
				xLo = min(xLo, b[0]-half)
				xHi = max(xHi, b[0]+half)
			}
			if hasSides {
				if (py >= a1y && py <= b1y) || (py >= b1y && py <= a1y) {
					x := a1x + (py-a1y)*dx*invSideDY
					xLo = min(xLo, x)
					xHi = max(xHi, x)
				}
				if (py >= a2y && py <= b2y) || (py >= b2y && py <= a2y) {
					x := a2x + (py-a2y)*dx*invSideDY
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

		rowOff := (y-bounds.Min.Y)*stride + (xStart-bounds.Min.X)*4
		vy := py - ay
		for x := xStart; x < xEnd; x++ {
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
					a := uint32(cov*float64(sa) + 0.5)
					if a >= 255 {
						pix[rowOff] = col.R
						pix[rowOff+1] = col.G
						pix[rowOff+2] = col.B
						pix[rowOff+3] = 255
					} else if a > 0 {
						inv := 255 - a
						pix[rowOff] = uint8((sr*a + uint32(pix[rowOff])*inv + 127) / 255)
						pix[rowOff+1] = uint8((sg*a + uint32(pix[rowOff+1])*inv + 127) / 255)
						pix[rowOff+2] = uint8((sb*a + uint32(pix[rowOff+2])*inv + 127) / 255)
						pix[rowOff+3] = uint8(a + (uint32(pix[rowOff+3])*inv+127)/255)
					}
				}
			}
			rowOff += 4
		}
	}
}

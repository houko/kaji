package remotedesktop

import (
	"bytes"
	"image"
	"image/jpeg"

	"golang.org/x/image/draw"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// tileSize is the side of the squares compared between frames to find what changed.
const tileSize = 64

// keyShare is the share of changed tiles past which a frame is sent whole: one JPEG of the screen is smaller than many of most of it.
const keyShare = 0.6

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
	if dst.Bounds().Size() == src.Bounds().Size() {
		copy(dst.Pix, src.Pix)
		return
	}
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
}

// changedRects compares cur with prev, both frames of the same size, and returns the rectangles to send: runs of changed tiles along each row of tiles, or the whole frame when prev is nil or most tiles changed. key is whether it is the whole frame.
func changedRects(prev, cur *image.RGBA) (rects []image.Rectangle, key bool) {
	b := cur.Bounds()
	if prev == nil || prev.Bounds() != b {
		return []image.Rectangle{b}, true
	}
	cols, rows := (b.Dx()+tileSize-1)/tileSize, (b.Dy()+tileSize-1)/tileSize
	changed := 0
	for ty := range rows {
		runStart := -1
		for tx := 0; tx <= cols; tx++ {
			dirty := tx < cols && tileDiffers(prev, cur, tx, ty)
			if dirty {
				changed++
				if runStart < 0 {
					runStart = tx
				}
				continue
			}
			if runStart >= 0 {
				r := image.Rect(runStart*tileSize, ty*tileSize, tx*tileSize, (ty+1)*tileSize).Intersect(b)
				rects = append(rects, r)
				runStart = -1
			}
		}
	}
	if float64(changed) > keyShare*float64(cols*rows) {
		return []image.Rectangle{b}, true
	}
	return mergeColumns(rects), false
}

// mergeColumns joins a run with the one right below it when they span the same columns, so a changed block becomes one rectangle rather than one per row of tiles.
func mergeColumns(rects []image.Rectangle) []image.Rectangle {
	var out []image.Rectangle
	for _, r := range rects {
		merged := false
		for i := range out {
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

func tileDiffers(prev, cur *image.RGBA, tx, ty int) bool {
	b := cur.Bounds()
	x0, y0 := tx*tileSize, ty*tileSize
	x1, y1 := min(x0+tileSize, b.Dx()), min(y0+tileSize, b.Dy())
	for y := y0; y < y1; y++ {
		a := prev.Pix[prev.PixOffset(x0, y):prev.PixOffset(x1, y)]
		c := cur.Pix[cur.PixOffset(x0, y):cur.PixOffset(x1, y)]
		if !bytes.Equal(a, c) {
			return true
		}
	}
	return false
}

// encodeRects encodes each rectangle of frame as a JPEG at quality.
func encodeRects(frame *image.RGBA, rects []image.Rectangle, quality int) ([]protocol.RemoteDesktopRect, [][]byte, error) {
	out := make([]protocol.RemoteDesktopRect, 0, len(rects))
	jpegs := make([][]byte, 0, len(rects))
	var buf bytes.Buffer
	for _, r := range rects {
		buf.Reset()
		if err := jpeg.Encode(&buf, frame.SubImage(r), &jpeg.Options{Quality: quality}); err != nil {
			return nil, nil, err
		}
		jpegs = append(jpegs, bytes.Clone(buf.Bytes()))
		out = append(out, protocol.RemoteDesktopRect{X: r.Min.X, Y: r.Min.Y, W: r.Dx(), H: r.Dy()})
	}
	return out, jpegs, nil
}

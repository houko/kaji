//go:build !js

package providers

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/kovidgoyal/imaging"
	"github.com/kovidgoyal/imaging/exif"
	"github.com/kovidgoyal/imaging/prism/meta/autometa"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// pictureMaxSide is the longest side, in pixels, of a picture sent to a model. Models scale larger ones down themselves, and Anthropic refuses a request of many pictures when one is larger.
	pictureMaxSide = 2000
	// pictureMaxBytes is the most a picture sent to a model weighs: Anthropic takes 5 MB of base64 for one.
	pictureMaxBytes = 5 << 20 / 4 * 3
	// pictureMaxPixels bounds the memory a picture is decoded into. The cameras of phones stay below it.
	pictureMaxPixels = 120_000_000
	// pictureQuality is the JPEG quality of a picture written again.
	pictureQuality = 88
)

// picture is an attached picture as a model takes it.
type picture struct {
	MimeType string
	Data     []byte
	// Path is the attached file when it already is what the model takes, else empty.
	Path string
}

func (p picture) base64() string { return base64.StdEncoding.EncodeToString(p.Data) }

// openPicture reads an attached picture for a model, from its file below cwd or else from the bytes it carries. A model is shown the pixels as they are stored, so a photo that only its EXIF data turns upright is turned here, and one too large for a request is scaled down. ok is false for an attachment that is no picture a model takes, such as an SVG, or a HEIC photo on a computer that cannot read one, which an agent can still open by its path.
func openPicture(cwd string, a protocol.SessionAttachment) (p picture, ok bool) {
	if !isPicture(a) {
		return picture{}, false
	}
	if a.Path != "" {
		file := attachedFile(cwd, a.Path)
		if data, err := store.ReadFile(file); err == nil {
			p, err := readyPicture(data)
			if err == nil && p.Data == nil {
				p.Data, p.Path = data, file
			}
			return p, err == nil
		}
	}
	data, err := base64.StdEncoding.DecodeString(a.Data)
	if err != nil {
		return picture{}, false
	}
	if p, err = readyPicture(data); err == nil && p.Data == nil {
		p.Data = data
	}
	return p, err == nil
}

func isPicture(a protocol.SessionAttachment) bool {
	// Not every system knows the type of a HEIC file.
	return ((len(a.MimeType) >= 6 && strings.EqualFold(a.MimeType[:6], "image/")) || namesHEIF(a.Path)) && !protocol.IsContextAttachment(a)
}

// attachedFile is where the file of an attachment is. An uploaded one is named relative to the session's working directory.
func attachedFile(cwd, path string) string {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(cwd, path)
}

// fileURI is the file: address of an absolute path.
func fileURI(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// fitPictureSize computes the fitted (w, h) inside maxSide matching imaging.Fit rounding.
func fitPictureSize(srcW, srcH, maxSide int) (int, int) {
	if srcW <= maxSide && srcH <= maxSide {
		return srcW, srcH
	}
	srcAspect := float64(srcW) / float64(srcH)
	if srcAspect > 1.0 {
		return maxSide, max(1, int(float64(maxSide)/srcAspect))
	}
	return max(1, int(float64(maxSide)*srcAspect)), maxSide
}

// readyPicture gives the type of a picture, and its bytes only when it has to be written again.
func readyPicture(data []byte) (picture, error) {
	if isHEIF(data) {
		photo, err := heifJPEG(data)
		if err != nil {
			return picture{}, err
		}
		p, err := readyPicture(photo)
		if err == nil && p.Data == nil {
			p.Data = photo
		}
		return p, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return picture{}, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > pictureMaxPixels/cfg.Height {
		return picture{}, errors.New("the picture is too large to open")
	}
	orient := pictureOrientation(data)
	known := format == "png" || format == "jpeg" || format == "gif" || format == "webp"
	if known && len(data) <= pictureMaxBytes && max(cfg.Width, cfg.Height) <= pictureMaxSide && orient <= 1 {
		return picture{MimeType: "image/" + format}, nil
	}

	var img image.Image
	if format == "jpeg" || format == "png" || format == "gif" {
		img, _, err = image.Decode(bytes.NewReader(data))
		if err != nil {
			return picture{}, err
		}
		img = orientAndFitImage(img, orient, pictureMaxSide, format == "jpeg")
	} else {
		// Only the library's own decoders: it can also hand a file to ImageMagick.
		// imaging.Decode already applies EXIF auto-orientation.
		img, err = imaging.Decode(bytes.NewReader(data), imaging.Backends(imaging.GO_IMAGE))
		if err != nil {
			return picture{}, err
		}
		img = orientAndFitImage(img, 1, pictureMaxSide, false)
	}

	var out bytes.Buffer
	out.Grow(min(len(data), pictureMaxBytes/4))
	if format != "jpeg" {
		// Screenshots and drawings keep their sharp edges and see-through parts.
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&out, img); err != nil {
			return picture{}, err
		}
		if out.Len() <= pictureMaxBytes {
			return picture{MimeType: "image/png", Data: out.Bytes()}, nil
		}
		out.Reset()
		if err := png.Encode(&out, img); err != nil {
			return picture{}, err
		}
		if out.Len() <= pictureMaxBytes {
			return picture{MimeType: "image/png", Data: out.Bytes()}, nil
		}
		out.Reset()
	}
	jpegImg := img
	if nrgba, ok := img.(*image.NRGBA); ok {
		// Stdlib jpeg.Encode has a fast path for *image.RGBA (avoiding per-pixel NRGBA.At boxing).
		jpegImg = nrgbaAsRGBAForJPEG(nrgba)
	}
	if err := jpeg.Encode(&out, jpegImg, &jpeg.Options{Quality: pictureQuality}); err != nil {
		return picture{}, err
	}
	return picture{MimeType: "image/jpeg", Data: out.Bytes()}, nil
}

// nrgbaAsRGBAForJPEG returns an *image.RGBA view/copy suitable for stdlib jpeg.Encode's fast path.
func nrgbaAsRGBAForJPEG(src *image.NRGBA) *image.RGBA {
	// JPEG ignores alpha, and for opaque images NRGBA and RGBA bytes are identical.
	opaque := true
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	for y := 0; y < h && opaque; y++ {
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		for i := 3; i < len(row); i += 4 {
			if row[i] != 0xff {
				opaque = false
				break
			}
		}
	}
	if opaque {
		return &image.RGBA{Pix: src.Pix, Stride: src.Stride, Rect: src.Rect}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srow := src.Pix[y*src.Stride:]
		drow := dst.Pix[y*dst.Stride:]
		for x := 0; x < w; x++ {
			si := x * 4
			a := uint32(srow[si+3])
			drow[si] = uint8((uint32(srow[si])*a + 127) / 255)
			drow[si+1] = uint8((uint32(srow[si+1])*a + 127) / 255)
			drow[si+2] = uint8((uint32(srow[si+2])*a + 127) / 255)
			drow[si+3] = 255
		}
	}
	return dst
}

type sampleCoord struct {
	i0, i1 int32
	f1     uint32 // 0..256 weight for i1; weight for i0 is 256-f1
}

func buildSampleTable(srcLen, dstLen int, flip bool) []sampleCoord {
	tab := make([]sampleCoord, dstLen)
	if srcLen <= 1 || dstLen <= 0 {
		return tab
	}
	scale := float64(srcLen) / float64(dstLen)
	maxIdx := int32(srcLen - 1)
	for i := range dstLen {
		pos := (float64(i)+0.5)*scale - 0.5
		if flip {
			pos = float64(srcLen-1) - pos
		}
		if pos <= 0 {
			tab[i] = sampleCoord{i0: 0, i1: 0, f1: 0}
			continue
		}
		if pos >= float64(maxIdx) {
			tab[i] = sampleCoord{i0: maxIdx, i1: maxIdx, f1: 0}
			continue
		}
		i0 := int32(pos)
		f1 := uint32((pos-float64(i0))*256.0 + 0.5)
		if f1 > 256 {
			f1 = 256
		}
		tab[i] = sampleCoord{i0: i0, i1: i0 + 1, f1: f1}
	}
	return tab
}

func parallelRows(h int, fn func(y0, y1 int)) {
	workers := min(runtime.GOMAXPROCS(0), 8)
	if workers <= 1 || h < 64 {
		fn(0, h)
		return
	}
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := range workers {
		y0 := w * h / workers
		y1 := (w + 1) * h / workers
		go func() {
			defer wg.Done()
			fn(y0, y1)
		}()
	}
	wg.Wait()
}

// orientAndFitImage fuses EXIF orientation (1..8) and proportional downscaling into a single pass
// for common image types (*image.YCbCr, *image.NRGBA, *image.RGBA), avoiding multi-pass copies.
func orientAndFitImage(img image.Image, orient, maxSide int, preferRGBA bool) image.Image {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	swap := orient >= 5 && orient <= 8
	ow, oh := srcW, srcH
	if swap {
		ow, oh = srcH, srcW
	}
	dstW, dstH := fitPictureSize(ow, oh, maxSide)
	if orient <= 1 && dstW == srcW && dstH == srcH {
		return img
	}

	switch src := img.(type) {
	case *image.YCbCr:
		return orientAndResizeYCbCrToRGBA(src, orient, dstW, dstH)
	case *image.NRGBA:
		dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
		orientAndResize4Byte(src.Pix, src.Stride, srcW, srcH, dst.Pix, dst.Stride, dstW, dstH, orient)
		return dst
	case *image.RGBA:
		dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		orientAndResize4Byte(src.Pix, src.Stride, srcW, srcH, dst.Pix, dst.Stride, dstW, dstH, orient)
		return dst
	}

	// Fallback for paletted GIFs, grayscale, or other exotic image types.
	switch orient {
	case 2:
		img = imaging.FlipH(img)
	case 3:
		img = imaging.Rotate180(img)
	case 4:
		img = imaging.FlipV(img)
	case 5:
		img = imaging.Transpose(img)
	case 6:
		img = imaging.Rotate270(img)
	case 7:
		img = imaging.Transverse(img)
	case 8:
		img = imaging.Rotate90(img)
	}
	if dstW != ow || dstH != oh {
		img = imaging.Resize(img, dstW, dstH, imaging.Linear)
	}
	if preferRGBA {
		if nrgba, ok := img.(*image.NRGBA); ok {
			return nrgbaAsRGBAForJPEG(nrgba)
		}
	}
	return img
}

// orientAxes returns whether X/Y are swapped and whether source X / source Y run in reverse
// as destination (dx, dy) advances.
func orientAxes(orient int) (swap, flipSrcX, flipSrcY bool) {
	switch orient {
	case 2:
		return false, true, false
	case 3:
		return false, true, true
	case 4:
		return false, false, true
	case 5:
		return true, false, false
	case 6:
		return true, false, true
	case 7:
		return true, true, true
	case 8:
		return true, true, false
	default:
		return false, false, false
	}
}

// orientAndResize4Byte performs fused EXIF orientation + bilinear scaling on 4-byte-per-pixel images (RGBA/NRGBA).
func orientAndResize4Byte(srcPix []byte, srcStride, srcW, srcH int, dstPix []byte, dstStride, dstW, dstH, orient int) {
	swap, flipSrcX, flipSrcY := orientAxes(orient)
	if !swap {
		xTab := buildSampleTable(srcW, dstW, flipSrcX)
		yTab := buildSampleTable(srcH, dstH, flipSrcY)
		parallelRows(dstH, func(y0, y1 int) {
			for dy := y0; dy < y1; dy++ {
				yt := yTab[dy]
				fy1 := yt.f1
				fy0 := 256 - fy1
				row0 := srcPix[int(yt.i0)*srcStride:]
				row1 := srcPix[int(yt.i1)*srcStride:]
				drow := dstPix[dy*dstStride:]
				for dx := range dstW {
					xt := xTab[dx]
					fx1 := xt.f1
					fx0 := 256 - fx1
					w00 := fx0 * fy0
					w01 := fx1 * fy0
					w10 := fx0 * fy1
					w11 := fx1 * fy1
					sx0 := int(xt.i0) * 4
					sx1 := int(xt.i1) * 4
					di := dx * 4
					drow[di] = uint8((uint32(row0[sx0])*w00 + uint32(row0[sx1])*w01 + uint32(row1[sx0])*w10 + uint32(row1[sx1])*w11 + 32768) >> 16)
					drow[di+1] = uint8((uint32(row0[sx0+1])*w00 + uint32(row0[sx1+1])*w01 + uint32(row1[sx0+1])*w10 + uint32(row1[sx1+1])*w11 + 32768) >> 16)
					drow[di+2] = uint8((uint32(row0[sx0+2])*w00 + uint32(row0[sx1+2])*w01 + uint32(row1[sx0+2])*w10 + uint32(row1[sx1+2])*w11 + 32768) >> 16)
					drow[di+3] = uint8((uint32(row0[sx0+3])*w00 + uint32(row0[sx1+3])*w01 + uint32(row1[sx0+3])*w10 + uint32(row1[sx1+3])*w11 + 32768) >> 16)
				}
			}
		})
		return
	}
	// Swapped axes: destination dy maps to srcX; destination dx maps to srcY.
	rowTab := buildSampleTable(srcW, dstH, flipSrcX)
	colTab := buildSampleTable(srcH, dstW, flipSrcY)
	parallelRows(dstH, func(y0, y1 int) {
		for dy := y0; dy < y1; dy++ {
			rt := rowTab[dy]
			fx1 := rt.f1
			fx0 := 256 - fx1
			sx0 := int(rt.i0) * 4
			sx1 := int(rt.i1) * 4
			drow := dstPix[dy*dstStride:]
			for dx := range dstW {
				ct := colTab[dx]
				fy1 := ct.f1
				fy0 := 256 - fy1
				w00 := fx0 * fy0
				w01 := fx1 * fy0
				w10 := fx0 * fy1
				w11 := fx1 * fy1
				r0 := int(ct.i0) * srcStride
				r1 := int(ct.i1) * srcStride
				p00 := r0 + sx0
				p01 := r0 + sx1
				p10 := r1 + sx0
				p11 := r1 + sx1
				di := dx * 4
				drow[di] = uint8((uint32(srcPix[p00])*w00 + uint32(srcPix[p01])*w01 + uint32(srcPix[p10])*w10 + uint32(srcPix[p11])*w11 + 32768) >> 16)
				drow[di+1] = uint8((uint32(srcPix[p00+1])*w00 + uint32(srcPix[p01+1])*w01 + uint32(srcPix[p10+1])*w10 + uint32(srcPix[p11+1])*w11 + 32768) >> 16)
				drow[di+2] = uint8((uint32(srcPix[p00+2])*w00 + uint32(srcPix[p01+2])*w01 + uint32(srcPix[p10+2])*w10 + uint32(srcPix[p11+2])*w11 + 32768) >> 16)
				drow[di+3] = uint8((uint32(srcPix[p00+3])*w00 + uint32(srcPix[p01+3])*w01 + uint32(srcPix[p10+3])*w10 + uint32(srcPix[p11+3])*w11 + 32768) >> 16)
			}
		}
	})
}

func ycbcrShift(ratio image.YCbCrSubsampleRatio) (xShift, yShift uint, ok bool) {
	switch ratio {
	case image.YCbCrSubsampleRatio444:
		return 0, 0, true
	case image.YCbCrSubsampleRatio422:
		return 1, 0, true
	case image.YCbCrSubsampleRatio420:
		return 1, 1, true
	case image.YCbCrSubsampleRatio440:
		return 0, 1, true
	default:
		return 0, 0, false
	}
}

func ycbcrToRGBInline(yy, cb, cr int32) (r, g, b uint8) {
	yy1 := yy*0x10101 + 0x8000
	cb1 := cb - 128
	cr1 := cr - 128
	rr := yy1 + 91881*cr1
	if uint32(rr)&0xff000000 == 0 {
		r = uint8(rr >> 16)
	} else {
		r = uint8(^(rr >> 31))
	}
	gg := yy1 - 22554*cb1 - 46802*cr1
	if uint32(gg)&0xff000000 == 0 {
		g = uint8(gg >> 16)
	} else {
		g = uint8(^(gg >> 31))
	}
	bb := yy1 + 116130*cb1
	if uint32(bb)&0xff000000 == 0 {
		b = uint8(bb >> 16)
	} else {
		b = uint8(^(bb >> 31))
	}
	return r, g, b
}

// orientAndResizeYCbCrToRGBA performs fused EXIF orientation, bilinear interpolation in YCbCr space,
// and BT.601 YCbCr->RGBA conversion directly into a single *image.RGBA buffer.
func orientAndResizeYCbCrToRGBA(src *image.YCbCr, orient, dstW, dstH int) *image.RGBA {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	xShift, yShift, fastSub := ycbcrShift(src.SubsampleRatio)
	swap, flipSrcX, flipSrcY := orientAxes(orient)
	yPix, cbPix, crPix := src.Y, src.Cb, src.Cr
	yStride, cStride := src.YStride, src.CStride
	minX, minY := b.Min.X, b.Min.Y

	cOff := func(x, y int) int {
		if fastSub {
			return ((y+minY)>>yShift-(minY>>yShift))*cStride + ((x+minX)>>xShift - (minX >> xShift))
		}
		return src.COffset(x+minX, y+minY)
	}

	if !swap {
		xTab := buildSampleTable(srcW, dstW, flipSrcX)
		yTab := buildSampleTable(srcH, dstH, flipSrcY)
		parallelRows(dstH, func(y0, y1 int) {
			for dy := y0; dy < y1; dy++ {
				yt := yTab[dy]
				fy1 := yt.f1
				fy0 := 256 - fy1
				sy0, sy1 := int(yt.i0), int(yt.i1)
				yr0 := sy0 * yStride
				yr1 := sy1 * yStride
				cr0 := ((sy0+minY)>>yShift - (minY >> yShift)) * cStride
				cr1 := ((sy1+minY)>>yShift - (minY >> yShift)) * cStride
				drow := dst.Pix[dy*dst.Stride:]
				for dx := range dstW {
					xt := xTab[dx]
					fx1 := xt.f1
					fx0 := 256 - fx1
					w00 := fx0 * fy0
					w01 := fx1 * fy0
					w10 := fx0 * fy1
					w11 := fx1 * fy1
					sx0, sx1 := int(xt.i0), int(xt.i1)
					yv := (uint32(yPix[yr0+sx0])*w00 + uint32(yPix[yr0+sx1])*w01 + uint32(yPix[yr1+sx0])*w10 + uint32(yPix[yr1+sx1])*w11 + 32768) >> 16
					var c00, c01, c10, c11 int
					if fastSub {
						cx0 := (sx0+minX)>>xShift - (minX >> xShift)
						cx1 := (sx1+minX)>>xShift - (minX >> xShift)
						c00, c01, c10, c11 = cr0+cx0, cr0+cx1, cr1+cx0, cr1+cx1
					} else {
						c00, c01, c10, c11 = cOff(sx0, sy0), cOff(sx1, sy0), cOff(sx0, sy1), cOff(sx1, sy1)
					}
					cbv := (uint32(cbPix[c00])*w00 + uint32(cbPix[c01])*w01 + uint32(cbPix[c10])*w10 + uint32(cbPix[c11])*w11 + 32768) >> 16
					crv := (uint32(crPix[c00])*w00 + uint32(crPix[c01])*w01 + uint32(crPix[c10])*w10 + uint32(crPix[c11])*w11 + 32768) >> 16
					r, g, bl := ycbcrToRGBInline(int32(yv), int32(cbv), int32(crv))
					di := dx * 4
					drow[di], drow[di+1], drow[di+2], drow[di+3] = r, g, bl, 255
				}
			}
		})
		return dst
	}

	rowTab := buildSampleTable(srcW, dstH, flipSrcX)
	colTab := buildSampleTable(srcH, dstW, flipSrcY)
	parallelRows(dstH, func(y0, y1 int) {
		for dy := y0; dy < y1; dy++ {
			rt := rowTab[dy]
			fx1 := rt.f1
			fx0 := 256 - fx1
			sx0, sx1 := int(rt.i0), int(rt.i1)
			cx0 := (sx0+minX)>>xShift - (minX >> xShift)
			cx1 := (sx1+minX)>>xShift - (minX >> xShift)
			drow := dst.Pix[dy*dst.Stride:]
			for dx := range dstW {
				ct := colTab[dx]
				fy1 := ct.f1
				fy0 := 256 - fy1
				w00 := fx0 * fy0
				w01 := fx1 * fy0
				w10 := fx0 * fy1
				w11 := fx1 * fy1
				sy0, sy1 := int(ct.i0), int(ct.i1)
				yr0 := sy0 * yStride
				yr1 := sy1 * yStride
				yv := (uint32(yPix[yr0+sx0])*w00 + uint32(yPix[yr0+sx1])*w01 + uint32(yPix[yr1+sx0])*w10 + uint32(yPix[yr1+sx1])*w11 + 32768) >> 16
				var c00, c01, c10, c11 int
				if fastSub {
					cr0 := ((sy0+minY)>>yShift - (minY >> yShift)) * cStride
					cr1 := ((sy1+minY)>>yShift - (minY >> yShift)) * cStride
					c00, c01, c10, c11 = cr0+cx0, cr0+cx1, cr1+cx0, cr1+cx1
				} else {
					c00, c01, c10, c11 = cOff(sx0, sy0), cOff(sx1, sy0), cOff(sx0, sy1), cOff(sx1, sy1)
				}
				cbv := (uint32(cbPix[c00])*w00 + uint32(cbPix[c01])*w01 + uint32(cbPix[c10])*w10 + uint32(cbPix[c11])*w11 + 32768) >> 16
				crv := (uint32(crPix[c00])*w00 + uint32(crPix[c01])*w01 + uint32(crPix[c10])*w10 + uint32(crPix[c11])*w11 + 32768) >> 16
				r, g, bl := ycbcrToRGBInline(int32(yv), int32(cbv), int32(crv))
				di := dx * 4
				drow[di], drow[di+1], drow[di+2], drow[di+3] = r, g, bl, 255
			}
		}
	})
	return dst
}

// pictureOrientation returns the EXIF orientation (1..8, or 1 when absent/normal) using a zero-alloc
// binary parser for JPEG, PNG, GIF and WebP, falling back to autometa for other containers.
func pictureOrientation(data []byte) int {
	if orient, ok := fastExifOrientation(data); ok {
		return orient
	}
	md, _, err := autometa.Load(bytes.NewReader(data))
	if err != nil || md == nil {
		return 1
	}
	ex, err := md.Exif()
	if err != nil || ex == nil {
		return 1
	}
	tag, err := ex.Get(exif.Orientation)
	if err != nil {
		return 1
	}
	o, err := tag.Int(0)
	if err == nil && o >= 1 && o <= 8 {
		return o
	}
	return 1
}

// turned reports whether a picture's EXIF data says to show it turned or mirrored.
func turned(data []byte) bool {
	o := pictureOrientation(data)
	return o > 1 && o <= 8
}

func fastExifOrientation(data []byte) (int, bool) {
	// JPEG: FF D8
	if len(data) >= 4 && data[0] == 0xff && data[1] == 0xd8 {
		i := 2
		for i+1 < len(data) {
			if data[i] != 0xff {
				break
			}
			for i < len(data) && data[i] == 0xff {
				i++
			}
			if i >= len(data) {
				break
			}
			marker := data[i]
			i++
			if marker == 0xd9 || marker == 0xda { // EOI or SOS
				break
			}
			if marker == 0x01 || (marker >= 0xd0 && marker <= 0xd8) {
				continue
			}
			if i+2 > len(data) {
				break
			}
			segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
			if segLen < 2 || i+segLen > len(data) {
				break
			}
			if marker == 0xe1 && segLen >= 8 { // APP1
				seg := data[i+2 : i+segLen]
				if len(seg) >= 6 && string(seg[:6]) == "Exif\x00\x00" {
					if o := parseTIFFOrientation(seg[6:]); o >= 1 && o <= 8 {
						return o, true
					}
				}
			}
			i += segLen
		}
		return 1, true
	}
	// PNG: 89 50 4E 47 0D 0A 1A 0A
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		i := 8
		for i+12 <= len(data) {
			chunkLen := int(binary.BigEndian.Uint32(data[i : i+4]))
			chunkType := string(data[i+4 : i+8])
			if chunkLen < 0 || i+12+chunkLen > len(data) {
				break
			}
			if chunkType == "eXIf" {
				if o := parseTIFFOrientation(data[i+8 : i+8+chunkLen]); o >= 1 && o <= 8 {
					return o, true
				}
				return 1, true
			}
			if chunkType == "IEND" {
				break
			}
			i += 12 + chunkLen
		}
		return 1, true
	}
	// GIF: GIF87a / GIF89a (no EXIF orientation)
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return 1, true
	}
	// WebP: RIFF....WEBP
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		i := 12
		for i+8 <= len(data) {
			fourCC := string(data[i : i+4])
			chunkLen := int(binary.LittleEndian.Uint32(data[i+4 : i+8]))
			if chunkLen < 0 || i+8+chunkLen > len(data) {
				break
			}
			if fourCC == "EXIF" {
				payload := data[i+8 : i+8+chunkLen]
				if len(payload) >= 6 && string(payload[:6]) == "Exif\x00\x00" {
					payload = payload[6:]
				}
				if o := parseTIFFOrientation(payload); o >= 1 && o <= 8 {
					return o, true
				}
				return 1, true
			}
			i += 8 + chunkLen + (chunkLen & 1)
		}
		return 1, true
	}
	return 0, false
}

func parseTIFFOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		bo = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return 1
	}
	ifdOff := int(bo.Uint32(tiff[4:8]))
	if ifdOff < 8 || ifdOff+2 > len(tiff) {
		return 1
	}
	count := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	off := ifdOff + 2
	for range count {
		if off+12 > len(tiff) {
			break
		}
		tag := bo.Uint16(tiff[off : off+2])
		if tag == 0x0112 {
			typ := bo.Uint16(tiff[off+2 : off+4])
			cnt := bo.Uint32(tiff[off+4 : off+8])
			if typ == 3 && cnt >= 1 { // SHORT
				val := int(bo.Uint16(tiff[off+8 : off+10]))
				if val >= 1 && val <= 8 {
					return val
				}
			}
			return 1
		}
		off += 12
	}
	return 1
}

// pictureFiles splits attachments into the files of pictures, for an agent that takes them by path, and the rest. A picture that had to be changed, or that has no file, is in a temporary one until remove is called.
func pictureFiles(cwd string, attachments []protocol.SessionAttachment) (files []string, rest []protocol.SessionAttachment, remove func()) {
	var temp []string
	for _, a := range attachments {
		p, ok := openPicture(cwd, a)
		if ok && p.Path == "" {
			var err error
			if p.Path, err = tempPicture(p); err == nil {
				temp = append(temp, p.Path)
			} else {
				ok = false
			}
		}
		if ok {
			files = append(files, p.Path)
		} else {
			rest = append(rest, a)
		}
	}
	return files, rest, func() {
		for _, f := range temp {
			_ = os.Remove(f)
		}
	}
}

// claudeContent is the content of a prompt to Claude, which opens the files the prompt names by itself, pictures included. A picture that only comes with its bytes goes into the content, and so does a photo that Claude cannot open.
func claudeContent(req TurnRequest) any {
	var blocks []map[string]any
	var rest []protocol.SessionAttachment
	for _, a := range req.Attachments {
		onDisk := fileExists(req.Cwd, a.Path)
		if isPicture(a) && (a.Data != "" && !onDisk || namesHEIF(a.Path)) {
			if p, ok := openPicture(req.Cwd, a); ok {
				blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": p.MimeType, "data": p.base64()}})
				if !onDisk {
					continue
				}
			}
		}
		rest = append(rest, a)
	}
	text := appendAttachmentsToPrompt(req.Prompt, rest)
	if len(blocks) == 0 {
		return text
	}
	if text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	return blocks
}

func fileExists(cwd, path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(attachedFile(cwd, path))
	return err == nil
}

func tempPicture(p picture) (string, error) {
	f, err := os.CreateTemp("", "kaji-picture-*."+strings.TrimPrefix(p.MimeType, "image/"))
	if err != nil {
		return "", err
	}
	_, err = f.Write(p.Data)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

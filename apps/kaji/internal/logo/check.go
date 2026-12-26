package logo

import (
	"encoding/binary"
	"image"
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo/image/svg"
)

// Format is a platform that has icon files of its own.
type Format string

const (
	MacOS   Format = "macos"
	IOS     Format = "ios"
	Android Format = "android"
	Windows Format = "windows"
	Web     Format = "web"
)

// Formats are all of them, in the order they are shown.
var Formats = []Format{MacOS, IOS, Android, Windows, Web}

// Problem is what is wrong with a concept. The ones before SeeThrough leave no picture that could be shown.
type Problem int

const (
	BadCanvas    Problem = iota // Detail is the viewBox it has
	NoBackground                // the layer is missing or empty
	NoForeground
	Loose       // Detail is outside both layers
	Unsupported // Detail cannot be part of an icon file
	External    // Detail refers to something outside the picture
	Broken      // Detail says why it cannot be drawn
	SeeThrough  // the background does not cover the canvas
	Cut         // the mark reaches the edge or the rounded corners
	OutsideSafe // the mark leaves what every Android phone shows
	Faint       // the mark is hard to tell from the background at 16 px
)

type Issue struct {
	Problem Problem
	Detail  string
}

// Blocks returns the formats that cannot be exported with the issue: all for a picture that has no reliable look, none for a warning.
func (i Issue) Blocks() []Format {
	switch i.Problem {
	case SeeThrough: // an apple-touch-icon is opaque too
		return []Format{IOS, Android, Web}
	case Cut:
		return []Format{MacOS, IOS, Windows, Web}
	case OutsideSafe:
		return []Format{Android}
	case Faint:
		return nil
	}
	return Formats
}

// Ready returns the formats no issue blocks.
func (c Concept) Ready() []Format {
	var ready []Format
	for _, f := range Formats {
		if !slices.ContainsFunc(c.Issues, func(i Issue) bool { return slices.Contains(i.Blocks(), f) }) {
			ready = append(ready, f)
		}
	}
	return ready
}

// Drawn reports whether the concept has a picture at all, so that it can be shown.
func (c Concept) Drawn() bool {
	return !slices.ContainsFunc(c.Issues, func(i Issue) bool { return i.Problem < SeeThrough })
}

const (
	probe = Canvas / 2 // a side the checks draw at
	// An edge pixel may be grazed by antialiasing alone.
	grazed = 24
	// The contrast WCAG asks of a graphic, and how many of a 16 px icon's 256 pixels need it for the mark to be seen.
	minContrast = 3
	minVisible  = 8
)

var srgbLinearLUT = func() [256]float64 {
	var lut [256]float64
	for i := range 256 {
		s := float64(i) / 255
		if s <= 0.04045 {
			lut[i] = s / 12.92
		} else {
			lut[i] = math.Pow((s+0.055)/1.055, 2.4)
		}
	}
	return lut
}()

// cornersCutMask caches the static probe x probe rounded-corner cut mask so Check does not re-rasterize the icon outline on every call.
var cornersCutMask = sync.OnceValues(func() ([]uint8, error) {
	outline, err := svg.Rasterize(Concept{background: `<path d="` + corners + `"/>`}.Master(), probe, probe)
	if err != nil {
		return nil, err
	}
	mask := make([]uint8, probe*probe)
	for y := range probe {
		rowOff := y * outline.Stride
		maskRow := y * probe
		edgeY := y == 0 || y == probe-1
		for x := range probe {
			if edgeY || x == 0 || x == probe-1 || outline.Pix[rowOff+x*4+3] < 255-grazed {
				mask[maskRow+x] = 1
			}
		}
	}
	return mask, nil
})

// Check draws the concept and adds what is wrong with its picture. It takes long enough to be kept off the main thread.
func (c Concept) Check() Concept {
	c.Issues = slices.Clone(c.Issues)
	if !c.Drawn() {
		return c
	}
	masterSrc := c.Master()
	bgSrc := c.AndroidBackground()
	fgSrc := c.document("", c.foreground)

	var (
		master     *image.RGBA
		masterErr  error
		background *image.RGBA
		bgErr      error
		foreground *image.RGBA
		fgErr      error
		wg         sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		background, bgErr = svg.Rasterize(bgSrc, probe, probe)
	}()
	go func() {
		defer wg.Done()
		foreground, fgErr = svg.Rasterize(fgSrc, probe, probe)
	}()
	master, masterErr = svg.Rasterize(masterSrc, probe, probe)
	wg.Wait()

	if masterErr != nil {
		c.report(Broken, masterErr.Error())
		return c
	}
	if bgErr != nil {
		c.report(Broken, bgErr.Error())
		return c
	}
	if fgErr != nil {
		c.report(Broken, fgErr.Error())
		return c
	}

	bgHasColor, bgOpaque := inspectBackground(background)
	if !bgHasColor {
		c.report(NoBackground, "")
	}
	cutMask, err := cornersCutMask()
	if err != nil {
		// Check foreground emptiness before returning outline error to preserve issue order.
		if !hasColor(foreground) {
			c.report(NoForeground, "")
		}
		if !c.Drawn() {
			return c
		}
		if !bgOpaque {
			c.report(SeeThrough, "")
		}
		c.report(Broken, err.Error())
		return c
	}

	fgHasColor, isCut, isOutsideSafe := inspectForeground(foreground, cutMask)
	if !fgHasColor {
		c.report(NoForeground, "")
	}
	if !c.Drawn() {
		return c
	}
	if !bgOpaque {
		c.report(SeeThrough, "")
	}
	if isCut {
		c.report(Cut, "")
	}
	if isOutsideSafe {
		c.report(OutsideSafe, "")
	}
	if bgOpaque {
		if visibleDownsampled(master, background, 16, minVisible) < minVisible {
			c.report(Faint, "")
		}
	}
	return c
}

// visibleDownsampled counts pixels at side x side where master contrasts with background (stopping once limit is reached),
// averaging probe x probe blocks directly to avoid re-rasterizing both SVGs.
func visibleDownsampled(master, background *image.RGBA, side, limit int) int {
	block := probe / side
	area := uint32(block * block)
	half := area / 2
	mp, bp := master.Pix, background.Pix
	mStride, bStride := master.Stride, background.Stride
	count := 0
	for by := range side {
		y0 := by * block
		for bx := range side {
			x0 := bx * block
			var mr, mg, mb, br, bg, bb uint32
			for dy := range block {
				mRow := (y0+dy)*mStride + x0*4
				bRow := (y0+dy)*bStride + x0*4
				for dx := range block {
					off := dx * 4
					mr += uint32(mp[mRow+off])
					mg += uint32(mp[mRow+off+1])
					mb += uint32(mp[mRow+off+2])
					br += uint32(bp[bRow+off])
					bg += uint32(bp[bRow+off+1])
					bb += uint32(bp[bRow+off+2])
				}
			}
			if mr == br && mg == bg && mb == bb {
				continue
			}
			a := 0.2126*srgbLinearLUT[(mr+half)/area] + 0.7152*srgbLinearLUT[(mg+half)/area] + 0.0722*srgbLinearLUT[(mb+half)/area]
			b := 0.2126*srgbLinearLUT[(br+half)/area] + 0.7152*srgbLinearLUT[(bg+half)/area] + 0.0722*srgbLinearLUT[(bb+half)/area]
			if (max(a, b)+0.05)/(min(a, b)+0.05) >= minContrast {
				count++
				if limit > 0 && count >= limit {
					return count
				}
			}
		}
	}
	return count
}

func inspectBackground(m *image.RGBA) (colored, opaque bool) {
	pix := m.Pix
	opaque = true
	for i := 3; i < len(pix); i += 4 {
		a := pix[i]
		if a != 0xff {
			opaque = false
		}
		if a > grazed {
			colored = true
		}
		if colored && !opaque {
			break
		}
	}
	return colored, opaque
}

func hasColor(m *image.RGBA) bool {
	pix := m.Pix
	for i := 3; i < len(pix); i += 4 {
		if pix[i] > grazed {
			return true
		}
	}
	return false
}

func inspectForeground(m *image.RGBA, cutMask []uint8) (colored, cut, outsideSafe bool) {
	const safe = float64(androidSafe) / androidShown * probe / 2
	const safeLimitSq = (safe + 1) * (safe + 1)
	const half = float64(probe) / 2
	pix := m.Pix
	stride := m.Stride
	for y := range probe {
		dy := float64(y) + 0.5 - half
		dySq := dy * dy
		rowOff := y * stride
		maskRow := y * probe
		row := pix[rowOff : rowOff+probe*4]
		for x := 0; x < probe; {
			// Skip pairs of fully transparent pixels in one 64-bit load.
			if x+1 < probe && binary.LittleEndian.Uint64(row[x*4:x*4+8])&0xff000000ff000000 == 0 {
				x += 2
				continue
			}
			if row[x*4+3] <= grazed {
				x++
				continue
			}
			colored = true
			if !cut && cutMask[maskRow+x] != 0 {
				cut = true
			}
			if !outsideSafe {
				dx := float64(x) + 0.5 - half
				if dx*dx+dySq > safeLimitSq {
					outsideSafe = true
				}
			}
			if cut && outsideSafe {
				return true, true, true
			}
			x++
		}
	}
	return colored, cut, outsideSafe
}

// visible counts the pixels of an icon of that side in which the mark stands out from the background it covers.
func (c Concept) visible(side int) (int, error) {
	return visibleSources(c.Master(), c.AndroidBackground(), side)
}

func visibleSources(masterSrc, bgSrc []byte, side int) (int, error) {
	var (
		whole     *image.RGBA
		ground    *image.RGBA
		wholeErr  error
		groundErr error
		wg        sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ground, groundErr = svg.Rasterize(bgSrc, side, side)
	}()
	whole, wholeErr = svg.Rasterize(masterSrc, side, side)
	wg.Wait()
	if wholeErr != nil {
		return 0, wholeErr
	}
	if groundErr != nil {
		return 0, groundErr
	}
	count := 0
	wp, gp := whole.Pix, ground.Pix
	for i := 0; i < len(wp); i += 4 {
		a, b := luminance(wp[i:]), luminance(gp[i:])
		if (max(a, b)+0.05)/(min(a, b)+0.05) >= minContrast {
			count++
		}
	}
	return count, nil
}

// luminance is WCAG's relative luminance of an opaque pixel.
func luminance(p []uint8) float64 {
	return 0.2126*srgbLinearLUT[p[0]] + 0.7152*srgbLinearLUT[p[1]] + 0.0722*srgbLinearLUT[p[2]]
}

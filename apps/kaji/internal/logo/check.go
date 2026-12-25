package logo

import (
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

var (
	// srgbLinear precomputes WCAG sRGB-to-linear luminance values for all 256 8-bit channels.
	srgbLinear = func() [256]float64 {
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

	// probeCutMask caches the constant 512x512 rounded-corner cut region so Check does not re-rasterize corners on every call.
	probeCutMaskOnce sync.Once
	probeCutMask     []bool
	probeCutMaskErr  error
)

func getProbeCutMask() ([]bool, error) {
	probeCutMaskOnce.Do(func() {
		outline, err := svg.Rasterize(Concept{background: `<path d="` + corners + `"/>`}.Master(), probe, probe)
		if err != nil {
			probeCutMaskErr = err
			return
		}
		mask := make([]bool, probe*probe)
		for y := range probe {
			rowOff := y * outline.Stride
			maskRow := y * probe
			edgeY := y == 0 || y == probe-1
			for x := range probe {
				if edgeY || x == 0 || x == probe-1 || outline.Pix[rowOff+x*4+3] < 255-grazed {
					mask[maskRow+x] = true
				}
			}
		}
		probeCutMask = mask
	})
	return probeCutMask, probeCutMaskErr
}

// Check draws the concept and adds what is wrong with its picture. It takes long enough to be kept off the main thread.
func (c Concept) Check() Concept {
	c.Issues = slices.Clone(c.Issues)
	if !c.Drawn() {
		return c
	}

	masterDoc := c.Master()
	bgDoc := c.AndroidBackground()
	fgDoc := c.documentParts(c.foreground)

	var (
		wg         sync.WaitGroup
		errMaster  error
		background *image.RGBA
		errBG      error
		foreground *image.RGBA
		errFG      error
		cutMask    []bool
		errMask    error
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		_, errMaster = svg.Rasterize(masterDoc, probe, probe)
	}()
	go func() {
		defer wg.Done()
		background, errBG = svg.Rasterize(bgDoc, probe, probe)
	}()
	go func() {
		defer wg.Done()
		foreground, errFG = svg.Rasterize(fgDoc, probe, probe)
	}()
	cutMask, errMask = getProbeCutMask()
	wg.Wait()

	if errMaster != nil {
		c.report(Broken, errMaster.Error())
		return c
	}
	if errBG != nil {
		c.report(Broken, errBG.Error())
		return c
	}
	if errFG != nil {
		c.report(Broken, errFG.Error())
		return c
	}

	bgEmpty, bgOpaque := scanBackground(background)
	if bgEmpty {
		c.report(NoBackground, "")
	}
	if errMask != nil {
		if empty(foreground) {
			c.report(NoForeground, "")
		}
		if !c.Drawn() {
			return c
		}
		if !bgOpaque {
			c.report(SeeThrough, "")
		}
		c.report(Broken, errMask.Error())
		return c
	}

	fgEmpty, fgCut, fgOutside := scanForeground(foreground, cutMask)
	if fgEmpty {
		c.report(NoForeground, "")
	}
	if !c.Drawn() {
		return c
	}
	if !bgOpaque {
		c.report(SeeThrough, "")
	}
	if fgCut {
		c.report(Cut, "")
	}
	if fgOutside {
		c.report(OutsideSafe, "")
	}
	if bgOpaque {
		if seen, err := visibleDocs(masterDoc, bgDoc, 16); err == nil && seen < minVisible {
			c.report(Faint, "")
		}
	}
	return c
}

func scanBackground(m *image.RGBA) (isEmpty, isOpaque bool) {
	isEmpty, isOpaque = true, true
	pix := m.Pix
	for i := 3; i < len(pix); i += 4 {
		a := pix[i]
		if a != 255 {
			isOpaque = false
		}
		if a > grazed {
			isEmpty = false
		}
		if !isEmpty && !isOpaque {
			return false, false
		}
	}
	return isEmpty, isOpaque
}

func scanForeground(m *image.RGBA, cutMask []bool) (isEmpty, isCut, isOutside bool) {
	isEmpty = true
	const safeLimit = float64(androidSafe)/androidShown*probe/2 + 1
	const safeLimitSq = safeLimit * safeLimit
	const half = float64(probe) / 2
	pix := m.Pix
	stride := m.Stride
	for y := range probe {
		rowOff := y * stride
		maskRow := y * probe
		dy := float64(y) + 0.5 - half
		dy2 := dy * dy
		for x := range probe {
			if pix[rowOff+x*4+3] <= grazed {
				continue
			}
			isEmpty = false
			if !isCut && cutMask[maskRow+x] {
				isCut = true
			}
			if !isOutside {
				dx := float64(x) + 0.5 - half
				if dx*dx+dy2 > safeLimitSq {
					isOutside = true
				}
			}
			if isCut && isOutside {
				return false, true, true
			}
		}
	}
	return isEmpty, isCut, isOutside
}

func empty(m *image.RGBA) bool {
	pix := m.Pix
	for i := 3; i < len(pix); i += 4 {
		if pix[i] > grazed {
			return false
		}
	}
	return true
}

// visibleDocs counts the pixels of an icon of that side in which the mark stands out from the background it covers.
func visibleDocs(masterDoc, bgDoc []byte, side int) (int, error) {
	var (
		wg       sync.WaitGroup
		whole    *image.RGBA
		ground   *image.RGBA
		errWhole error
		errBG    error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ground, errBG = svg.Rasterize(bgDoc, side, side)
	}()
	whole, errWhole = svg.Rasterize(masterDoc, side, side)
	wg.Wait()
	if errWhole != nil {
		return 0, errWhole
	}
	if errBG != nil {
		return 0, errBG
	}
	count := 0
	wPix, gPix := whole.Pix, ground.Pix
	for i := 0; i < len(wPix); i += 4 {
		a, b := luminance(wPix[i:]), luminance(gPix[i:])
		if (max(a, b)+0.05)/(min(a, b)+0.05) >= minContrast {
			count++
		}
	}
	return count, nil
}

// luminance is WCAG's relative luminance of an opaque pixel.
func luminance(p []uint8) float64 {
	return 0.2126*srgbLinear[p[0]] + 0.7152*srgbLinear[p[1]] + 0.0722*srgbLinear[p[2]]
}

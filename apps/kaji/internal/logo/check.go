package logo

import (
	"image"
	"math"
	"slices"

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

// Check draws the concept and adds what is wrong with its picture. It takes long enough to be kept off the main thread.
func (c Concept) Check() Concept {
	c.Issues = slices.Clone(c.Issues)
	if !c.Drawn() {
		return c
	}
	if _, err := svg.Rasterize(c.Master(), probe, probe); err != nil {
		c.report(Broken, err.Error())
		return c
	}
	background, err := svg.Rasterize(c.AndroidBackground(), probe, probe)
	if err != nil {
		c.report(Broken, err.Error())
		return c
	}
	foreground, err := svg.Rasterize(c.document("", c.foreground), probe, probe)
	if err != nil {
		c.report(Broken, err.Error())
		return c
	}
	if empty(background) {
		c.report(NoBackground, "")
	}
	if empty(foreground) {
		c.report(NoForeground, "")
	}
	if !c.Drawn() {
		return c
	}
	if !background.Opaque() {
		c.report(SeeThrough, "")
	}
	outline, err := svg.Rasterize(Concept{background: `<path d="` + corners + `"/>`}.Master(), probe, probe)
	if err != nil {
		c.report(Broken, err.Error())
		return c
	}
	if reaches(foreground, func(x, y int) bool {
		return x == 0 || y == 0 || x == probe-1 || y == probe-1 || outline.RGBAAt(x, y).A < 255-grazed
	}) {
		c.report(Cut, "")
	}
	const safe = float64(androidSafe) / androidShown * probe / 2
	if reaches(foreground, func(x, y int) bool {
		return math.Hypot(float64(x)+0.5-probe/2, float64(y)+0.5-probe/2) > safe+1
	}) {
		c.report(OutsideSafe, "")
	}
	if background.Opaque() {
		if seen, err := c.visible(16); err == nil && seen < minVisible {
			c.report(Faint, "")
		}
	}
	return c
}

func empty(m *image.RGBA) bool { return !reaches(m, func(int, int) bool { return true }) }

// reaches reports whether m has colour where in says.
func reaches(m *image.RGBA, in func(x, y int) bool) bool {
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if m.Pix[m.PixOffset(x, y)+3] > grazed && in(x, y) {
				return true
			}
		}
	}
	return false
}

// visible counts the pixels of an icon of that side in which the mark stands out from the background it covers.
func (c Concept) visible(side int) (int, error) {
	whole, err := svg.Rasterize(c.Master(), side, side)
	if err != nil {
		return 0, err
	}
	ground, err := svg.Rasterize(c.AndroidBackground(), side, side)
	if err != nil {
		return 0, err
	}
	count := 0
	for i := 0; i < len(whole.Pix); i += 4 {
		a, b := luminance(whole.Pix[i:]), luminance(ground.Pix[i:])
		if (max(a, b)+0.05)/(min(a, b)+0.05) >= minContrast {
			count++
		}
	}
	return count, nil
}

// luminance is WCAG's relative luminance of an opaque pixel.
func luminance(p []uint8) float64 {
	linear := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(p[0]) + 0.7152*linear(p[1]) + 0.0722*linear(p[2])
}

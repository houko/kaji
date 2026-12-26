package theme

import (
	_ "embed"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// Kaji's own mark: the winged K of the app icon without its tile, in the colors of assets/wings/ice.svg on light surfaces and midnight.svg on dark ones.
var (
	//go:embed brand/kaji-mark-light.svg
	kajiMarkLightSVG []byte
	//go:embed brand/kaji-mark-dark.svg
	kajiMarkDarkSVG []byte
	//go:embed brand/kaji-mark-mono.svg
	kajiMarkMonoSVG []byte
)

var (
	kajiMarkLight = sync.OnceValue(func() *core.SVG { return core.MustParseSVG(kajiMarkLightSVG) })
	kajiMarkDark  = sync.OnceValue(func() *core.SVG { return core.MustParseSVG(kajiMarkDarkSVG) })
	kajiMarkMono  = sync.OnceValue(func() *core.SVG { return core.MustParseSVG(kajiMarkMonoSVG) })
)

// KajiMarkSVG returns Kaji's mark in the colors made for a light or a dark surface.
func KajiMarkSVG(dark bool) *core.SVG {
	if dark {
		return kajiMarkDark()
	}
	return kajiMarkLight()
}

// KajiMarkMonoSVG returns Kaji's mark as a single-color silhouette drawn in currentColor, for template images such as the tray icon.
func KajiMarkMonoSVG() *core.SVG { return kajiMarkMono() }

// KajiMark draws Kaji's mark fitted in a Size-point square, following the theme's light or dark appearance.
type KajiMark struct {
	Size   core.Points
	TestID string
}

// Render implements core.Node.
func (m KajiMark) Render(cx *core.Scope) core.Node {
	return core.Icon{
		TestID:  m.TestID,
		SVGFunc: func() *core.SVG { return KajiMarkSVG(cx.Dark()) },
		Style:   core.Style{Width: core.Pt(m.Size), Height: core.Pt(m.Size), FlexShrink: core.Shrink(0)},
	}
}

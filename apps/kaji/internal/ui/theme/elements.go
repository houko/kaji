package theme

import (
	"github.com/nsgo-dev/nsgo/core"
)

// Colored is a StyleFunc whose text takes c, following it as the theme changes.
func Colored(c func() core.Color) func() core.Style {
	return func() core.Style { return core.Style{Color: c()} }
}

// Filled is a StyleFunc that fills a view with c, following it as the theme changes.
func Filled(c func() core.Color) func() core.Style {
	return func() core.Style { return core.Style{Background: c()} }
}

// Inherited is no color of its own: the text color of the view around.
func Inherited() core.Color { return 0 }

// Text is a line of one size, weight and color.
func Text(content string, size core.Points, weight core.FontWeight, c func() core.Color) core.Text {
	return core.Text{Content: content, Style: core.Style{FontSize: size, FontWeight: weight}, StyleFunc: Colored(c)}
}

// Textf is a line whose content follows fn.
func Textf(fn func() string, size core.Points, weight core.FontWeight, c func() core.Color) core.Text {
	t := Text("", size, weight, c)
	t.ContentFunc = fn
	return t
}

// Icon draws the glyph svg returns, size points square in the tint. It follows both; nothing for nil.
func Icon(svg func() *core.SVG, size core.Points, tint func() core.Color) core.Node {
	return core.Icon{SVGFunc: svg, Style: core.Style{Width: core.Pt(size), Height: core.Pt(size)}, StyleFunc: Colored(tint)}
}

// IconOf is Icon, for callers whose glyph changes.
func IconOf(svg func() *core.SVG, size core.Points, tint func() core.Color) core.Node {
	return Icon(svg, size, tint)
}

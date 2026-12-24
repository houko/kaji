package gitview

import "github.com/nsgo-dev/nsgo/core"

// The helpers below are what NSGo's ui package had before nsgo-dev/nsgo@a8c1a093a17f removed them.

// tintedIcon draws a Lucide glyph size points square in the tint, which it follows.
func tintedIcon(svg func() *core.SVG, size core.Points, tint func() core.Color) core.Node {
	i := core.Icon{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size)}, StyleFunc: textStyle(tint)}
	if svg != nil {
		i.SVG = svg()
	}
	return i
}

// styledText is a text in the color c, which it follows.
func styledText(content string, size core.Points, weight core.FontWeight, c func() core.Color) core.Text {
	return core.Text{Content: content, Style: core.Style{FontSize: size, FontWeight: weight}, StyleFunc: textStyle(c)}
}

// textStyle is a style of only the text color c.
func textStyle(c func() core.Color) func() core.Style {
	return func() core.Style { return core.Style{Color: c()} }
}

// fillStyle is a style of only the background c.
func fillStyle(c func() core.Color) func() core.Style {
	return func() core.Style { return core.Style{Background: c()} }
}

// inheritedColor leaves an icon the text color around it.
func inheritedColor() core.Color { return 0 }

// fixedColor is c in every theme.
func fixedColor(c core.Color) func() core.Color { return func() core.Color { return c } }

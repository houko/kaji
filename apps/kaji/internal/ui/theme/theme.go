package theme

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// IdentityColorNames matches Paseo's fixed 10-color contrast-balanced identity palette; it is the protocol's palette, so workspace tints and label colours the daemon validates map to these shades.
var IdentityColorNames = protocol.ColorTokens

var identityFillMap = map[string]core.Color{
	"violet":  core.RGB(0x7a6aa8),
	"sky":     core.RGB(0x3d7ea6),
	"emerald": core.RGB(0x388068),
	"orange":  core.RGB(0xa4673a),
	"pink":    core.RGB(0xb05c80),
	"indigo":  core.RGB(0x6a70b8),
	"teal":    core.RGB(0x368080),
	"red":     core.RGB(0xb06260),
	"amber":   core.RGB(0x8f7838),
	"blue":    core.RGB(0x5179b0),
}

var identityFgLight = map[string]core.Color{
	"violet":  core.RGB(0x6d49b5),
	"sky":     core.RGB(0x3d6985),
	"emerald": core.RGB(0x3e6e5d),
	"orange":  core.RGB(0x845838),
	"pink":    core.RGB(0x974168),
	"indigo":  core.RGB(0x5251c2),
	"teal":    core.RGB(0x3e6d6c),
	"red":     core.RGB(0x9c4243),
	"amber":   core.RGB(0x716239),
	"blue":    core.RGB(0x39649e),
}

var identityFgDark = map[string]core.Color{
	"violet":  core.RGB(0xa392d5),
	"sky":     core.RGB(0x6aa6ce),
	"emerald": core.RGB(0x6cae96),
	"orange":  core.RGB(0xcc8f64),
	"pink":    core.RGB(0xd87da3),
	"indigo":  core.RGB(0x9299d5),
	"teal":    core.RGB(0x6cacab),
	"red":     core.RGB(0xd88381),
	"amber":   core.RGB(0xb29d64),
	"blue":    core.RGB(0x7ba1d5),
}

// DeriveIdentityName hashes a stable entity key into Paseo's 10-color identity ring.
func DeriveIdentityName(key string) string {
	var h uint32
	for i := 0; i < len(key); i++ {
		h = h*31 + uint32(key[i])
	}
	return IdentityColorNames[int(h)%len(IdentityColorNames)]
}

func IdentityFill(name string) core.Color {
	switch name {
	case "violet":
		return core.RGB(0x7a6aa8)
	case "sky":
		return core.RGB(0x3d7ea6)
	case "emerald":
		return core.RGB(0x388068)
	case "orange":
		return core.RGB(0xa4673a)
	case "pink":
		return core.RGB(0xb05c80)
	case "teal":
		return core.RGB(0x368080)
	case "red":
		return core.RGB(0xb06260)
	case "amber":
		return core.RGB(0x8f7838)
	case "blue":
		return core.RGB(0x5179b0)
	default:
		return core.RGB(0x6a70b8)
	}
}

func IdentityForeground(name string, dark bool) core.Color {
	if dark {
		switch name {
		case "violet":
			return core.RGB(0xa392d5)
		case "sky":
			return core.RGB(0x6aa6ce)
		case "emerald":
			return core.RGB(0x6cae96)
		case "orange":
			return core.RGB(0xcc8f64)
		case "pink":
			return core.RGB(0xd87da3)
		case "teal":
			return core.RGB(0x6cacab)
		case "red":
			return core.RGB(0xd88381)
		case "amber":
			return core.RGB(0xb29d64)
		case "blue":
			return core.RGB(0x7ba1d5)
		default:
			return core.RGB(0x9299d5)
		}
	}
	switch name {
	case "violet":
		return core.RGB(0x6d49b5)
	case "sky":
		return core.RGB(0x3d6985)
	case "emerald":
		return core.RGB(0x3e6e5d)
	case "orange":
		return core.RGB(0x845838)
	case "pink":
		return core.RGB(0x974168)
	case "teal":
		return core.RGB(0x3e6d6c)
	case "red":
		return core.RGB(0x9c4243)
	case "amber":
		return core.RGB(0x716239)
	case "blue":
		return core.RGB(0x39649e)
	default:
		return core.RGB(0x5251c2)
	}
}

func IdentityTint(name string, dark bool) core.Color {
	fg := IdentityForeground(name, dark)
	if dark {
		return ui.Alpha(fg, 0.16)
	}
	return ui.Alpha(fg, 0.12)
}

// Semantic status colors (Paseo normalized L=0.50 light / L=0.70 dark).
func StatusSuccess(dark bool) core.Color {
	if dark {
		return core.RGB(0x6cb17b)
	}
	return core.RGB(0x3e704a)
}

func StatusDanger(dark bool) core.Color {
	if dark {
		return core.RGB(0xd8847b)
	}
	return core.RGB(0x9d433b)
}

func StatusWarning(dark bool) core.Color {
	if dark {
		return core.RGB(0xc09664)
	}
	return core.RGB(0x7b5d39)
}

func StatusMerged(dark bool) core.Color {
	if dark {
		return core.RGB(0xa890d5)
	}
	return core.RGB(0x7347af)
}

// Status dot colors (Paseo high-chroma 6pt indicator band: L=0.62 light / L=0.72 dark).
func DotSuccess(dark bool) core.Color {
	if dark {
		return core.RGB(0x35c264)
	}
	return core.RGB(0x299f51)
}

func DotDanger(dark bool) core.Color {
	if dark {
		return core.RGB(0xf7796d)
	}
	return core.RGB(0xf12e2f)
}

func DotWarning(dark bool) core.Color {
	if dark {
		return core.RGB(0xdb932e)
	}
	return core.RGB(0xb37824)
}

func DotRunning(dark bool) core.Color {
	if dark {
		return core.RGB(0x5caaf6)
	}
	return core.RGB(0x268ae0)
}

// The Text* colors are the status dots' hues as text and glyphs: in light deep enough to read on paper, in dark the dots' own.
func TextSuccess(dark bool) core.Color {
	if dark {
		return DotSuccess(true)
	}
	return core.RGB(0x1b6b35)
}

func TextDanger(dark bool) core.Color {
	if dark {
		return DotDanger(true)
	}
	return core.RGB(0xb3231c)
}

func TextWarning(dark bool) core.Color {
	if dark {
		return DotWarning(true)
	}
	return core.RGB(0x8a4b00)
}

func TextRunning(dark bool) core.Color {
	if dark {
		return DotRunning(true)
	}
	return core.RGB(0x1257a0)
}

// SidebarSurface returns Paseo's quiet sidebar fill slightly recessed from the main surface.
func SidebarSurface(cx *core.Scope) core.Color {
	if c, ok := cx.Palette().Colors[sidebarRole]; ok {
		return c
	}
	if cx.Dark() {
		return core.RGB(0x141416)
	}
	return core.RGB(0xf7f7f8)
}

// CompactBreakpoint matches Paseo's 600pt compact/wide layout boundary.
const CompactBreakpoint core.Points = 600

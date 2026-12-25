package theme

import (
	"github.com/nsgo-dev/nsgo/core"
)

// DarkVariant is one of Paseo's dark theme tints (app/src/styles/theme.ts: zinc, midnight, claude, ghostty and pure black), applied over NSGo's default theme while the app shows dark.
type DarkVariant struct {
	Name                                             string
	Swatch                                           core.Color
	Surface0, Surface1, Surface2, Surface3, Surface4 core.Color
	SurfaceSidebar, ForegroundMuted, ForegroundFaint core.Color
	Border, BorderAccent, Accent, AccentBright       core.Color
	// AccentFill is Accent as the fill of a pressed button, a checkbox and a switch: light enough for the dark text on it, deep enough for the switch's light knob.
	AccentFill, Destructive core.Color
}

// DarkVariants lists the variants in Paseo's THEME_OPTIONS order.
var DarkVariants = []DarkVariant{
	{
		Name: "zinc", Swatch: core.RGB(0x808080),
		Surface0: core.RGB(0x18181b), Surface1: core.RGB(0x1f1f22), Surface2: core.RGB(0x27272a), Surface3: core.RGB(0x3f3f46), Surface4: core.RGB(0x52525b),
		SurfaceSidebar: core.RGB(0x131316), ForegroundMuted: core.RGB(0xa1a1aa), ForegroundFaint: core.RGB(0x71717a),
		Border: core.RGB(0x27272a), BorderAccent: core.RGB(0x303036), Accent: core.RGB(0xe4e4e7), AccentBright: core.RGB(0xfafafa),
		AccentFill: core.RGB(0xe4e4e7), Destructive: core.RGB(0xc44a4a),
	},
	{
		Name: "midnight", Swatch: core.RGB(0x4a6ba8),
		Surface0: core.RGB(0x161820), Surface1: core.RGB(0x1c1e27), Surface2: core.RGB(0x252731), Surface3: core.RGB(0x3c3e4c), Surface4: core.RGB(0x535564),
		SurfaceSidebar: core.RGB(0x121420), ForegroundMuted: core.RGB(0x9a9db0), ForegroundFaint: core.RGB(0x6b6e82),
		Border: core.RGB(0x242636), BorderAccent: core.RGB(0x2e3040), Accent: core.RGB(0x3b6fcf), AccentBright: core.RGB(0x7eaaeb),
		AccentFill: core.RGB(0x5081d8), Destructive: core.RGB(0xc44a52),
	},
	{
		Name: "claude", Swatch: core.RGB(0xd97757),
		Surface0: core.RGB(0x1f1f1e), Surface1: core.RGB(0x262523), Surface2: core.RGB(0x2f2d2b), Surface3: core.RGB(0x4a4745), Surface4: core.RGB(0x605d5b),
		SurfaceSidebar: core.RGB(0x1a1918), ForegroundMuted: core.RGB(0xada9a5), ForegroundFaint: core.RGB(0x78746f),
		Border: core.RGB(0x2c2a27), BorderAccent: core.RGB(0x36332f), Accent: core.RGB(0xd97757), AccentBright: core.RGB(0xe89a7f),
		AccentFill: core.RGB(0xd97757), Destructive: core.RGB(0xcf513e),
	},
	{
		Name: "ghostty", Swatch: core.RGB(0x8caaee),
		Surface0: core.RGB(0x282c34), Surface1: core.RGB(0x2f333d), Surface2: core.RGB(0x383c48), Surface3: core.RGB(0x4a4f5e), Surface4: core.RGB(0x5b6175),
		SurfaceSidebar: core.RGB(0x21252d), ForegroundMuted: core.RGB(0xc8ccd8), ForegroundFaint: core.RGB(0xa0a4b2),
		Border: core.RGB(0x353a47), BorderAccent: core.RGB(0x3f4454), Accent: core.RGB(0x3570e0), AccentBright: core.RGB(0xb4d0fc),
		AccentFill: core.RGB(0x6494ea), Destructive: core.RGB(0xc44a55),
	},
	{
		Name: "pureBlack", Swatch: core.RGB(0x000000),
		Surface0: core.RGB(0x000000), Surface1: core.RGB(0x0a0a0a), Surface2: core.RGB(0x181818), Surface3: core.RGB(0x202020), Surface4: core.RGB(0x2d2d2d),
		SurfaceSidebar: core.RGB(0x000000), ForegroundMuted: core.RGB(0xa1a1aa), ForegroundFaint: core.RGB(0x71717a),
		Border: core.RGB(0x1c1c1c), BorderAccent: core.RGB(0x242424), Accent: core.RGB(0x20744a), AccentBright: core.RGB(0x7ccba0),
		AccentFill: core.RGB(0x31855a), Destructive: core.RGB(0xc44a4a),
	},
}

// sidebarRole names the palette color SidebarSurface reads when a variant sets one.
const sidebarRole = "kajiSidebar"

// VariantTheme returns the theme for a dark variant name, or nil for the default look.
func VariantTheme(name string) *core.Theme {
	var v *DarkVariant
	for i := range DarkVariants {
		if DarkVariants[i].Name == name {
			v = &DarkVariants[i]
		}
	}
	if v == nil {
		return nil
	}
	t := core.DefaultTheme()
	fg := core.RGB(0xfafafa)
	p := &t.Dark
	p.Background, p.Surface = v.Surface0, v.Surface0
	p.SurfaceHover, p.SurfacePressed = v.Surface2, v.Surface3
	p.Border = v.BorderAccent
	p.Text, p.TextMuted = fg, v.ForegroundMuted
	p.Accent, p.AccentText = v.AccentBright, v.Surface0
	p.AccentHover, p.AccentPressed = v.AccentBright, v.AccentFill
	p.Danger = v.Destructive
	p.Selection = v.Accent.Faded(0.28)
	p.Focus = v.AccentBright.Faded(0.8)
	p.Scrollbar = v.Surface4
	for role, c := range map[string]core.Color{
		"inset": v.Surface1, "raised": v.Surface2, "field": v.Surface1, "fieldBorder": v.BorderAccent,
		"line": v.Border, "faint": v.ForegroundFaint, "accentFill": v.AccentFill,
		"light": fg, "onLight": v.Surface0, "track": v.Surface3, "knob": fg, "down": v.Destructive,
		sidebarRole: v.SurfaceSidebar,
	} {
		p.SetColor(role, c)
	}
	return t
}

// CampusTheme applies the world's mineral and paper palette to every
// journal, sheet and native control. Explicit user themes still win.
func CampusTheme(variant string) *core.Theme {
	t := core.DefaultTheme().Clone()
	t.Radius = 12
	p := &t.Light
	p.Background, p.Surface = core.RGB(0xe4ddcc), core.RGB(0xfaf2db)
	p.SurfaceHover, p.SurfacePressed = core.RGB(0xe7dec1), core.RGB(0xd6e3cf)
	p.Border, p.Text, p.TextMuted = core.RGB(0xb6a377), core.RGB(0x172c43), core.RGB(0x526475)
	p.Accent, p.AccentText = core.RGB(0x006963), core.RGB(0xffffff)
	p.AccentHover, p.AccentPressed = core.RGB(0x005952), core.RGB(0x004947)
	p.Focus, p.Selection = core.RGB(0x13887a), core.RGB(0xcce9da)
	for role, c := range map[string]uint32{"inset": 0xefe5cc, "raised": 0xfff4db, "field": 0xfff8e9, "fieldBorder": 0xbcbca9, "line": 0xd6c6a0, "faint": 0x626f7c, "accentFill": 0x006963, sidebarRole: 0xe3d7ba} {
		p.SetColor(role, core.RGB(c))
	}
	if custom := VariantTheme(variant); custom != nil {
		t.Dark = custom.Dark
		return t
	}
	p = &t.Dark
	p.Background, p.Surface = core.RGB(0x091429), core.RGB(0x10243f)
	p.SurfaceHover, p.SurfacePressed = core.RGB(0x253f56), core.RGB(0x34516a)
	p.Border, p.Text, p.TextMuted = core.RGB(0x456582), core.RGB(0xfffae8), core.RGB(0xb9c6d2)
	p.Accent, p.AccentText = core.RGB(0xffda90), core.RGB(0x102039)
	p.AccentHover, p.AccentPressed = core.RGB(0xffe6b8), core.RGB(0xe6b976)
	p.Focus, p.Selection = core.RGB(0x81decf), core.RGB(0x24535e)
	for role, c := range map[string]uint32{"inset": 0x172e4b, "raised": 0x213c5c, "field": 0x0a1a31, "fieldBorder": 0x4a5e70, "line": 0x2c4a68, "faint": 0xa1afbd, "accentFill": 0xffda90, sidebarRole: 0x0a1a31} {
		p.SetColor(role, core.RGB(c))
	}
	return t
}

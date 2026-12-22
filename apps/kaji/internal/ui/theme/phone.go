package theme

import (
	"github.com/nsgo-dev/nsgo/core"
)

// The compact layout's roles past the ones NSGo's components read. DESIGN.md at the repository root describes the language and package phone holds its parts.
const (
	// PhoneAccentText is the accent as text, readable on the page.
	PhoneAccentText = "phoneAccentText"
	// PhoneWaiting is amber text, and PhoneWaitingFill a disc's fill.
	PhoneWaiting     = "phoneWaiting"
	PhoneWaitingFill = "phoneWaitingFill"
	// PhoneDisabled is a disabled control's label.
	PhoneDisabled = "phoneDisabled"
)

// PhoneTheme is the compact layout's look: neutral surfaces, hairlines and one accent, with amber, red and green for status alone. An explicit dark variant still wins.
func PhoneTheme(variant string) *core.Theme {
	t := core.DefaultTheme().Clone()
	t.Radius = 8
	fill := func(p *core.Palette, bg, sheet, surface, raised, line, strong, text, muted, faint, disabled, pressed, danger, warn, ok, accentText, waitingFill uint32) {
		p.Background, p.Surface = core.RGB(bg), core.RGB(sheet)
		p.SurfaceHover, p.SurfacePressed = core.RGB(surface), core.RGB(raised)
		p.Border, p.Text, p.TextMuted = core.RGB(strong), core.RGB(text), core.RGB(muted)
		p.Accent, p.AccentHover, p.AccentPressed, p.AccentText = core.RGB(0x5e6ad2), core.RGB(0x5e6ad2), core.RGB(pressed), core.RGB(0xffffff)
		p.Danger, p.Warning, p.Success = core.RGB(danger), core.RGB(warn), core.RGB(ok)
		p.Focus, p.Selection, p.Scrollbar = core.RGB(accentText), core.RGB(0x5e6ad2).Faded(.28), core.RGB(strong)
		for role, c := range map[string]uint32{
			"inset": surface, "raised": raised, "field": surface, "fieldBorder": line, "line": line, "faint": faint, "accentFill": 0x5e6ad2,
			"light": text, "onLight": bg, "track": raised, "knob": 0xffffff, "down": danger, sidebarRole: bg,
			PhoneAccentText: accentText, PhoneWaiting: warn, PhoneWaitingFill: waitingFill, PhoneDisabled: disabled,
		} {
			p.SetColor(role, core.RGB(c))
		}
	}
	fill(&t.Light, 0xffffff, 0xffffff, 0xf6f7f8, 0xeceef1, 0xe6e8eb, 0xcdd0d6, 0x0f1011, 0x454a53, 0x656a73, 0xa4a8b0, 0x525dc0, 0xc5372f, 0xa86400, 0x1c7f40, 0x4e59c4, 0xc97a00)
	fill(&t.Dark, 0x010102, 0x121315, 0x0f1011, 0x1d1e21, 0x1e2023, 0x36383e, 0xf7f8f8, 0xb9bec7, 0x8a8f98, 0x5a5d64, 0x525dc0, 0xf2706b, 0xf0a53a, 0x4cb364, 0x959ff5, 0xf0a53a)
	if custom := VariantTheme(variant); custom != nil {
		t.Dark = custom.Dark
	}
	return t
}

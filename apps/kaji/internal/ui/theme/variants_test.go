package theme

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// readable is the least contrast WCAG AA asks of text this small.
const readable = 4.5

// contrast is the WCAG contrast ratio of two opaque colors.
func contrast(a, b core.Color) float64 {
	luminance := func(c core.Color) float64 {
		channel := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*channel(uint8(c>>24)) + 0.7152*channel(uint8(c>>16)) + 0.0722*channel(uint8(c>>8))
	}
	la, lb := luminance(a), luminance(b)
	return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
}

// everyPalette is each palette the app can show: the desktop's and the phone's, light, default dark and every dark variant.
func everyPalette() map[string]core.Palette {
	desktop, phone := CampusTheme(""), PhoneTheme("")
	palettes := map[string]core.Palette{"desktop light": desktop.Light, "desktop dark": desktop.Dark, "phone light": phone.Light, "phone dark": phone.Dark}
	for _, v := range DarkVariants {
		palettes["desktop "+v.Name], palettes["phone "+v.Name] = CampusTheme(v.Name).Dark, PhoneTheme(v.Name).Dark
	}
	return palettes
}

// TestAccentTextIsReadable covers what NSGo's primary button, a badge, a checkbox and the send button draw: the accent's text on each of the accent's fills.
func TestAccentTextIsReadable(t *testing.T) {
	if got := contrast(core.RGB(0x000000), core.RGB(0xffffff)); math.Abs(got-21) > 0.01 {
		t.Fatalf("black on white is %.2f, want 21", got)
	}
	for name, p := range everyPalette() {
		fill, ok := p.Color("accentFill")
		if !ok {
			t.Fatalf("%s has no accent fill", name)
		}
		for on, c := range map[string]core.Color{"accent": p.Accent, "hovered accent": p.AccentHover, "pressed accent": p.AccentPressed, "accent fill": fill} {
			if got := contrast(p.AccentText, c); got < readable {
				t.Errorf("%s: text on the %s is %.2f, want %.1f", name, on, got, readable)
			}
		}
	}
}

// TestStatusTextIsReadable covers the status colors that are text and glyphs on each surface a row or a card lies on, and on the light sidebar's selected row: the dark ones are the dots' own, which reach 3.2 on the default dark selection, and the phone's selection is a tint over other colors.
func TestStatusTextIsReadable(t *testing.T) {
	quiet := core.RGB(0x123456)
	for name, p := range everyPalette() {
		dark := !strings.HasSuffix(name, " light")
		colors := map[string]core.Color{"added lines": TextSuccess(dark), "removed lines": TextDanger(dark)}
		for _, k := range state.AttentionKinds {
			if c := AttentionColor(k, dark, quiet); c != quiet {
				colors[fmt.Sprintf("attention kind %d", k)] = c
			}
		}
		surfaces := map[string]core.Color{"background": p.Background, "surface": p.Surface}
		for _, role := range []string{sidebarRole, "inset"} {
			surfaces[role], _ = p.Color(role)
		}
		if !dark && p.Selection&0xff == 0xff {
			surfaces["selected row"] = p.Selection
		}
		for what, c := range colors {
			for on, surface := range surfaces {
				if got := contrast(c, surface); got < readable {
					t.Errorf("%s: %s on the %s is %.2f, want %.1f", name, what, on, got, readable)
				}
			}
		}
	}
}

// TestQuietTextIsReadableOnTheOpenRow covers the muted text of the sidebar's open row, such as its branch and how long its turn has run, on the highlight as it lies on the desktop's sidebar.
func TestQuietTextIsReadableOnTheOpenRow(t *testing.T) {
	for name, p := range everyPalette() {
		if strings.HasPrefix(name, "phone ") {
			continue
		}
		sidebar, _ := p.Color(sidebarRole)
		if got := contrast(p.TextMuted, over(p.Selection, sidebar)); got < readable {
			t.Errorf("%s: muted text on the open row is %.2f, want %.1f", name, got, readable)
		}
	}
}

// over is what c looks like on the opaque color under it.
func over(c, under core.Color) core.Color {
	alpha := float64(c&0xff) / 255
	mix := func(shift int) uint32 {
		return uint32(math.Round(float64(uint8(c>>shift))*alpha + float64(uint8(under>>shift))*(1-alpha)))
	}
	return core.RGB(mix(24)<<16 | mix(16)<<8 | mix(8))
}

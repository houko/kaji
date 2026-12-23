// Package phone holds the parts every page of the compact layout is built from: its type, headers, rows, status badges, buttons and sheets. Lists on every page share one row and one text edge.
package phone

import (
	"unicode"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

const (
	// Inset is the page's side padding and TextEdge where a row's text and its hairline start.
	Inset    core.Points = 16
	TextEdge core.Points = 68
	// Target is the least height and width a finger gets.
	Target core.Points = 44
	// MaxWidth keeps a list readable on a tablet or a phone turned sideways.
	MaxWidth core.Points = 640

	avatarSize core.Points = 40
	radius     core.Points = 8
)

// The type of the compact layout.
var (
	TypeTitle    = core.Style{FontSize: 24, LineHeight: 28, FontWeight: ui.Semibold, LetterSpacing: -.5}
	TypePerson   = core.Style{FontSize: 22, LineHeight: 28, FontWeight: ui.Semibold, LetterSpacing: -.4}
	TypeNavTitle = core.Style{FontSize: 20, LineHeight: 26, FontWeight: ui.Semibold, LetterSpacing: -.3}
	TypeCompose  = core.Style{FontSize: 17, LineHeight: 24, LetterSpacing: -.2}
	TypeName     = core.Style{FontSize: 16, LineHeight: 22, FontWeight: ui.Semibold, LetterSpacing: -.2}
	TypeLabel    = core.Style{FontSize: 16, LineHeight: 22, LetterSpacing: -.2}
	TypeTask     = core.Style{FontSize: 16, LineHeight: 23, LetterSpacing: -.1}
	TypeBody     = core.Style{FontSize: 15, LineHeight: 21, LetterSpacing: -.1}
	TypeButton   = core.Style{FontSize: 15, LineHeight: 21, FontWeight: ui.Semibold, LetterSpacing: -.1}
	TypeScope    = core.Style{FontSize: 14, LineHeight: 20, LetterSpacing: -.1}
	TypeMeta     = core.Style{FontSize: 13, LineHeight: 18}
	TypeSection  = core.Style{FontSize: 13, LineHeight: 18, FontWeight: ui.Semibold}
	TypeTab      = core.Style{FontSize: 13, LineHeight: 16, FontWeight: ui.Medium, LetterSpacing: -.1}
	TypeMono     = core.Style{FontSize: 13, LineHeight: 19, FontFamily: ui.Mono}
	TypeMonoBox  = core.Style{FontSize: 14, LineHeight: 21, FontFamily: ui.Mono}
)

// Colors are the compact layout's colors: ui.Colors and the roles of theme.PhoneTheme, each of which falls back to the closest color of a theme that does not name it.
type Colors struct {
	ui.Colors
	cx *core.Scope
}

// ColorsOf returns the colors at cx, tracked where they are read.
func ColorsOf(cx *core.Scope) Colors { return Colors{Colors: ui.ColorsOf(cx), cx: cx} }

func (c Colors) role(name string, fallback func() core.Color) core.Color {
	if v, ok := c.cx.Palette().Colors[name]; ok {
		return v
	}
	return fallback()
}

// AccentText is the accent as text: a text action, a caret, a check mark.
func (c Colors) AccentText() core.Color { return c.role(theme.PhoneAccentText, c.Accent) }

// Waiting is amber text and WaitingFill a badge's amber disc.
func (c Colors) Waiting() core.Color     { return c.role(theme.PhoneWaiting, c.Warn) }
func (c Colors) WaitingFill() core.Color { return c.role(theme.PhoneWaitingFill, c.Warn) }

// Disabled is a disabled control's label.
func (c Colors) Disabled() core.Color { return c.role(theme.PhoneDisabled, c.Faint) }

// Label is a text that follows its content and color, cut after lines unless lines is 0.
func Label(text func() string, style core.Style, tint func() core.Color, lines int) core.Text {
	return core.Text{ContentFunc: text, Style: style, StyleFunc: theme.Colored(tint), MaxLines: lines}
}

// Initial is the letter an avatar shows for a name: its first, or its last character for a Chinese, Japanese or Korean name, whose first is the family's or a diminutive.
func Initial(name string) string {
	var first, last rune
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			continue
		}
		if first == 0 {
			first = r
		}
		last = r
	}
	if first == 0 {
		return ""
	}
	if unicode.In(first, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
		return string(last)
	}
	return string(unicode.ToUpper(first))
}

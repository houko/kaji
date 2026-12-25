// Package phone holds the parts every page of the compact layout is built from: its type, headers, rows, status badges, buttons and sheets. Lists on every page share one row and one text edge.
package phone

import (
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

const (
	// Inset is the page's side padding and TextEdge where a row's text and its hairline start.
	Inset    core.Points = 16
	TextEdge core.Points = 78
	// DeckInset is the side margin of the decision deck and the offline bar.
	DeckInset core.Points = 12
	// Target is the least height and width a finger gets.
	Target core.Points = 44
	// MaxWidth keeps a list readable on a tablet or a phone turned sideways.
	MaxWidth core.Points = 640

	// Corners, all of them continuous (Rounded).
	RadiusBox    core.Points = 10
	RadiusButton core.Points = 12
	RadiusCard   core.Points = 16
	RadiusDeck   core.Points = 18
	RadiusSheet  core.Points = 22

	// The sizes of an avatar.
	AvatarQueue  core.Points = 28
	AvatarOwner  core.Points = 32
	AvatarThread core.Points = 38
	AvatarDeck   core.Points = 44
	AvatarTeam   core.Points = 46
	AvatarRow    core.Points = 50
	AvatarStrip  core.Points = 58
	AvatarPage   core.Points = 96

	avatarSize = AvatarRow
	radius     = RadiusButton
	// LabelEdge is where the label of a row with an icon starts, and its hairline.
	LabelEdge core.Points = 50
)

// The type of the compact layout. Letters are never tightened, which Chinese, Japanese and Korean would suffer from first.
var (
	TypeTitle    = core.Style{FontSize: 28, LineHeight: 34, FontWeight: ui.Bold}
	TypePerson   = core.Style{FontSize: 24, LineHeight: 30, FontWeight: ui.Bold}
	TypeNavTitle = core.Style{FontSize: 17, LineHeight: 21, FontWeight: ui.Semibold}
	TypeName     = core.Style{FontSize: 17, LineHeight: 24, FontWeight: ui.Semibold}
	// TypeWork is what a person works on, after the name.
	TypeWork = core.Style{FontSize: 15, LineHeight: 24}
	// TypeReading is a session's text, TypeBubble the user's, TypeComposer the open composer's and TypeCompose a new conversation's.
	TypeReading  = core.Style{FontSize: 16, LineHeight: 25}
	TypeBubble   = core.Style{FontSize: 16, LineHeight: 23}
	TypeComposer = core.Style{FontSize: 17, LineHeight: 25}
	TypeCompose  = core.Style{FontSize: 18, LineHeight: 28}
	// TypeLabel is the label of a row in a card, a sheet or Settings.
	TypeLabel  = core.Style{FontSize: 16, LineHeight: 22}
	TypeTask   = core.Style{FontSize: 16, LineHeight: 23}
	TypeBody   = core.Style{FontSize: 15, LineHeight: 22}
	TypeButton = core.Style{FontSize: 16, LineHeight: 22, FontWeight: ui.Semibold}
	TypeScope  = core.Style{FontSize: 14, LineHeight: 18}
	// TypeKind is what a request asks for, under a name.
	TypeKind    = core.Style{FontSize: 14, LineHeight: 19, FontWeight: ui.Medium}
	TypeMeta    = core.Style{FontSize: 13, LineHeight: 18, FontVariant: core.FontTabularNums}
	TypeSection = core.Style{FontSize: 14, LineHeight: 20, FontWeight: ui.Semibold}
	TypeTab     = core.Style{FontSize: 12, LineHeight: 15, FontWeight: ui.Medium}
	// TypeMono is a diff's line, TypeMonoBox a command in its box, TypeMonoName a file's name and inline code, and TypeMonoLine a line number.
	TypeMono     = core.Style{FontSize: 13, LineHeight: 21, FontFamily: ui.Mono}
	TypeMonoBox  = core.Style{FontSize: 13.5, LineHeight: 21, FontFamily: ui.Mono}
	TypeMonoName = core.Style{FontSize: 14, LineHeight: 20, FontFamily: ui.Mono}
	TypeMonoLine = core.Style{FontSize: 12, LineHeight: 21, FontFamily: ui.Mono, FontVariant: core.FontTabularNums}
)

// Rounded is a continuous corner of r points.
func Rounded(r core.Points) core.Style {
	return core.Style{CornerRadius: r, BorderCurve: core.BorderCurveContinuous}
}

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

// AccentText is a text action, a caret and a check mark.
func (c Colors) AccentText() core.Color { return c.role(theme.PhoneAccentText, c.Accent) }

// Waiting is orange text and WaitingFill the fill of a dot or a count.
func (c Colors) Waiting() core.Color     { return c.role(theme.PhoneWaiting, c.Warn) }
func (c Colors) WaitingFill() core.Color { return c.role(theme.PhoneWaitingFill, c.Warn) }

// Unread is a new result's dot and time.
func (c Colors) Unread() core.Color { return c.role(theme.PhoneUnread, c.Info) }

// Disabled is a disabled control's label.
func (c Colors) Disabled() core.Color { return c.role(theme.PhoneDisabled, c.Faint) }

// Surface2 is inline code, a choice's chip, the offline bar and a comment, and Surface3 a progress track. Surface is a card's and a sheet's fill, Raised a secondary button's.
func (c Colors) Surface2() core.Color { return c.role(theme.PhoneSurface2, c.Inset) }
func (c Colors) Surface3() core.Color { return c.role(theme.PhoneSurface3, c.Track) }

// CodeFill is what a diff and a code block lie on, and CommandFill the box of a command in a card.
func (c Colors) CodeFill() core.Color    { return c.role(theme.PhoneCode, c.Inset) }
func (c Colors) CommandFill() core.Color { return c.role(theme.PhoneCommand, c.Inset) }

// ChipFill is the selected filter chip, TabFill the selected tab and BarFill the bar it floats in.
func (c Colors) ChipFill() core.Color { return c.role(theme.PhoneChip, c.Raised) }
func (c Colors) TabFill() core.Color  { return c.role(theme.PhoneTab, c.Raised) }
func (c Colors) BarFill() core.Color  { return c.role(theme.PhoneBar, c.Surface) }

// Mine is the user's own bubble and OnMine its text.
func (c Colors) Mine() core.Color   { return c.role(theme.PhoneMine, c.AccentFill) }
func (c Colors) OnMine() core.Color { return c.role(theme.PhoneOnMine, c.OnAccent) }

// AddFill, AddText, DelFill and DelText are a diff's lines and counts.
func (c Colors) AddFill() core.Color {
	return c.role(theme.PhoneAddFill, func() core.Color { return c.Up().Faded(.15) })
}
func (c Colors) AddText() core.Color { return c.role(theme.PhoneAddText, c.Up) }
func (c Colors) DelFill() core.Color {
	return c.role(theme.PhoneDelFill, func() core.Color { return c.Danger().Faded(.15) })
}
func (c Colors) DelText() core.Color { return c.role(theme.PhoneDelText, c.Danger) }

// Keyword, Literal, Comment and Function are the words of code.
func (c Colors) Keyword() core.Color  { return c.role(theme.PhoneKeyword, c.Text) }
func (c Colors) Literal() core.Color  { return c.role(theme.PhoneString, c.Text) }
func (c Colors) Comment() core.Color  { return c.role(theme.PhoneComment, c.Faint) }
func (c Colors) Function() core.Color { return c.role(theme.PhoneFunction, c.Text) }

// Label is a text that follows its content and color, cut after lines unless lines is 0.
func Label(text func() string, style core.Style, tint func() core.Color, lines int) core.Text {
	return core.Text{ContentFunc: text, Style: style, StyleFunc: theme.Colored(tint), MaxLines: lines}
}

var asciiInitials = [128]string{
	'0': "0", '1': "1", '2': "2", '3': "3", '4': "4", '5': "5", '6': "6", '7': "7", '8': "8", '9': "9",
	'A': "A", 'B': "B", 'C': "C", 'D': "D", 'E': "E", 'F': "F", 'G': "G", 'H': "H", 'I': "I", 'J': "J",
	'K': "K", 'L': "L", 'M': "M", 'N': "N", 'O': "O", 'P': "P", 'Q': "Q", 'R': "R", 'S': "S", 'T': "T",
	'U': "U", 'V': "V", 'W': "W", 'X': "X", 'Y': "Y", 'Z': "Z",
	'a': "A", 'b': "B", 'c': "C", 'd': "D", 'e': "E", 'f': "F", 'g': "G", 'h': "H", 'i': "I", 'j': "J",
	'k': "K", 'l': "L", 'm': "M", 'n': "N", 'o': "O", 'p': "P", 'q': "Q", 'r': "R", 's': "S", 't': "T",
	'u': "U", 'v': "V", 'w': "W", 'x': "X", 'y': "Y", 'z': "Z",
}

// isCommonCJKLetter reports whether r lies in the primary BMP CJK/Hiragana/Katakana/Hangul blocks (every rune in these blocks is a Unicode letter and in Han/Hiragana/Katakana/Hangul).
func isCommonCJKLetter(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || // CJK Unified Ideographs
		(r >= 0xAC00 && r <= 0xD7A3) || // Hangul Syllables
		(r >= 0x3041 && r <= 0x3096) || // Hiragana letters
		(r >= 0x30A1 && r <= 0x30FA) // Katakana letters
}

// Initial is the letter an avatar shows for a name: its first, or its last character for a Chinese, Japanese or Korean name, whose first is the family's or a diminutive.
func Initial(name string) string {
	for i := 0; i < len(name); {
		b := name[i]
		if b < utf8.RuneSelf {
			if s := asciiInitials[b]; s != "" {
				return s
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(name[i:])
		cjk := isCommonCJKLetter(r)
		if !cjk {
			if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
				i += size
				continue
			}
			cjk = unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
		}
		if cjk {
			// Scan backwards to find the last letter or number without walking the middle.
			for j := len(name); j > i; {
				if name[j-1] < utf8.RuneSelf {
					if asciiInitials[name[j-1]] != "" {
						return name[j-1 : j]
					}
					j--
					continue
				}
				lr, ls := utf8.DecodeLastRuneInString(name[:j])
				if isCommonCJKLetter(lr) || unicode.IsLetter(lr) || unicode.IsNumber(lr) {
					return name[j-ls : j]
				}
				j -= ls
			}
			return name[i : i+size]
		}
		up := unicode.ToUpper(r)
		if up == r {
			return name[i : i+size]
		}
		return string(up)
	}
	return ""
}

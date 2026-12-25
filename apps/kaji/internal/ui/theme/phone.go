package theme

import (
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

// The compact layout's roles past the ones NSGo's components read. DESIGN.md at the repository root describes the language and package phone holds its parts.
const (
	// PhoneAccentText is a text action and a check mark: the text's own color, as the ink is the only accent.
	PhoneAccentText = "phoneAccentText"
	// PhoneWaiting is orange text, and PhoneWaitingFill a dot's and a count's fill.
	PhoneWaiting     = "phoneWaiting"
	PhoneWaitingFill = "phoneWaitingFill"
	// PhoneDisabled is a disabled control's label where the control itself does not fade.
	PhoneDisabled = "phoneDisabled"

	// PhoneSurface2 is inline code, a choice's chip, the offline bar and a comment; PhoneSurface3 a progress track.
	PhoneSurface2 = "phoneSurface2"
	PhoneSurface3 = "phoneSurface3"
	// PhoneCode is the page a diff and a code block lie on, and PhoneCommand the box of a command in a card.
	PhoneCode    = "phoneCode"
	PhoneCommand = "phoneCommand"
	// PhoneChip is the selected filter chip and PhoneTab the selected tab.
	PhoneChip = "phoneChip"
	PhoneTab  = "phoneTab"
	// PhoneMine is the user's own bubble and PhoneOnMine its text.
	PhoneMine   = "phoneMine"
	PhoneOnMine = "phoneOnMine"
	// PhoneUnread is a new result's dot and time.
	PhoneUnread = "phoneUnread"
	// PhoneBar is the floating tab bar's fill.
	PhoneBar = "phoneBar"

	// The lines of a diff and the words of its code.
	PhoneAddFill  = "phoneAddFill"
	PhoneAddText  = "phoneAddText"
	PhoneDelFill  = "phoneDelFill"
	PhoneDelText  = "phoneDelText"
	PhoneKeyword  = "phoneKeyword"
	PhoneString   = "phoneString"
	PhoneComment  = "phoneComment"
	PhoneFunction = "phoneFunction"
)

// phoneTokens are the colors DESIGN.md names, for one appearance.
type phoneTokens struct {
	ground, surface1, surface2, surface3, button2, code, command, chip, tab uint32
	hairline, strong, text, muted, faint, disabled, knob                    uint32
	ink, onInk, inkPressed, mine, onMine                                    uint32
	waiting, waitingFill, failed, ok, unread                                uint32
	addFill, addText, delFill, delText                                      uint32
	keyword, str, comment, function                                         uint32
	bar                                                                     core.Color
}

var (
	phoneDark = phoneTokens{
		ground: 0x161412, surface1: 0x221F1C, surface2: 0x2E2A26, surface3: 0x3B3631, button2: 0x3B3631, code: 0x1C1917, command: 0x1C1917, chip: 0x2E2A26, tab: 0x3B3631,
		hairline: 0x2C2824, strong: 0x4A443D, text: 0xF6F1EA, muted: 0xBDB4A8, faint: 0x9E958A, disabled: 0x6B645B, knob: 0x8B8277,
		ink: 0xF5EFE6, onInk: 0x171411, inkPressed: 0xDDD5C9, mine: 0xF0E8DC, onMine: 0x1A1714,
		waiting: 0xFF8248, waitingFill: 0xFF6A2B, failed: 0xFF6F86, ok: 0x55CB93, unread: 0x74B6FF,
		addFill: 0x17301F, addText: 0x7FDCA6, delFill: 0x3A1C20, delText: 0xFF9AA8,
		keyword: 0xD9A6F2, str: 0xA8D59A, comment: 0x8B8277, function: 0x86BDF5,
		bar: core.RGB(0x2E2A26).Faded(.96),
	}
	phoneLight = phoneTokens{
		ground: 0xF4F0EA, surface1: 0xFFFFFF, surface2: 0xEAE4DB, surface3: 0xDED6CA, button2: 0xEDE7DD, code: 0xFBF9F6, command: 0xF4F0EA, chip: 0xFFFFFF, tab: 0xEAE4DB,
		hairline: 0xE6E0D6, strong: 0xCBC1B3, text: 0x171411, muted: 0x574F46, faint: 0x6F665B, disabled: 0xA29A8F, knob: 0xFFFFFF,
		ink: 0x171411, onInk: 0xFFFFFF, inkPressed: 0x38322C, mine: 0x24201C, onMine: 0xFBF7F1,
		waiting: 0xB93F00, waitingFill: 0xE85400, failed: 0xBE2340, ok: 0x0B7547, unread: 0x1A6BC0,
		addFill: 0xE2F4E6, addText: 0x0B7547, delFill: 0xFBE5E6, delText: 0xBE2340,
		keyword: 0x8A3FB0, str: 0x2F7A34, comment: 0x766D61, function: 0x1A5FA8,
		bar: core.RGB(0xFFFFFF).Faded(.97),
	}
)

func (k phoneTokens) fill(p *core.Palette) {
	p.Background, p.Surface = core.RGB(k.ground), core.RGB(k.surface1)
	p.SurfaceHover, p.SurfacePressed = core.RGB(k.surface2), core.RGB(k.surface3)
	p.Border, p.Text, p.TextMuted = core.RGB(k.strong), core.RGB(k.text), core.RGB(k.muted)
	p.Accent, p.AccentHover, p.AccentPressed, p.AccentText = core.RGB(k.ink), core.RGB(k.ink), core.RGB(k.inkPressed), core.RGB(k.onInk)
	p.Danger, p.Warning, p.Success = core.RGB(k.failed), core.RGB(k.waiting), core.RGB(k.ok)
	p.Focus, p.Selection, p.Scrollbar = core.RGB(k.unread), core.RGB(k.unread).Faded(.3), core.RGB(k.strong)
	p.SetColor("inset", core.RGB(k.surface2))
	p.SetColor("raised", core.RGB(k.button2))
	p.SetColor("field", core.RGB(k.surface1))
	p.SetColor("fieldBorder", core.RGB(k.strong))
	p.SetColor("line", core.RGB(k.hairline))
	p.SetColor("faint", core.RGB(k.faint))
	p.SetColor("accentFill", core.RGB(k.ink))
	p.SetColor("light", core.RGB(k.text))
	p.SetColor("onLight", core.RGB(k.ground))
	p.SetColor("track", core.RGB(k.surface3))
	p.SetColor("knob", core.RGB(k.knob))
	p.SetColor("down", core.RGB(k.failed))
	p.SetColor(sidebarRole, core.RGB(k.ground))
	p.SetColor(PhoneAccentText, core.RGB(k.text))
	p.SetColor(PhoneWaiting, core.RGB(k.waiting))
	p.SetColor(PhoneWaitingFill, core.RGB(k.waitingFill))
	p.SetColor(PhoneDisabled, core.RGB(k.disabled))
	p.SetColor(PhoneSurface2, core.RGB(k.surface2))
	p.SetColor(PhoneSurface3, core.RGB(k.surface3))
	p.SetColor(PhoneCode, core.RGB(k.code))
	p.SetColor(PhoneCommand, core.RGB(k.command))
	p.SetColor(PhoneChip, core.RGB(k.chip))
	p.SetColor(PhoneTab, core.RGB(k.tab))
	p.SetColor(PhoneMine, core.RGB(k.mine))
	p.SetColor(PhoneOnMine, core.RGB(k.onMine))
	p.SetColor(PhoneUnread, core.RGB(k.unread))
	p.SetColor(PhoneAddFill, core.RGB(k.addFill))
	p.SetColor(PhoneAddText, core.RGB(k.addText))
	p.SetColor(PhoneDelFill, core.RGB(k.delFill))
	p.SetColor(PhoneDelText, core.RGB(k.delText))
	p.SetColor(PhoneKeyword, core.RGB(k.keyword))
	p.SetColor(PhoneString, core.RGB(k.str))
	p.SetColor(PhoneComment, core.RGB(k.comment))
	p.SetColor(PhoneFunction, core.RGB(k.function))
	p.SetColor(PhoneBar, k.bar)
}

var (
	phoneThemesOnce sync.Once
	phoneBaseTheme  *core.Theme
	phoneCache      map[string]*core.Theme
)

func buildPhoneBase() *core.Theme {
	t := baseDefaultTheme().Clone()
	t.Radius = 12
	phoneLight.fill(&t.Light)
	phoneDark.fill(&t.Dark)
	return t
}

// PhoneTheme is the compact layout's look: warm neutral surfaces and an ink for the action that moves work forward, with orange, rose, green and blue for status alone. An explicit dark variant still wins.
func PhoneTheme(variant string) *core.Theme {
	phoneThemesOnce.Do(func() {
		phoneBaseTheme = buildPhoneBase()
		phoneCache = make(map[string]*core.Theme, len(DarkVariants))
		for i := range DarkVariants {
			name := DarkVariants[i].Name
			t := phoneBaseTheme.Clone()
			t.Dark = VariantTheme(name).Dark
			phoneCache[name] = t
		}
	})
	if t := phoneCache[variant]; t != nil {
		return t
	}
	return phoneBaseTheme
}

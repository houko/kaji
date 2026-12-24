package screens

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// settingsTell are the rows and sections whose second line says how things stand or what turning them on allows. The others' only explain, and a phone leaves that out.
var settingsTell = map[string]bool{
	"settings-daemon-keep-awake":         true,
	"settings-studio-specialists":        true,
	"settings-studio":                    true,
	"settings-remote-desktop-switch":     true,
	"settings-agent-computer-use-switch": true,
	"settings-live-approvals":            true,
}

// settingsTells reports whether the second line of the row whose control is id stays: besides settingsTell, a skill's and an agent's own option, whose names alone say little.
func settingsTells(id string) bool {
	return settingsTell[id] || strings.HasPrefix(id, "skills-bundle-toggle-") || strings.HasPrefix(id, "profile-option-")
}

// settingsQuiet are rows without a choice whose second line only explains.
var settingsQuiet = map[string]bool{
	"settings-daemon-running-work": true,
	"settings-pair":                true,
}

// settingsOpens are the buttons that open something, whose whole row does it on a phone.
var settingsOpens = map[string]bool{
	"settings-whats-new":        true,
	"settings-onboarding":       true,
	"settings-licenses":         true,
	"settings-daemon-logs":      true,
	"settings-open-diagnostics": true,
}

// settingsLook draws the forms of the settings pages as the phone's own: cards of rows with the kit's switch, and a page of check marks behind a choice.
func settingsLook(app *state.AppState) *motion.FormLook {
	return &motion.FormLook{
		Section:    settingsFormSection,
		Row:        func(cx *core.Scope, r motion.FormRow) core.Node { return settingsFormRow(cx, app, r) },
		Switch:     settingsFormSwitch,
		Choice:     func(cx *core.Scope, c motion.Choice) core.Node { return settingsFormChoice(cx, app, c) },
		Action:     settingsFormAction,
		IconButton: settingsFormIcon,
		Input:      settingsFormInput,
	}
}

// settingsBound is a text given fixed or as a function, nil when there is none.
func settingsBound(fixed string, of func() string) func() string {
	if of != nil {
		return of
	}
	if fixed == "" {
		return nil
	}
	return func() string { return fixed }
}

func settingsFormSection(cx *core.Scope, s motion.FormSection) core.Node {
	colors := phone.ColorsOf(cx)
	var kids []core.Node
	if title := settingsBound(s.Title, s.TitleFunc); title != nil {
		kids = append(kids, core.Show{When: func() bool { return title() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{Role: core.RoleHeader, ContentFunc: title, Style: phone.TypeSection.Merge(core.Style{Padding: core.Symmetric(0, phone.Inset), Margin: core.Edges{Bottom: 7}}), StyleFunc: theme.Colored(colors.Muted)}
		}})
	}
	rows := make([]core.Node, len(s.Children))
	for i, child := range s.Children {
		rows[i] = motion.Divided(child, func(row core.Node) core.Node {
			row, inset := settingsCardRow(row)
			return core.Group{row, phone.Hairline(cx, inset)}
		})
	}
	kids = append(kids, core.View{Style: core.Style{Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)).Merge(s.CardStyle), StyleFunc: func() core.Style {
		st := core.Style{Background: colors.Surface()}
		if s.CardStyleFunc != nil {
			st = st.Merge(s.CardStyleFunc())
		}
		return st
	}, Children: rows})
	if foot := settingsBound(s.Footer, s.FooterFunc); foot != nil && settingsTell[s.TestID] {
		kids = append(kids, core.Show{When: func() bool { return foot() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(foot, phone.TypeMeta.Merge(core.Style{Padding: core.Edges{Top: 7, Left: phone.Inset, Right: phone.Inset}}), colors.Muted, 0)
		}})
	}
	return core.View{TestID: s.TestID, Style: core.Style{MinWidth: core.Pt(0)}.Merge(s.Style), Children: kids}
}

// settingsCard is phone.Card with each hairline from where the text of its own row starts, for rows that have no icon.
func settingsCard(cx *core.Scope, rows ...core.Node) core.Node {
	for i, row := range rows {
		rows[i] = motion.Divided(row, func(row core.Node) core.Node {
			_, inset := settingsCardRow(row)
			return core.Group{row, phone.Hairline(cx, inset)}
		})
	}
	return core.View{Style: core.Style{Margin: core.Symmetric(0, phone.Inset), Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(phone.ColorsOf(cx).Surface), Children: rows}
}

// settingsCardRow is a card's row with its sides on the card's text edge, whatever padding a row that is not a FormRow gives itself, and where the hairline under it starts. A settings item wraps its row in a View of its own.
func settingsCardRow(node core.Node) (core.Node, core.Points) {
	switch n := node.(type) {
	case motion.FormRow:
		if n.Icon != nil || n.Leading != nil {
			return n, phone.LabelEdge
		}
	case settingsLine:
		return n, n.Edge()
	case motion.Button:
		n.Style.Padding.Left, n.Style.Padding.Right, n.Style.CornerRadius = phone.Inset, phone.Inset, 0
		return n, phone.Inset
	case core.View:
		if pad := &n.Style.Padding; *pad != (core.Edges{}) {
			pad.Left, pad.Right = phone.Inset, phone.Inset
			if n.Style.JustifyContent == core.JustifyEnd {
				// A form's buttons, which a narrow page has no room for in one line.
				n.Style.Wrap = core.Wrap
			}
			return n, phone.Inset
		}
		if len(n.Children) == 1 {
			child, inset := settingsCardRow(n.Children[0])
			n.Children = []core.Node{child}
			return n, inset
		}
		n.Style.Padding = core.Symmetric(10, phone.Inset)
		return n, phone.Inset
	case base.Button:
		return n, phone.LabelEdge
	case core.Text, motion.Input, motion.Action:
		return core.View{Style: core.Style{Padding: core.Symmetric(10, phone.Inset)}, Children: []core.Node{n}}, phone.Inset
	}
	return node, phone.Inset
}

func settingsFormRow(cx *core.Scope, app *state.AppState, r motion.FormRow) core.Node {
	title, detail := settingsBound(r.Title, r.TitleFunc), settingsBound(r.Detail, r.DetailFunc)
	if title == nil {
		title = func() string { return "" }
	}
	row := settingsLine{TestID: r.TestID, Leading: r.Leading, Icon: r.Icon, Title: title, Value: r.Value, Checked: r.Checked, OnPress: r.OnPress, Disabled: r.Disabled, Danger: r.Variant == ui.FormRowDanger, Accent: r.Variant == ui.FormRowAccent || strings.HasSuffix(r.TestID, "-add"), Mono: r.TitleStyle.FontFamily == ui.Mono, Lines: r.TitleMaxLines, Label: settingsBound(r.Label, r.LabelFunc)}
	row.Push = r.Variant == ui.FormRowDefault && !row.Accent && r.Checked == nil && r.Role != core.RoleRadio
	if r.Role == core.RoleRadio {
		row.Role = r.Role
	}
	if r.Below != nil {
		row.Below = append(row.Below, r.Below)
	}
	if settingsQuiet[r.TestID] {
		detail = nil
	}
	control := r.Control
	// A lone control in a View only has its width from it.
	if v, ok := control.(core.View); ok && len(v.Children) == 1 {
		if _, ok := motion.ChoiceOf(v.Children[0]); ok {
			control = v.Children[0]
		} else if in, ok := v.Children[0].(motion.Input); ok {
			control = in
		} else if show, ok := v.Children[0].(core.Show); ok && v.TestID == "" {
			control = show
		}
	}
	wrap := ""
	// beside follows a choice, whose row opens its page.
	var beside []core.Node
	if v, ok := control.(core.View); ok && len(v.Children) > 1 {
		if _, ok := motion.ChoiceOf(v.Children[0]); ok {
			control, beside = v.Children[0], v.Children[1:]
		}
	}
	switch c := control.(type) {
	case nil:
	case motion.Under:
		row.Below = append(row.Below, c.Node)
	case motion.Input:
		c.Style.Width, c.Style.MaxWidth = core.Pct(100), core.Length{}
		if own := c.StyleFunc; own != nil {
			// The width a field asks for is that beside a title.
			c.StyleFunc = func() core.Style {
				s := own()
				s.Width = core.Length{}
				return s
			}
		}
		row.Below = append(row.Below, c)
	case ui.Slider:
		c.Style.Width = core.Pct(100)
		row.Below = append(row.Below, c)
	case core.Show:
		// What a row can do under a condition takes the place of its value.
		row.End, _ = core.WrapRegion(c, func(cx *core.Scope, built core.Node) core.Node {
			if b, ok := built.(motion.Action); ok {
				if text := settingsBound(b.Text, b.TextFunc); text != nil {
					return settingsTextAction(cx, b, text)
				}
			}
			return built
		})
		row.Push = false
	case motion.Switch:
		if !settingsTells(c.TestID) {
			detail = nil
		}
		if c.Label == "" && c.LabelFunc == nil {
			c.LabelFunc = title
		}
		row.End = c
	case motion.Action:
		text := settingsBound(c.Text, c.TextFunc)
		if r.Title == "" && r.TitleFunc == nil && text != nil {
			// The row is the button.
			wrap, row.TestID, row.Title, row.Icon, row.OnPress = r.TestID, c.TestID, text, c.Icon, c.OnPress
			row.Accent, row.Push = true, false
			row.Disabled = func() bool { return c.Disabled != nil && c.Disabled() || c.Busy != nil && c.Busy() }
			break
		}
		if settingsOpens[c.TestID] && r.OnPress == nil {
			wrap, row.TestID, row.OnPress, row.Disabled, row.Push = r.TestID, c.TestID, c.OnPress, c.Disabled, true
			break
		}
		if text == nil {
			row.End = c
			break
		}
		row.End = settingsTextAction(cx, c, text)
		if r.Value != nil {
			// A value has no room between a text and its button.
			row.Value, detail = nil, settingsJoined(r.Value, detail)
		}
	case core.View:
		// Several controls have no room beside a text, but a row that opens something only marks how things stand there.
		if len(c.Children) > 1 && r.OnPress == nil {
			if r.Value != nil {
				row.Value, detail = nil, settingsJoined(r.Value, detail)
			}
			c.Style.Wrap, c.Style.JustifyContent, c.Style.AlignItems = core.Wrap, core.JustifyStart, core.AlignCenter
			row.Below = append(row.Below, c)
		} else {
			row.End = c
		}
	default:
		choice, ok := motion.ChoiceOf(c)
		if !ok {
			row.End = c
			break
		}
		if !settingsTells(choice.TestID) {
			detail = nil
		}
		if choice.TestID == "" {
			choice.TestID = r.TestID + "-choice"
		}
		choice.Label = title
		wrap, row.TestID, row.Value, row.Disabled, row.Push = r.TestID, choice.TestID, choice.Text, choice.Disabled, true
		row.OnPress = settingsOpenChoice(cx, app, choice)
	}
	if sw, ok := control.(motion.Switch); ok && strings.HasPrefix(sw.TestID, "skills-bundle-toggle-") {
		row.DetailLines = 2
	} else if _, ok := control.(motion.Badge); ok {
		row.DetailLines = 2
	}
	row.Detail = detail
	if len(beside) > 0 {
		return core.View{TestID: wrap, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 4}}, Children: append([]core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{row}},
		}, beside...)}
	}
	if wrap != "" {
		return core.View{TestID: wrap, Children: []core.Node{row}}
	}
	return row
}

// settingsJoined is a row's value and its second line as one.
func settingsJoined(value, detail func() string) func() string {
	return func() string {
		v := value()
		if detail == nil {
			return v
		}
		if d := detail(); v != "" && d != "" {
			return v + " · " + d
		} else if v == "" {
			return d
		}
		return v
	}
}

// settingsPlain is a text that explains the control beside it, which only a wide page has room to say.
func settingsPlain(cx *core.Scope, text core.Node) core.Node {
	if motion.Look.Use(cx) != nil {
		return core.Group{}
	}
	return text
}

// settingsTextAction is a row's button as its text alone, in the accent's color or in red.
func settingsTextAction(cx *core.Scope, b motion.Action, text func() string) core.Node {
	colors := phone.ColorsOf(cx)
	off := func() bool { return b.Disabled != nil && b.Disabled() }
	busy := func() bool { return b.Busy != nil && b.Busy() }
	tint := func() core.Color {
		switch {
		case off():
			return colors.Disabled()
		case b.Variant == ui.ButtonDanger:
			return colors.Danger()
		}
		return colors.AccentText()
	}
	return base.Button{Ref: b.Ref, TestID: b.TestID, LabelFunc: text, Disabled: b.Disabled, Busy: b.Busy, OnPress: func(core.PressEvent) {
		if b.OnPress != nil && !core.Untracked(cx, busy) {
			b.OnPress()
		}
	},
		Style: core.Style{MinHeight: core.Pt(phone.Target), MinWidth: core.Pt(phone.Target), Margin: core.Symmetric(-6, 0), JustifyContent: core.JustifyCenter, AlignItems: core.AlignEnd},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(2)}
		},
		Children: []core.Node{core.Show{When: busy, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: tint} }, Else: func(*core.Scope) core.Node {
			return phone.Label(text, phone.TypeBody.Merge(core.Style{FontWeight: ui.Medium, TextAlign: core.TextAlignRight}), tint, 2)
		}}}}
}

// settingsLine is a row of a settings card. Its title takes as many lines as it needs, as the phone's own settings do, and what stands at its end keeps to its half.
type settingsLine struct {
	TestID        string
	Icon          phone.Icon
	Leading       core.Node
	Title, Detail func() string
	// Label names the row for assistive technology, its title and value when nil.
	Label  func() string
	Value  func() string
	End    core.Node
	Below  []core.Node
	Push   bool
	Danger bool
	Accent bool
	// Mono is for a title nobody reads as words, and Lines cuts one off, zero for none.
	Mono  bool
	Lines int
	// DetailLines cuts the second line off, zero for none: a skill describes itself in a paragraph meant for agents.
	DetailLines int
	// Checked marks the current one of several.
	Checked  func() bool
	Disabled func() bool
	Role     core.Role
	OnPress  func()
}

// Edge is where the row's text starts.
func (l settingsLine) Edge() core.Points {
	if l.Icon != nil || l.Leading != nil {
		return phone.LabelEdge
	}
	return phone.Inset
}

func (l settingsLine) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	off := func() bool { return l.Disabled != nil && l.Disabled() }
	tint := func() core.Color {
		switch {
		case off():
			return colors.Disabled()
		case l.Danger:
			return colors.Danger()
		case l.Accent:
			return colors.AccentText()
		}
		return colors.Text()
	}
	var kids []core.Node
	slot := core.Style{Width: core.Pt(21), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}
	switch {
	case l.Leading != nil:
		kids = append(kids, core.View{Style: slot, Children: []core.Node{l.Leading}})
	case l.Icon != nil:
		kids = append(kids, core.View{Style: slot, Children: []core.Node{theme.IconOf(l.Icon, 21, func() core.Color {
			if off() || l.Danger || l.Accent {
				return tint()
			}
			return colors.Muted()
		})}})
	}
	face := phone.TypeLabel
	if l.Mono {
		face = face.Merge(core.Style{FontFamily: ui.Mono, FontSize: 14})
	}
	texts := []core.Node{phone.Label(l.Title, face, tint, l.Lines)}
	// Large text leaves a title and its value no room beside each other.
	stacked := func() bool { return cx.Env().FontScale() >= 1.3 }
	if l.Value != nil {
		texts = append(texts, core.Show{When: func() bool { return stacked() && l.Value() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(l.Value, phone.TypeBody, colors.Faint, 0) }})
	}
	if l.Detail != nil {
		texts = append(texts, core.Show{When: func() bool { return l.Detail() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(l.Detail, phone.TypeMeta, colors.Faint, l.DetailLines) }})
	}
	kids = append(kids, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 1}, Children: texts})
	if l.Value != nil {
		kids = append(kids, core.Show{When: func() bool { return !stacked() }, Then: func(*core.Scope) core.Node {
			return phone.Label(l.Value, phone.TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pct(50), TextAlign: core.TextAlignRight}), colors.Faint, 2)
		}})
	}
	if l.End != nil {
		kids = append(kids, core.View{Style: core.Style{FlexShrink: core.Shrink(1), MaxWidth: core.Pct(50), AlignItems: core.AlignEnd}, Children: []core.Node{l.End}})
	}
	if l.Checked != nil {
		kids = append(kids, core.Show{When: l.Checked, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, colors.AccentText) }})
	}
	if l.Push && l.OnPress != nil {
		kids = append(kids, phone.Push(cx))
	}
	style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Symmetric(8, phone.Inset)}
	label := l.Label
	if label == nil {
		label = func() string {
			if l.Value != nil {
				if v := l.Value(); v != "" {
					return l.Title() + ", " + v
				}
			}
			return l.Title()
		}
	}
	id := l.TestID
	if len(l.Below) > 0 {
		id = ""
	}
	var head core.Node
	switch {
	case l.OnPress == nil:
		head = core.View{TestID: id, Style: style, Children: kids}
	case l.Role == core.RoleRadio:
		head = base.Radio{TestID: id, LabelFunc: label, Checked: l.Checked, Disabled: l.Disabled, OnChange: func(bool) { l.OnPress() }, Style: style, StyleFunc: settingsPressed(cx), Children: kids}
	default:
		head = base.Button{TestID: id, LabelFunc: label, Selected: l.Checked, Disabled: l.Disabled, OnPress: func(core.PressEvent) { l.OnPress() }, Style: style, StyleFunc: settingsPressed(cx), Children: kids}
	}
	if len(l.Below) == 0 {
		return head
	}
	return core.View{TestID: l.TestID, Children: []core.Node{head, core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Left: l.Edge(), Right: phone.Inset, Bottom: 10}}, Children: l.Below}}}
}

// settingsPress is a surface that opens something, in the pressed color of a card's row.
func settingsPress(cx *core.Scope, id string, label func() string, style core.Style, press func(), children ...core.Node) core.Node {
	return base.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() }, Style: style, StyleFunc: settingsPressed(cx), Children: children}
}

func settingsPressed(cx *core.Scope) func() core.Style {
	inset := phone.ColorsOf(cx).Inset
	return func() core.Style {
		return core.Style{Active: &core.Style{Background: inset()}, FocusVisible: ui.FocusRing(-2)}
	}
}

func settingsFormSwitch(cx *core.Scope, s motion.Switch) core.Node {
	return phone.Switch{TestID: s.TestID, Label: settingsBound(s.Label, s.LabelFunc), Checked: s.Checked, Disabled: s.Disabled, OnChange: s.OnChange}
}

func settingsFormIcon(cx *core.Scope, b motion.IconButton) core.Node {
	return phone.IconButton{TestID: b.TestID, Icon: b.Icon, Size: 20, Label: settingsBound(b.Label, b.LabelFunc), Tint: b.Tint, Disabled: b.Disabled, OnPress: func() {
		if b.OnPress != nil {
			b.OnPress()
		}
	}}
}

// settingsFormAction is a button in a page, in a finger's height and on a fill of its own.
func settingsFormAction(_ *core.Scope, b motion.Action) ui.Button {
	b.Style = b.Style.Merge(phone.Rounded(phone.RadiusButton)).Merge(core.Style{MinHeight: core.Pt(phone.Target), MinWidth: core.Pt(phone.Target), MaxWidth: core.Pct(100)})
	b.Size = ui.SizeDefault
	b.TextStyle = phone.TypeBody.Merge(core.Style{FontWeight: ui.Medium, FlexShrink: core.Shrink(1), TextAlign: core.TextAlignCenter}).Merge(core.Style{Color: b.TextStyle.Color})
	if b.Variant == ui.ButtonOutline {
		b.Variant = ui.ButtonSecondary
	}
	return ui.Button(b)
}

func settingsFormInput(_ *core.Scope, in motion.Input) ui.Input {
	size := core.Points(16)
	if in.Style.FontFamily == ui.Mono {
		size = 14
	}
	in.Style = in.Style.Merge(phone.Rounded(phone.RadiusButton)).Merge(core.Style{MinHeight: core.Pt(phone.Target), FontSize: size, MaxWidth: core.Pct(100)})
	return ui.Input(in)
}

// settingsFormChoice is a choice that stands by itself, as a field that opens its page.
func settingsFormChoice(cx *core.Scope, app *state.AppState, c motion.Choice) core.Node {
	colors := phone.ColorsOf(cx)
	off := func() bool { return c.Disabled != nil && c.Disabled() }
	if c.TestID == "" {
		return core.View{}
	}
	return base.Button{TestID: c.TestID, Disabled: c.Disabled, LabelFunc: func() string {
		if label := c.Label(); label != c.Text() {
			return label + ", " + c.Text()
		}
		return c.Text()
	}, OnPress: func(core.PressEvent) { settingsOpenChoice(cx, app, c)() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), MinWidth: core.Pt(120), FlexShrink: core.Shrink(1), Padding: core.Symmetric(8, 12)}.Merge(phone.Rounded(phone.RadiusButton)),
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface2(), Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(2)}
		},
		Children: []core.Node{
			phone.Label(c.Text, phone.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), func() core.Color {
				if off() || c.Unset() {
					return colors.Faint()
				}
				return colors.Text()
			}, 1),
			phone.Push(cx),
		}}
}

// settingsChoiceKey names an open choice: the page of its check marks is pushed over the page that holds it, and finds it here.
type settingsChoiceKey struct {
	app *state.AppState
	id  string
}

var settingsChoices sync.Map

// settingsChoicePage is the prefix of the ids of PhoneSettingsDetail that show a choice.
const settingsChoicePage = "choice:"

// settingsOpenChoice opens the page of c, whose id has to be unique on the pages under it.
func settingsOpenChoice(cx *core.Scope, app *state.AppState, c motion.Choice) func() {
	key := settingsChoiceKey{app, c.TestID}
	cx.Cleanup(func() { settingsChoices.Delete(key) })
	return func() {
		settingsChoices.Store(key, c)
		app.Shell.OpenPhoneDetail(state.PhoneSettingsDetail, settingsChoicePage+c.TestID)
	}
}

// settingsChoiceScreen lists what a setting can be, with a check mark on what it is. A tap picks and goes back, unless several can be chosen.
func settingsChoiceScreen(cx *core.Scope, app *state.AppState, id string) core.Node {
	back := phone.Back(cx, app)
	held, ok := settingsChoices.Load(settingsChoiceKey{app, id})
	if !ok {
		return phone.PageHeader(cx, func() string { return "" }, back, nil)
	}
	c := held.(motion.Choice)
	query := core.NewSignal(cx, "")
	// The options stay in the groups they come in, in their order.
	type group struct {
		name    string
		options []motion.ChoiceOption
	}
	groups := core.NewMemoFunc(cx, func() []group {
		var out []group
		for _, o := range c.Options() {
			if !settingsMatches(o.Label+" "+o.Group, query.Get()) {
				continue
			}
			if len(out) == 0 || out[len(out)-1].name != o.Group {
				out = append(out, group{name: o.Group})
			}
			last := &out[len(out)-1]
			last.options = append(last.options, o)
		}
		return out
	}, nil)
	kids := []core.Node{phone.PageHeader(cx, c.Label, back, nil)}
	if c.Searchable || len(core.Untracked(cx, c.Options)) > 12 {
		kids = append(kids, settingsSearchField(cx, id+"-search", query.Get, query.Set, false))
	}
	list := []core.Node{core.View{Style: core.Style{Height: core.Pt(8)}}}
	if c.Clear != nil {
		list = append(list, core.Show{When: func() bool { return query.Get() == "" }, Then: func(cx *core.Scope) core.Node {
			return settingsCard(cx, settingsLine{TestID: id + "-clear", Title: c.Placeholder, Checked: c.Unset, OnPress: func() {
				if !core.Untracked(cx, c.Unset) {
					cx.PlayHaptic(core.HapticSelection)
					c.Clear()
				}
				back()
			}})
		}})
	}
	list = append(list, core.Each(groups.Get, func(g group) string { return g.name + "\x00" + g.options[0].Label }, func(cx *core.Scope, item func() group, _ func() int) core.Node {
		var kids core.Group
		if item().name != "" {
			kids = append(kids, phone.CardTitle(cx, func() string { return item().name }))
		} else if c.Clear != nil {
			kids = append(kids, core.View{Style: core.Style{Height: core.Pt(12)}})
		}
		return append(kids, settingsCard(cx, core.Each(func() []motion.ChoiceOption { return item().options }, func(o motion.ChoiceOption) string { return o.TestID + "\x00" + o.Label }, func(cx *core.Scope, option func() motion.ChoiceOption, index func() int) core.Node {
			o := option()
			return settingsLine{TestID: o.TestID, Icon: o.Icon, Leading: o.Leading, Title: func() string { return option().Label }, Checked: func() bool { return option().Chosen }, Disabled: func() bool { return option().Disabled }, OnPress: func() {
				cx.PlayHaptic(core.HapticSelection)
				option().Pick()
				if !c.Multiple {
					back()
				}
			}}
		})))
	}))
	return core.View{TestID: "settings-choice", Style: phone.Fill, Children: append(kids, phone.Column("settings-choice-list", list...))}
}

// settingsMatches reports whether every word of query is in text.
func settingsMatches(text, query string) bool {
	text = strings.ToLower(text)
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

// settingsSearchField narrows the list under it.
func settingsSearchField(cx *core.Scope, id string, value func() string, set func(string), focus bool) core.Node {
	hint := func() string { return locales.SidebarSearch(cx) }
	return core.View{Style: core.Style{Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 8}, FlexShrink: core.NoShrink, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter}, Children: []core.Node{
		ui.Input{TestID: id, Value: value, OnChange: set, PlaceholderFunc: hint, LabelFunc: hint, AutoFocus: focus, Style: core.Style{MinHeight: core.Pt(phone.Target), FontSize: 16}.Merge(phone.Rounded(phone.RadiusButton))},
	}}
}

// settingsSkillsRow opens the skills a profile can carry, with a check mark on those in names.
func settingsSkillsRow(cx *core.Scope, app *state.AppState, names *core.Signal[[]string]) core.Node {
	title := func() string { return locales.SkillsTitle(cx) }
	count := func() string {
		if n := len(names.Get()); n > 0 {
			return strconv.Itoa(n)
		}
		return ""
	}
	choice := motion.Choice{TestID: "profile-skills", Label: title, Text: count, Searchable: true, Multiple: true, Options: func() []motion.ChoiceOption {
		var out []motion.ChoiceOption
		chosen := names.Get()
		for _, sk := range app.Skills.Get() {
			out = append(out, motion.ChoiceOption{TestID: "profile-skill-" + sk.Name, Label: sk.Name, Chosen: slices.Contains(chosen, sk.Name), Pick: func() {
				now := slices.Clone(names.GetUntracked())
				if i := slices.Index(now, sk.Name); i >= 0 {
					names.Set(slices.Delete(now, i, i+1))
				} else {
					names.Set(append(now, sk.Name))
				}
			}})
		}
		return out
	}}
	return settingsLine{TestID: choice.TestID, Title: title, Value: count, Push: true, OnPress: settingsOpenChoice(cx, app, choice)}
}

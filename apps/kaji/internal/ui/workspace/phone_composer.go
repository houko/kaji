package workspace

import (
	"cmp"
	"encoding/base64"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	composerLine core.Points = 25
	// composerField is the field's height at rest, and composerThumb an attachment's.
	composerField core.Points = 46
	composerThumb core.Points = 52
	// composerChrome is what the open composer takes besides its text and its attachments, and threadHead the header over the conversation.
	composerChrome core.Points = 86
	threadHead     core.Points = 58
)

// composerTextMax is the most the composer's text gets of a page: two fifths of what the keyboard leaves, and never so much that the transcript keeps less than a third.
func composerTextMax(free, top core.Points, attachments bool) core.Points {
	chrome := composerChrome
	if attachments {
		chrome += composerThumb + 8
	}
	return max(2*composerLine, min(free*2/5, free*2/3-top-threadHead-chrome))
}

// phoneComposer writes to the session on screen: a field at the page's foot, which opens into a card with the send's options as the user writes.
type phoneComposer struct {
	t      *phoneThread
	editor *core.Ref
	recall chatview.Recall
	// text is the height of the draft.
	text    *core.Signal[core.Points]
	focused *core.Signal[bool]
	// tools is the room the open composer has for its choices.
	tools *core.Signal[core.Points]
	// steer sends into the running turn instead of after it.
	steer *core.Signal[bool]
	// whole waits for the word the keyboard composes before the draft goes.
	whole phone.WholeDraft
	// Each is a sheet: what to add, how to send, and what else to do with the draft.
	adding, choosing, more, later *core.Signal[bool]
}

func newPhoneComposer(cx *core.Scope, t *phoneThread) *phoneComposer {
	sheet := func() *core.Signal[bool] { return core.NewSignal(cx, false) }
	return &phoneComposer{t: t, editor: &core.Ref{}, text: core.NewSignal(cx, composerLine), tools: core.NewSignal(cx, core.Points(0)), focused: sheet(), steer: sheet(), adding: sheet(), choosing: sheet(), more: sheet(), later: sheet()}
}

func (c *phoneComposer) blur() {
	if c.editor.HoldsFocus() {
		c.editor.Blur()
	}
}

// filled reports whether there is something to send, and open whether the composer shows its options (tracked).
func (c *phoneComposer) filled() bool {
	app := c.t.app
	return strings.TrimSpace(app.ComposerDraft.Get()) != "" || c.carries()
}

// carries reports whether the message has attachments, also those still on their way (tracked).
func (c *phoneComposer) carries() bool {
	app := c.t.app
	return len(app.PendingAttachments.Get()) > 0 || len(app.Chat.Uploads()) > 0
}

// holds reports whether Send has to wait (tracked).
func (c *phoneComposer) holds() bool {
	app := c.t.app
	return app.SelectedSessionMoved() || len(app.Chat.Uploads()) > 0
}

func (c *phoneComposer) open() bool { return c.focused.Get() || c.filled() }

// steers reports whether Send goes into the running turn (tracked). A message with attachments waits for its end, as a steer carries text alone.
func (c *phoneComposer) steers() bool {
	return c.steer.Get() && len(c.t.app.PendingAttachments.Get()) == 0
}

// denies is the permission Send says no to, with the text as the reason: the request on screen, when it is one of the session the composer writes to (tracked).
func (c *phoneComposer) denies() (state.SlotCard, bool) {
	app := c.t.app
	all := app.Control.Requests()
	if len(all) == 0 || all[0].Kind != state.ControlPermission || all[0].Card.HostID != "" || all[0].Card.Session.ID != app.SelectedSessionID.Get() {
		return state.SlotCard{}, false
	}
	_, held := app.Control.Held(all[0].Key)
	return all[0].Card, !held
}

// deliver sends the draft with the word the keyboard still composes.
func (c *phoneComposer) deliver(cx *core.Scope) { c.whole.Take(c.editor, func() { c.send(cx) }) }

func (c *phoneComposer) send(cx *core.Scope) {
	app := c.t.app
	draft := app.ComposerDraft.GetUntracked()
	if text := strings.TrimSpace(draft); text != "" && !strings.HasPrefix(text, "/") {
		var card state.SlotCard
		var denies bool
		cx.Untrack(func() { card, denies = c.denies() })
		if denies {
			// A stale decision must never fall through to sending the reason as a prompt.
			if app.DecidePermission(card, protocol.PermissionDeny, text) {
				app.ComposerDraft.Set("")
			}
			return
		}
	}
	cx.PlayHaptic(core.HapticLight)
	c.t.conv.JumpToLatest()
	if core.Untracked(cx, c.steers) {
		app.SendPromptAlternate(draft)
	} else {
		app.SendPrompt(draft)
	}
}

// follow wires the composer to what goes on around it: who hands it the keyboard, what takes it away, and what its lists need.
func (c *phoneComposer) follow(cx *core.Scope) {
	app := c.t.app
	cx.Cleanup(app.EndDictation)
	cx.Effect(func() {
		if app.Shell.FocusComposer.Get() {
			cx.Untrack(func() {
				app.Shell.FocusComposer.Set(false)
				c.editor.Focus()
			})
		}
	})
	focusJoinedDraft(cx, app, state.ChatPaneMain, c.editor, app.ComposerDraft.Get)
	// A page over the conversation takes the keyboard from it.
	cx.Effect(func() {
		if !c.t.onTop() || app.ActivePane.Get() != state.PaneChat {
			cx.Untrack(c.blur)
		}
	})
	cx.Effect(func() {
		if c.focused.Get() && app.CurrentForge() != nil {
			app.EnsureForgeItems()
		}
	})
	cx.Effect(func() {
		if !c.focused.Get() || app.SelectedSessionID.Get() == "" || app.SelectedWorkspaceID.Get() == "" {
			return
		}
		cx.Untrack(func() {
			if ws := app.SelectedWorkspace(); ws != nil && ws.ProjectID != "" && app.Boards.Boards(ws.ProjectID) == nil {
				app.Boards.Load(ws.ProjectID)
			}
		})
	})
}

// render lays the composer out. The field stays the same node at rest and open, so opening it keeps the keyboard and the text; only what stands around it comes and goes.
func (c *phoneComposer) render(cx *core.Scope) core.Node {
	app, colors := c.t.app, c.t.colors
	c.follow(cx)
	open := core.NewMemo(cx, c.open).Get
	idle := func() bool { return !open() }
	motion.Reflow(cx, func() { open() })
	fit := c.fit(cx)
	plus := func(cx *core.Scope) core.Node {
		return phone.IconButton{TestID: "composer-add", Icon: lucide.Plus, Size: 24, Tint: colors.Text, Label: func() string { return locales.ComposerAttach(cx) }, OnPress: func() { c.adding.Set(true) }}
	}
	return core.View{TestID: "session-composer", OnFocusIn: func() { app.FocusedChatPane.Set(state.ChatPaneMain) },
		Style: core.Style{FlexShrink: core.NoShrink, AlignItems: core.AlignCenter}, StyleFunc: func() core.Style {
			st := core.Style{Padding: core.Edges{Top: 6, Right: 8, Bottom: 8, Left: 8}, PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}, Background: colors.Background()}
			if cx.Env().KeyboardHeight() > 0 {
				st.PaddingEnv.Bottom = core.EnvKeyboard
			}
			return st
		}, Children: []core.Node{
			c.promptRecall(cx, app, c.t.Timeline.GetUntracked),
			core.Show{When: c.focused.Get, Then: func(cx *core.Scope) core.Node {
				return shortcuts.ComposerBindings(app, func(id string) { runComposerAction(app, id) })
			}},
			promptImprovement{app, state.ChatPaneMain}.phoneLine(cx),
			core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), BorderCurve: core.BorderCurveContinuous}, StyleFunc: func() core.Style {
				if open() {
					return core.Style{Padding: core.All(4), CornerRadius: 22, BorderWidth: 1, BorderColor: colors.Line(), Background: colors.Surface()}
				}
				return core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 4}
			}, Children: []core.Node{
				core.Show{When: c.carries, Then: c.attachments},
				core.Show{When: idle, Then: plus},
				core.View{StyleFunc: func() core.Style {
					if open() {
						return core.Style{Padding: core.Edges{Top: 7, Right: 12, Bottom: 5, Left: 12}}
					}
					return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.Edges{Left: 15}}.Merge(phone.MessageField(colors))
				}, Children: []core.Node{
					c.field(cx, open),
					core.Show{When: idle, Then: c.mic},
				}},
				core.Show{When: func() bool {
					return open() && strings.TrimSpace(app.ComposerDraft.Get()) == "" && !c.carries()
				}, Then: func(cx *core.Scope) core.Node { return c.quickReplies(cx) }},
				core.Show{When: func() bool { return idle() && app.SelectedSessionRunning() }, Then: func(cx *core.Scope) core.Node { return c.stop(cx, true) }},
				core.Show{When: open, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(50)}, Children: []core.Node{
						plus(cx),
						core.View{OnLayout: func(b core.Bounds) { c.tools.Set(b.Size.Width) }, Style: phone.Grow.Merge(core.Style{Direction: core.Row, AlignItems: core.AlignCenter}), Children: []core.Node{
							composerConfigMenu(cx, app, c.modelFace(cx, fit)),
							core.Show{When: app.SelectedSessionRunning, Then: func(cx *core.Scope) core.Node { return c.how(cx, fit) }},
						}},
						core.Show{When: app.SelectedSessionRunning, Then: func(cx *core.Scope) core.Node { return c.stop(cx, false) }},
						core.Show{When: func() bool { return !c.filled() || app.VoiceRecording.Get() }, Then: c.mic},
						core.Show{When: c.filled, Then: c.sendButton},
					}}
				}},
			}},
			c.sheets(cx),
		}}
}

// quickReplies offers the user's quick replies while the message box is empty. A choice fills the editable draft and leaves sending to the user.
func (c *phoneComposer) quickReplies(cx *core.Scope) core.Node {
	app, colors := c.t.app, c.t.colors
	return core.Scroll{Behavior: phone.Typing, TestID: "composer-quick-replies", Horizontal: true, HideIndicator: true, Style: core.Style{Height: core.Pt(44), FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Left: 8, Right: 8}}, Children: []core.Node{
			core.Each(func() []string { return app.QuickReplies(locales.For(cx)) }, func(phrase string) string { return phrase }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
				return base.Button{TestID: "composer-quick-reply-" + item(), LabelFunc: item, OnPress: func(core.PressEvent) {
					app.UpdateComposerDraft(item())
					c.editor.Focus()
				}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(36), Padding: core.Symmetric(0, 11)}.Merge(phone.Rounded(phone.RadiusBox)), StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface2(), Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(-2)}
				}, Children: []core.Node{theme.Icon(lucide.MessageCircle, 15, colors.Muted), phone.Label(item, phone.TypeBody.Merge(core.Style{MaxWidth: core.Pt(220)}), colors.Text, 1)}}
			}),
		}},
	}}
}

func (c *phoneComposer) placeholder(cx *core.Scope) string {
	app := c.t.app
	_, denies := c.denies()
	switch {
	case app.Speech.Phase.Get() == state.VoicePhasePreparing && app.Speech.LocalStatus.Get() != "":
		return app.Speech.LocalStatus.Get()
	case denies:
		return locales.PhThreadDenyWhy(cx)
	}
	return locales.PhThreadMessage(cx)
}

// field is the text, with the lists its trigger characters open over the composer.
func (c *phoneComposer) field(cx *core.Scope, open func() bool) core.Node {
	app, colors, env := c.t.app, c.t.colors, cx.Env()
	mentions, more := composerTriggers(cx, app)
	triggers := append([]chat.Trigger{{Text: "@", Label: locales.ComposerSuggestMentions(cx), Suggest: mentions}}, more...)
	options := make([]core.SuggestTrigger, len(triggers))
	for i, t := range triggers {
		options[i] = core.SuggestTrigger{Text: t.Text, AtStart: t.AtStart}
	}
	suggest, listed := core.NewSuggest(cx, core.SuggestOptions{Triggers: options}), core.NewSignal(cx, false)
	opened := func() chat.Trigger {
		for _, t := range triggers {
			if t.Text == suggest.Trigger() {
				return t
			}
		}
		return chat.Trigger{}
	}
	// A phone's return key starts a line; a hardware keyboard on a desktop sends.
	enter := core.SubmitBehaviorNewline
	if env.Desktop() {
		enter = core.SubmitBehaviorSubmit
	}
	height := func() core.Points {
		limit := composerTextMax(env.Window().Height-env.KeyboardHeight(), env.SafeArea().Top, c.carries())
		return min(max(composerLine*core.Points(env.FontScale()), c.text.Get()), limit)
	}
	var shown []chat.Suggestion
	input := base.Input{TestID: "session-composer-input", Ref: c.editor, Value: app.ComposerDraft.Get, OnChange: app.UpdateComposerDraft, OnPaste: app.AttachPasted, Multiline: true, SubmitBehavior: enter, OnSubmit: func(string) { c.deliver(cx) }, OnCompositionChange: c.whole.Composition,
		LabelFunc: func() string { return locales.PhThreadMessage(cx) }, PlaceholderFunc: func() string { return c.placeholder(cx) },
		Suggest: suggest, Role: core.RoleCombobox, Expanded: listed.Get,
		OnFocus:             func() { c.focused.Set(true) },
		OnBlur:              func() { c.focused.Set(false) },
		OnContentSizeChange: func(s core.Size) { c.text.Set(s.Height) },
		Style:               core.Style{Padding: core.Edges{}, TextAlignVertical: core.TextAlignVerticalTop, MinWidth: core.Pt(0)}.Merge(phone.TypeComposer),
		StyleFunc: func() core.Style {
			return core.Style{Height: core.Pt(height()), Color: colors.Text(), PlaceholderColor: colors.Faint(), SelectionColor: cx.Palette().Selection, CaretColor: colors.Waiting()}
		}}
	return core.Group{
		c.historyInput(app, open, input),
		base.SuggestList{Suggest: suggest, Placement: core.PlaceTop, Align: core.AlignStart, Offset: 4, Margin: 8, TestID: "session-composer-suggestions", LabelFunc: func() string { return opened().Label },
			OnOpen: func() { listed.Set(true) }, OnClose: func() { listed.Set(false) },
			PopupStyle: core.Style{MaxHeight: core.Pt(236), Padding: core.Symmetric(6, 0), Overflow: core.Hidden, BorderWidth: 1}.Merge(phone.Rounded(phone.RadiusCard)),
			PopupStyleFunc: func() core.Style {
				return core.Style{Width: core.Pt(min(env.Window().Width-16, phone.MaxWidth)), Background: colors.Surface2(), BorderColor: colors.Line()}
			},
			ItemStyle: core.Style{MinHeight: core.Pt(52), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(4, 14)},
			ItemStyleFunc: func() core.Style {
				return core.Style{Focus: &core.Style{Background: colors.Surface3()}, Active: &core.Style{Opacity: core.Alpha(.7)}}
			},
			Items: func(query string) []base.SuggestItem {
				shown = nil
				if t := opened(); t.Suggest != nil {
					shown = t.Suggest(query)
				}
				out := make([]base.SuggestItem, len(shown))
				for i, row := range shown {
					out[i] = row.SuggestItem
				}
				return out
			},
			OnAccept: func(_ base.SuggestItem, i int) string {
				row := shown[i]
				if t := opened(); t.OnAccept != nil {
					return t.OnAccept(row, i)
				}
				return row.Text()
			},
			RenderItem: func(item base.SuggestItem, i int) core.Node {
				words := []core.Node{core.Text{Content: item.Label, MaxLines: 1, Style: phone.TypeLabel, StyleFunc: theme.Colored(colors.Text)}}
				if item.Detail != "" {
					words = append(words, core.Text{Content: item.Detail, MaxLines: 1, Style: phone.TypeMeta, StyleFunc: theme.Colored(colors.Muted)})
				}
				kids := []core.Node{core.View{Style: phone.Grow, Children: words}}
				if i < len(shown) && shown[i].Icon != nil {
					kids = append([]core.Node{theme.IconOf(shown[i].Icon, 19, colors.Muted)}, kids...)
				}
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexGrow: 1}, Children: kids}
			}},
	}
}

// mic dictates on a press and opens the spoken conversation when held.
func (c *phoneComposer) mic(cx *core.Scope) core.Node {
	app, colors := c.t.app, c.t.colors
	return base.Button{TestID: "composer-mic", LabelFunc: func() string {
		switch {
		case app.Speech.Phase.Get() == state.VoicePhasePreparing:
			return locales.ActionCancel(cx)
		case app.VoiceRecording.Get():
			return locales.ComposerVoiceStop(cx)
		}
		return locales.ComposerVoice(cx)
	}, OnPress: func(core.PressEvent) { app.ToggleVoiceDictation(cx) }, OnLongPress: func(core.PressEvent) { app.VoiceOverlayOpen.Set(true) },
		Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: phone.Pressed(cx),
		Children: []core.Node{theme.IconOf(func() *core.SVG {
			if app.VoiceRecording.Get() {
				return lucide.MicOff()
			}
			return lucide.Mic()
		}, 22, func() core.Color {
			if app.VoiceRecording.Get() {
				return colors.Danger()
			}
			return colors.Muted()
		})}}
}

// stop ends the turn. At rest it is a disc beside the field.
func (c *phoneComposer) stop(cx *core.Scope, disc bool) core.Node {
	app, colors := c.t.app, c.t.colors
	size := phone.Target
	if disc {
		size = composerField
	}
	return base.Button{TestID: "composer-stop", LabelFunc: func() string { return locales.SessionStop(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func(core.PressEvent) {
		cx.PlayHaptic(core.HapticLight)
		app.StopActiveSession()
	}, Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		st := phone.Pressed(cx)()
		if !phone.Online(app) {
			st = core.Style{Opacity: core.Alpha(.4)}
		}
		if disc {
			st.Background = colors.Surface2()
		}
		return st
	}, Children: []core.Node{core.View{Style: core.Style{Width: core.Pt(15), Height: core.Pt(15), CornerRadius: 4}, StyleFunc: theme.Filled(colors.Danger)}}}
}

// sendButton sends, and holds the other things a draft can become.
func (c *phoneComposer) sendButton(cx *core.Scope) core.Node {
	colors := c.t.colors
	return base.Button{TestID: "composer-send", LabelFunc: func() string { return locales.SessionSend(cx) }, Disabled: c.holds, OnPress: func(core.PressEvent) { c.deliver(cx) },
		OnLongPress: func(core.PressEvent) {
			cx.PlayHaptic(core.HapticLight)
			c.more.Set(true)
		},
		Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
			if c.holds() {
				return core.Style{Opacity: core.Alpha(.4)}
			}
			return phone.Pressed(cx)()
		},
		Children: []core.Node{core.View{Style: core.Style{Width: core.Pt(42), Height: core.Pt(42), CornerRadius: 21, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(colors.AccentFill), Children: []core.Node{theme.Icon(lucide.ArrowUp, 21, colors.OnAccent)}}}}
}

// The parts of a choice on the open composer's last line: its padding, the gap between its words and its marks.
const (
	toolPad     core.Points = 7
	toolGap     core.Points = 5
	toolChevron core.Points = 16
	toolMark    core.Points = 20
)

// toolFit says what the choices on the open composer's last line show in words. The model's name gives way to its provider's mark, how Send works to its icon, and how much the model thinks to nothing, as the plus sheet names it too.
type toolFit struct{ name, thinks, how bool }

// fitTools is what has room in words that are never cut. The widths are those of the words, 0 for a choice that is not there.
func fitTools(room, name, thinks, how core.Points) toolFit {
	choice := func(words core.Points) core.Points { return 2*toolPad + words + toolGap + toolChevron }
	for _, f := range []toolFit{{name: true, thinks: true, how: true}, {name: true, how: true}, {name: true}, {how: true}} {
		model, send := toolMark, core.Points(0)
		if f.name {
			model = name
		}
		if f.thinks && thinks > 0 {
			model += toolGap + thinks
		}
		switch {
		case how > 0 && f.how:
			send = choice(how)
		case how > 0:
			send = phone.Target
		}
		if choice(model)+send <= room {
			return f
		}
	}
	return toolFit{}
}

// fit is what the open composer has room for (tracked).
func (c *phoneComposer) fit(cx *core.Scope) func() toolFit {
	return core.NewMemo(cx, func() toolFit {
		width := func(text string) core.Points {
			if text == "" {
				return 0
			}
			// A point for the rounding of the layout.
			return core.Points(cx.MeasureText(text, core.Font{Size: toolType.FontSize * core.Points(cx.Env().FontScale()), Weight: toolType.FontWeight}).Width) + 1
		}
		how := ""
		if c.t.app.SelectedSessionRunning() {
			how = c.howText(cx)
		}
		return fitTools(c.tools.Get(), width(c.modelName()), width(c.thinks()), width(how))
	}).Get
}

var toolType = phone.TypeBody.Merge(core.Style{FontWeight: ui.Medium})

// toolFace is a choice on the open composer's last line.
func toolFace(colors phone.Colors, words ...core.Node) []core.Node {
	return append(words, theme.Icon(lucide.ChevronDown, toolChevron, colors.Faint))
}

var toolFaceStyle = core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: toolGap, Height: core.Pt(phone.Target), MinWidth: core.Pt(phone.Target), Padding: core.Symmetric(0, toolPad), FlexShrink: core.Shrink(1)}

// modelName is the model the message goes to (tracked).
func (c *phoneComposer) modelName() string {
	app := c.t.app
	if m := app.ComposerModelEntry(); m != nil {
		return m.Label
	}
	if p := app.ComposerProviderEntry(); app.ComposerModel.Get() == "" && p != nil {
		return cmp.Or(p.Label, p.Provider)
	}
	return cmp.Or(app.ComposerModel.Get(), app.ComposerProvider.Get())
}

// thinks is how much the model thinks, "" where it leaves no choice (tracked).
func (c *phoneComposer) thinks() string {
	app := c.t.app
	if m := app.ComposerModelEntry(); m != nil {
		for _, o := range m.ThinkingOptions {
			if o.ID == app.ComposerThinking.Get() {
				return o.Label
			}
		}
	}
	return ""
}

// modelFace names the model and how much it thinks. Its menu holds the provider's other choices too.
func (c *phoneComposer) modelFace(cx *core.Scope, fit func() toolFit) *motion.MenuFace {
	app, colors := c.t.app, c.t.colors
	return &motion.MenuFace{TestID: "composer-config-face", Style: toolFaceStyle, Children: toolFace(colors,
		core.Show{When: func() bool { return fit().name }, Then: func(*core.Scope) core.Node { return phone.Label(c.modelName, toolType, colors.Muted, 1) }, Else: func(cx *core.Scope) core.Node {
			return theme.IconOf(func() *core.SVG {
				id := app.ComposerProvider.Get()
				return theme.ProviderIconSVG(id, app.ProviderExtends(id), cx.Dark())
			}, toolMark, colors.Muted)
		}},
		core.Show{When: func() bool { return fit().thinks && c.thinks() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(c.thinks, toolType, colors.Faint, 1) }},
	)}
}

func (c *phoneComposer) howText(cx *core.Scope) string {
	if c.steers() {
		return locales.PhThreadSteer(cx)
	}
	return locales.PhThreadQueue(cx)
}

// how picks what Send does while a turn runs.
func (c *phoneComposer) how(cx *core.Scope, fit func() toolFit) core.Node {
	colors := c.t.colors
	return base.Button{TestID: "composer-send-how", LabelFunc: func() string { return c.howText(cx) }, OnPress: func(core.PressEvent) { c.choosing.Set(true) }, Style: toolFaceStyle, StyleFunc: phone.Pressed(cx),
		Children: []core.Node{core.Show{When: func() bool { return fit().how }, Then: func(*core.Scope) core.Node {
			return core.Group(toolFace(colors, phone.Label(func() string { return c.howText(cx) }, toolType, colors.Muted, 1)))
		}, Else: func(*core.Scope) core.Node {
			return theme.IconOf(func() *core.SVG {
				if c.steers() {
					return lucide.Navigation()
				}
				return lucide.Clock()
			}, toolMark, colors.Muted)
		}}}}
}

// attachments are what the message carries, on one line that scrolls. A tap takes one away.
func (c *phoneComposer) attachments(cx *core.Scope) core.Node {
	app, colors := c.t.app, c.t.colors
	return core.Scroll{Behavior: phone.Typing, TestID: "composer-attachments", Horizontal: true, HideIndicator: true, Style: core.Style{Height: core.Pt(composerThumb + 8), FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Gap: 8, Padding: core.Edges{Left: 7, Right: 7, Top: 6}}, Children: []core.Node{
			core.Each(app.PendingAttachments.Get, state.AttachmentKey, func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
				att := core.Untracked(cx, item)
				name, detail := attachmentWords(att)
				label := func() string { return locales.ComposerRemoveAttachment(cx) + ", " + name }
				remove := func(core.PressEvent) { app.RemovePendingAttachment(att) }
				if att.Type == "image" {
					return base.Button{TestID: "composer-attachment", LabelFunc: label, OnPress: remove, StyleFunc: phone.Pressed(cx), Style: core.Style{Width: core.Pt(composerThumb), Height: core.Pt(composerThumb), Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusBox)), Children: []core.Node{
						HostImage(cx, app, att, core.Style{Width: core.Pt(composerThumb), Height: core.Pt(composerThumb)}, core.Cover),
						core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(3), Right: core.Pt(3), Width: core.Pt(18), Height: core.Pt(18), CornerRadius: 9, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: theme.Filled(colors.Surface2), Children: []core.Node{theme.Icon(lucide.X, 12, colors.Text)}},
					}}
				}
				words := []core.Node{core.Text{Content: name, MaxLines: 1, Style: phone.TypeMonoName, StyleFunc: theme.Colored(colors.Text)}}
				if detail != "" {
					words = append(words, core.Text{Content: detail, MaxLines: 1, Style: phone.TypeMonoName, StyleFunc: theme.Colored(colors.Faint)})
				}
				return base.Button{TestID: "composer-attachment", LabelFunc: label, OnPress: remove, StyleFunc: func() core.Style {
					return phone.Pressed(cx)().Merge(core.Style{Background: colors.Surface2()})
				}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Height: core.Pt(composerThumb), MaxWidth: core.Pt(230), Padding: core.Symmetric(0, 12)}.Merge(phone.Rounded(phone.RadiusBox)), Children: []core.Node{
					core.View{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: words}, theme.Icon(lucide.X, 15, colors.Faint),
				}}
			}),
			core.Each(app.Chat.Uploads, func(u state.ComposerUpload) string { return u.ID }, func(cx *core.Scope, item func() state.ComposerUpload, _ func() int) core.Node {
				up := core.Untracked(cx, item)
				label := func() string { return locales.ComposerRemoveAttachment(cx) + ", " + up.Name }
				failed := func(cx *core.Scope) core.Node {
					return core.View{TestID: "composer-upload-failed", StyleFunc: theme.Filled(colors.Surface2), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Height: core.Pt(composerThumb), MaxWidth: core.Pt(260), Padding: core.Edges{Left: 12}}.Merge(phone.Rounded(phone.RadiusBox)), Children: []core.Node{
						theme.Icon(lucide.TriangleAlert, 15, colors.Danger),
						core.Text{Content: up.Name, MaxLines: 1, Style: phone.TypeMonoName.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), StyleFunc: theme.Colored(colors.Text)},
						phone.IconButton{TestID: "composer-upload-retry", Icon: lucide.RotateCcw, Size: 17, Label: func() string { return locales.ComposerAttachmentRetry(cx) + ", " + up.Name }, OnPress: func() { app.Chat.RetryUpload(up.ID) }},
						phone.IconButton{TestID: "composer-upload-remove", Icon: lucide.X, Size: 15, Label: label, OnPress: func() { app.Chat.CancelUpload(up.ID) }},
					}}
				}
				cancel := func(core.PressEvent) { app.Chat.CancelUpload(up.ID) }
				fill := func() core.Style { return phone.Pressed(cx)().Merge(core.Style{Background: colors.Surface2()}) }
				return core.Show{When: func() bool { return item().Error != "" }, Then: failed, Else: func(cx *core.Scope) core.Node {
					spinner := ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Text}
					if up.Preview != nil {
						return base.Button{TestID: "composer-upload", LabelFunc: label, OnPress: cancel, StyleFunc: fill, Style: core.Style{Width: core.Pt(composerThumb), Height: core.Pt(composerThumb), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusBox)), Children: []core.Node{
							core.Image{Source: core.ImageSource{Data: up.Preview}, ResizeMode: core.Cover, Label: up.Name, Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Width: core.Pt(composerThumb), Height: core.Pt(composerThumb), Opacity: core.Alpha(.4)}},
							spinner,
						}}
					}
					return base.Button{TestID: "composer-upload", LabelFunc: label, OnPress: cancel, StyleFunc: fill, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Height: core.Pt(composerThumb), MaxWidth: core.Pt(230), Padding: core.Symmetric(0, 12)}.Merge(phone.Rounded(phone.RadiusBox)), Children: []core.Node{
						core.Text{Content: up.Name, MaxLines: 1, Style: phone.TypeMonoName.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), StyleFunc: theme.Colored(colors.Text)}, spinner,
					}}
				}}
			}),
		}},
	}}
}

// attachmentWords name an attachment, with the first line of what it quotes.
func attachmentWords(att protocol.SessionAttachment) (name, detail string) {
	switch {
	case protocol.IsForgeAttachment(att):
		return "#" + strconv.Itoa(att.Number), att.Name
	case protocol.IsContextAttachment(att):
		return state.ContextAttachmentLabel(att), oneLine(att.Data)
	}
	return cmp.Or(att.Name, path.Base(att.Path)), ""
}

func (c *phoneComposer) sheets(cx *core.Scope) core.Node {
	app := c.t.app
	// leave closes a sheet and goes on.
	leave := func(open *core.Signal[bool], run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	words := func(text func(*core.Scope) string) func() string { return func() string { return text(cx) } }
	attach := func(files ...core.PickedFile) {
		for _, f := range files {
			app.AttachBytes(f.Name, f.MIME, f.Data)
		}
	}
	insert := func(trigger string) func() {
		return leave(c.adding, func() {
			c.editor.Focus()
			if draft := app.ComposerDraft.GetUntracked(); draft != "" && !strings.HasSuffix(draft, " ") && !strings.HasSuffix(draft, "\n") {
				trigger = " " + trigger
			}
			c.editor.InsertText(trigger)
		})
	}
	empty := func() bool { return !c.filled() }
	return core.Group{
		phone.Sheet{TestID: "composer-add-sheet", Open: c.adding.Get, OnClose: func() { c.adding.Set(false) }, Title: words(locales.ComposerAttach), NoTitle: true, Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			rows := []core.Node{phone.ActionRow{TestID: "composer-add-photo", Icon: lucide.Image, Text: words(locales.PhThreadPhoto), OnPress: leave(c.adding, func() {
				cx.PickImages(core.PickOptions{Multiple: true, MaxDimension: 2048}, func(files []core.PickedFile) { attach(files...) })
			})}}
			if cx.Env().CanTakePhoto() {
				rows = append(rows, phone.ActionRow{TestID: "composer-add-camera", Icon: lucide.Camera, Text: words(locales.PhThreadCamera), OnPress: leave(c.adding, func() {
					cx.TakePhoto(core.PhotoOptions{MaxDimension: 2048}, func(photo *core.PickedFile, err error) {
						if err != nil {
							app.NotifyError(err.Error())
						} else if photo != nil {
							attach(*photo)
						}
					})
				})})
			}
			rows = append(rows, phone.ActionRow{TestID: "btn-attach-file", Icon: lucide.Paperclip, Text: words(locales.PhThreadFile), OnPress: leave(c.adding, func() {
				cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: locales.ComposerAttach(cx)}, func(files []core.File, err error) {
					if err != nil {
						app.NotifyError(err.Error())
						return
					}
					for _, f := range files {
						if f.Path != "" {
							app.AttachLocalFile(f.Path)
						}
					}
				})
			})},
				phone.ActionRow{TestID: "composer-add-mention", Icon: lucide.AtSign, Text: words(locales.PhThreadProjectFile), OnPress: insert("@")},
			)
			// A command only counts at the start of a message.
			if strings.TrimSpace(app.ComposerDraft.Get()) == "" {
				rows = append(rows, phone.ActionRow{TestID: "composer-add-command", Icon: lucide.Slash, Text: words(locales.PhThreadCommand), OnPress: insert("/")})
			}
			kids := []core.Node{phone.Actions(cx, rows...)}
			if m := app.ComposerModelEntry(); m != nil && len(m.ThinkingOptions) > 0 {
				var efforts []core.Node
				for _, o := range m.ThinkingOptions {
					efforts = append(efforts, phone.ActionRow{TestID: "composer-effort-" + o.ID, Text: func() string { return o.Label }, Checked: func() bool { return app.ComposerThinking.Get() == o.ID }, OnPress: leave(c.adding, func() { app.SelectComposerThinking(o.ID) })})
				}
				kids = append(kids, phone.CardTitle(cx, words(locales.ComposerThinking)), phone.Actions(cx, efforts...))
			}
			if p := app.ComposerProviderEntry(); p != nil && len(p.Modes) > 0 {
				var modes []core.Node
				for _, m := range p.Modes {
					modes = append(modes, phone.ActionRow{TestID: "composer-mode-" + m.ID, Text: func() string { return m.Label }, Checked: func() bool { return app.ComposerMode.Get() == m.ID }, OnPress: leave(c.adding, func() { app.SelectComposerMode(m.ID) })})
				}
				kids = append(kids, phone.CardTitle(cx, words(locales.PhThreadPermissions)), phone.Actions(cx, modes...))
			}
			return core.Group(kids)
		})}},
		phone.Sheet{TestID: "composer-how-sheet", Open: c.choosing.Get, OnClose: func() { c.choosing.Set(false) }, Title: func() string { return c.howText(cx) }, NoTitle: true, Children: []core.Node{phone.Actions(cx,
			phone.ActionRow{TestID: "composer-send-steer", Icon: lucide.Navigation, Text: words(locales.PhThreadSteer), Checked: c.steers, Disabled: func() bool { return len(app.PendingAttachments.Get()) > 0 }, OnPress: leave(c.choosing, func() { c.steer.Set(true) })},
			phone.ActionRow{TestID: "composer-send-queue", Icon: lucide.Clock, Text: words(locales.PhThreadQueue), Checked: func() bool { return !c.steers() }, OnPress: leave(c.choosing, func() { c.steer.Set(false) })},
		)}},
		phone.Sheet{TestID: "composer-later-sheet", Open: c.later.Get, OnClose: func() { c.later.Set(false) }, Title: words(locales.ComposerSendLater), Children: []core.Node{core.Show{When: c.later.Get, Then: func(cx *core.Scope) core.Node {
			now := cx.WallTime()
			var times []core.Node
			for _, preset := range state.SnoozePresets(now) {
				times = append(times, phone.ActionRow{TestID: "composer-later-" + preset.ID, Text: func() string { return shellkit.SnoozePresetName(cx, preset.ID) }, Value: func() string { return shellkit.WakeLabel(cx, preset.Until, now) }, OnPress: leave(c.later, func() { app.SendLater(app.SelectedSessionID.GetUntracked(), preset.Until) })})
			}
			return phone.Actions(cx, append(times, phone.ActionRow{TestID: "composer-later-custom", Text: words(locales.InboxSnoozeCustom), OnPress: leave(c.later, func() { app.Shell.SendLaterSession.Set(app.SelectedSessionID.GetUntracked()) })})...)
		}}}},
		phone.Sheet{TestID: "composer-more-sheet", Open: c.more.Get, OnClose: func() { c.more.Set(false) }, Title: words(locales.ComposerSendOptions), NoTitle: true, Children: []core.Node{
			phone.Actions(cx,
				phone.ActionRow{TestID: "composer-send-and-new", Icon: lucide.SquarePen, Text: words(locales.PhThreadSendNew), Disabled: empty, OnPress: leave(c.more, func() { app.SendPromptToNewSession(app.ComposerDraft.GetUntracked()) })},
				core.Show{When: func() bool { return app.SelectedSessionID.Get() != "" }, Then: func(*core.Scope) core.Node {
					return phone.ActionRow{TestID: "composer-send-later", Icon: lucide.CalendarClock, Text: words(locales.ComposerSendLater), Disabled: empty, OnPress: leave(c.more, func() { c.later.Set(true) })}
				}},
				phone.ActionRow{TestID: "composer-stash-prompt", Icon: lucide.Archive, Text: words(locales.PhThreadStash), Disabled: empty, OnPress: leave(c.more, func() { app.Chat.StashComposer() })},
				core.Show{When: app.Improver.Available, Then: func(*core.Scope) core.Node {
					return phone.ActionRow{TestID: "composer-improve-prompt", Icon: lucide.WandSparkles, Text: words(locales.ImprovePrompt), Disabled: func() bool { return !app.Improver.Offered() }, OnPress: leave(c.more, app.Improver.Improve)}
				}},
				phone.ActionRow{TestID: "composer-send-more", Icon: lucide.Ellipsis, Text: words(locales.ComposerSendMore), OnPress: leave(c.more, app.Shell.OpenComposerCommands)},
			),
			core.Show{When: func() bool { return len(app.Chat.StashEntries()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.Group{phone.CardTitle(cx, words(locales.ComposerStashList)), core.Each(app.Chat.StashEntries, func(e state.PromptStashEntry) string { return e.ID }, func(cx *core.Scope, e func() state.PromptStashEntry, i func() int) core.Node {
					id, n := core.Untracked(cx, e).ID, strconv.Itoa(core.Untracked(cx, i))
					return asideRow{TestID: "composer-stash-entry-" + n, Icon: theme.Icon(lucide.ArchiveRestore, 20, c.t.colors.Muted), Text: func() string {
						return cmp.Or(state.PromptStashSnippet(e()), locales.ComposerStashAttachments(cx, len(e().Attachments)))
					}, Detail: func() string { return "" }, OnPress: leave(c.more, func() { app.Chat.RestoreStash(id) }), Action: core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
						phone.IconButton{TestID: "composer-stash-save-prompt-" + n, Icon: lucide.BookmarkPlus, Label: words(locales.SavedPromptSaveAs), OnPress: leave(c.more, func() { app.Prompts.SaveStashAsPrompt(id) })},
						phone.IconButton{TestID: "composer-stash-delete-" + n, Icon: lucide.Trash, Label: words(locales.ComposerStashDelete), OnPress: func() { app.Chat.DeleteStash(id) }},
					}}}
				})}
			}},
			core.Show{When: func() bool { return len(app.Prompts.List.Get()) > 0 && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.Group{phone.CardTitle(cx, words(locales.SavedPromptsSection)), core.Each(app.Prompts.List.Get, func(p protocol.SavedPrompt) string { return p.Name }, func(cx *core.Scope, p func() protocol.SavedPrompt, _ func() int) core.Node {
					name := core.Untracked(cx, p).Name
					return phone.ActionRow{TestID: "composer-prompt-" + name, Icon: lucide.ScrollText, Text: func() string { return p().DisplayTitle() }, Value: func() string { return "/" + name }, OnPress: leave(c.more, func() { app.Prompts.Start(name, state.PromptRun, nil) })}
				})}
			}},
		}},
	}
}

// IsPicture reports whether att is an image.
func IsPicture(att protocol.SessionAttachment) bool {
	return att.Type == "image" || strings.HasPrefix(strings.ToLower(att.MimeType), "image/")
}

// pictureName is what assistive technology calls a picture. A client may send one without its name, or its data alone.
func pictureName(cx *core.Scope, att protocol.SessionAttachment) string {
	if att.Name == "" && att.Path == "" {
		return locales.LightboxTitle(cx)
	}
	return cmp.Or(att.Name, filepath.Base(att.Path))
}

// HostImage is a picture an attachment carries, or keeps in the workspace.
func HostImage(cx *core.Scope, app *state.AppState, att protocol.SessionAttachment, style core.Style, fit core.ResizeMode) core.Node {
	colors := phone.ColorsOf(cx)
	cwd := ""
	if ws := core.Untracked(cx, app.SelectedWorkspace); ws != nil {
		cwd = ws.Cwd
	}
	data := pictureData(cx, app, cwd, att)
	return core.Show{When: func() bool { return len(data.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Image{SourceFunc: func() core.ImageSource { return core.ImageSource{Data: data.Get()} }, ResizeMode: fit, Style: style, LabelFunc: func() string { return pictureName(cx, att) }}
	}, Else: func(*core.Scope) core.Node {
		return core.View{Style: style.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), StyleFunc: theme.Filled(colors.Surface2), Children: []core.Node{theme.Icon(lucide.Image, 22, colors.Faint)}}
	}}
}

// pictureData is the picture att carries, or keeps in the directory cwd. It is empty until the picture is read, and stays so when that fails.
func pictureData(cx *core.Scope, app *state.AppState, cwd string, att protocol.SessionAttachment) *core.Signal[[]byte] {
	data := core.NewSignalFunc(cx, []byte(nil), nil)
	if att.Data != "" {
		if b, err := base64.StdEncoding.DecodeString(att.Data); err == nil {
			data.Set(b)
		}
	}
	if cwd != "" && att.Path != "" && len(data.GetUntracked()) == 0 {
		// A task started from Home names its files by their full path.
		hostImageData(cx, app, cwd, strings.TrimPrefix(att.Path, cwd), data.Set)
	}
	return data
}

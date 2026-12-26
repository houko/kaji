package orders

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// workText is what to do, one field for every recipient so that choosing another keeps the keyboard. A session's has the completions of Home's dispatch bar: sessions after "@" and skills after "$".
func workText(cx *core.Scope, w *WorkCompose) core.Node {
	app, h, colors := w.App, w.App.Home, phone.ColorsOf(cx)
	mention, triggers := workspace.DispatchCompletions(cx, app)
	triggers = append([]chat.Trigger{{Text: "@", Suggest: mention}}, triggers...)
	opts := make([]core.SuggestTrigger, len(triggers))
	for i, t := range triggers {
		opts[i] = core.SuggestTrigger{Text: t.Text, AtStart: t.AtStart}
	}
	suggest, listed, focused := core.NewSuggest(cx, core.SuggestOptions{Triggers: opts}), core.NewSignal(cx, false), core.NewSignal(cx, false)
	var shown []chat.Suggestion
	label := func() string { return locales.PhWorkWhat(cx) }
	submit := core.SubmitBehaviorNewline
	if cx.Env().Desktop() {
		submit = core.SubmitBehaviorSubmit
	}
	return core.Group{
		core.Show{When: focused.Get, Then: func(cx *core.Scope) core.Node {
			return shortcuts.ScopedBindings(app, state.ScopeDispatch, func(id string) {
				if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
					a.Run(app)
				}
			})
		}},
		base.Input{TestID: "home-dispatch-input", Ref: w.Text, AutoFocus: true, Multiline: true, LabelFunc: label, PlaceholderFunc: label,
			Value: func() string { return w.Read(w.To.Get()) }, OnChange: func(text string) { w.Write(w.To.GetUntracked(), text) },
			OnPaste: func(p core.PasteEvent) {
				if w.To.GetUntracked().Provider != "" {
					h.Paste(p)
				}
			},
			SubmitBehavior: submit, OnSubmit: func(string) { w.deliver(cx) }, OnCompositionChange: w.whole.Composition, Suggest: suggest, Role: core.RoleCombobox, Expanded: listed.Get,
			OnFocus: func() { focused.Set(true) }, OnBlur: func() { focused.Set(false) },
			Style: phone.TypeCompose.Merge(phone.Fill).Merge(core.Style{Padding: core.Symmetric(14, 18), MinHeight: core.Pt(56), TextAlignVertical: core.TextAlignVerticalTop}),
			StyleFunc: func() core.Style {
				return core.Style{Color: colors.Text(), PlaceholderColor: colors.Faint(), CaretColor: colors.AccentText(), SelectionColor: cx.Palette().Selection}
			}},
		ui.SuggestList{Suggest: suggest, Placement: core.PlaceBottom, TestID: "home-dispatch-suggestions", LabelFunc: label,
			Items: func(query string) []base.SuggestItem {
				shown = nil
				if w.To.Get().Provider == "" {
					return nil
				}
				for _, t := range triggers {
					if t.Text == suggest.Trigger() {
						shown = t.Suggest(query)
					}
				}
				out := make([]base.SuggestItem, len(shown))
				for i, s := range shown {
					out[i] = s.SuggestItem
				}
				return out
			},
			Leading: func(_ base.SuggestItem, i int) core.Node {
				if i < len(shown) && shown[i].Icon != nil {
					return theme.IconOf(shown[i].Icon, 18, colors.Muted)
				}
				return nil
			},
			OnAccept: func(_ base.SuggestItem, i int) string { return shown[i].Text() },
			OnOpen:   func() { listed.Set(true) }, OnClose: func() { listed.Set(false) }},
	}
}

// workMic writes what is said after what the text already has, until it is pressed again or the page closes.
func workMic(cx *core.Scope, w *WorkCompose) core.Node {
	colors := phone.ColorsOf(cx)
	listening := core.NewSignal(cx, false)
	var session *core.SpeechSession
	press := func() {
		if listening.GetUntracked() {
			session.Stop()
			return
		}
		to := w.To.GetUntracked()
		before := strings.TrimRight(core.Untracked(cx, func() string { return w.Read(to) }), " ")
		if before != "" {
			before += " "
		}
		s, err := cx.StartSpeech(core.SpeechOptions{Interim: true, OnResult: func(text string, _ bool) { w.Write(to, before+text) }, OnEnd: func(_ string, err error) {
			listening.Set(false)
			if err != nil {
				w.App.NotifyError(err.Error())
			}
		}})
		if err != nil {
			w.App.NotifyError(err.Error())
			return
		}
		session = s
		cx.PlayHaptic(core.HapticLight)
		listening.Set(true)
	}
	// What is said belongs to who it was said to.
	cx.Effect(func() {
		w.To.Get()
		cx.Untrack(func() {
			if listening.Get() {
				session.Stop()
			}
		})
	})
	// A page opened to be dictated to listens as soon as it knows who the text goes to.
	cx.Effect(func() {
		if w.App.Shell.ComposeDictate.Get() && w.To.Get().Key != "" {
			cx.Untrack(func() {
				w.App.Shell.ComposeDictate.Set(false)
				if !listening.Get() {
					// Under the page: what this effect starts would stop as it runs again.
					cx.Run(press)
				}
			})
		}
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		icon, tint, label := lucide.Mic, colors.Text, func() string { return locales.ComposerVoice(cx) }
		if listening.Get() {
			icon, tint, label = lucide.Square, colors.Danger, func() string { return locales.ComposerVoiceStop(cx) }
		}
		return phone.IconButton{TestID: "compose-mic", Icon: icon, Tint: tint, Label: label, OnPress: press}
	})
}

// find takes the recipients' place while the user looks for one: everyone there is, narrowed by what is typed.
func (w *WorkCompose) find(cx *core.Scope) core.Node {
	query := core.NewSignal(cx, "")
	rows := func(of func() []WorkTo) func() []WorkTo {
		return core.NewMemoFunc(cx, func() []WorkTo {
			q := strings.ToLower(strings.TrimSpace(query.Get()))
			var out []WorkTo
			for _, t := range of() {
				if q == "" || strings.Contains(strings.ToLower(w.name(cx, t)), q) || t.Staff != "" && companydata.MatchControl(w.Desk.ByID()[t.Staff], w.Desk.department(w.Desk.ByID()[t.Staff]), q) {
					out = append(out, t)
				}
			}
			return out
		}, func(a, b []WorkTo) bool { return false }).Get
	}
	section := func(label func(*core.Scope) string, list func() []WorkTo) core.Node {
		return core.Show{When: func() bool { return len(list()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.SectionHeader(cx, func() string { return label(cx) }, nil),
				core.View{Children: []core.Node{core.Each(list, func(t WorkTo) string { return t.Key }, func(cx *core.Scope, t func() WorkTo, _ func() int) core.Node {
					key := t().Key
					row := WorkRow{TestID: "compose-found-" + key, Avatar: w.avatar(cx, t()), Name: func() string { return w.name(cx, t()) }, Checked: func() bool { return w.To.Get().Key == key }, OnPress: func() { w.pick(cx, key) }}
					if t().Staff != "" {
						row.Detail = func() string { return w.Desk.department(w.Desk.ByID()[t().Staff]) }
					}
					return row
				})}},
			}
		}}
	}
	sessions, people := rows(w.Sessions), rows(w.People)
	departments := rows(func() []WorkTo { return slices.Concat([]WorkTo{{Key: WorkAll}, {Key: workAuto}}, w.departments()) })
	return core.View{TestID: "compose-finder", Style: phone.Fill, Children: []core.Node{
		phone.FilterField(cx, "compose-find-field", query.Get, query.Set, func() string { return locales.PhWorkFind(cx) }, func() {
			w.Finding.Set(false)
			cx.Post(w.Text.Focus)
		}),
		phone.Column("compose-found",
			section(locales.PhWorkSessions, sessions), section(locales.PhoneTeam, people), section(locales.PhoneDepartments, departments),
			core.Show{When: func() bool { return len(sessions())+len(people())+len(departments()) == 0 }, Then: func(cx *core.Scope) core.Node {
				return phone.Pad(0, phone.Label(func() string { return locales.CommandNoResults(cx) }, phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(28, 0), TextAlign: core.TextAlignCenter}), phone.ColorsOf(cx).Muted, 2))
			}},
		),
	}}
}

// avatar is t as the finder shows it.
func (w *WorkCompose) avatar(cx *core.Scope, t WorkTo) core.Node {
	i := w.item(cx, t)
	switch {
	case i.Face != "":
		return phone.FaceAvatar{Size: phone.AvatarTeam, Face: func() string { return w.item(cx, t).Face }}
	case i.Icon != nil:
		return phone.Avatar{Size: phone.AvatarTeam, Name: func() string { return "" }, Logo: i.Icon}
	}
	return phone.TileAvatar{Size: phone.AvatarTeam, Tint: func() core.Color { return theme.ProviderFill(i.Provider, i.Extends) }, Provider: func() string { return i.Provider }, Extends: func() string { return i.Extends }}
}

// WorkRow is a person or a group in a list: 64 high, an avatar, a name and what there is to say about them.
type WorkRow struct {
	TestID       string
	Avatar       core.Node
	Name, Detail func() string
	// Label names the row for assistive technology, by Name when nil.
	Label func() string
	// Tint is the detail's color, muted when nil.
	Tint    func() core.Color
	Checked func() bool
	End     core.Node
	OnPress func()
}

func (r WorkRow) Render(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	tint, label := r.Tint, r.Label
	if tint == nil {
		tint = colors.Muted
	}
	if label == nil {
		label = r.Name
	}
	name := phone.Label(r.Name, phone.TypeName, colors.Text, 1)
	lines := []core.Node{name}
	if r.Detail != nil {
		lines = append(lines, core.Show{When: func() bool { return r.Detail() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(r.Detail, phone.TypeBody, tint, 1) }})
	}
	kids := []core.Node{r.Avatar, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: lines}}
	if r.End != nil {
		kids = append(kids, r.End)
	}
	if r.Checked != nil {
		kids = append(kids, core.Show{When: r.Checked, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 20, colors.AccentText) }})
	}
	return core.Group{
		base.Button{TestID: r.TestID, LabelFunc: label, Selected: r.Checked, OnPress: func(core.PressEvent) { r.OnPress() },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(63), Padding: core.Symmetric(7, phone.Inset)},
			StyleFunc: func() core.Style {
				return core.Style{Active: &core.Style{Background: colors.Surface()}, FocusVisible: ui.FocusRing(-2)}
			}, Children: kids},
		phone.Hairline(cx, phone.Inset+phone.AvatarTeam+12),
	}
}

// sheets are the page's choices.
func (w *WorkCompose) Sheets(cx *core.Scope) core.Node {
	shut := func(s *core.Signal[bool]) func() {
		return func() {
			s.Set(false)
			cx.Post(w.Text.Focus)
		}
	}
	return core.Group{
		phoneProjectPicker(cx, w.App, w.Projects, workProjects{
			picked: w.project, practice: func() bool { return w.To.Get().Order() }, choose: func(id string) { cx.Untrack(func() { w.setProject(id) }) }, done: shut(w.Projects), leave: w.Close,
		}),
		phoneBranchPicker(cx, w.App, w.Branches, shut(w.Branches)),
		phone.Sheet{TestID: "compose-check-sheet", Open: w.Checking.Get, OnClose: shut(w.Checking), Title: func() string { return locales.StudioCheck(cx) }, Children: []core.Node{
			phone.Pad(0, phone.Field{TestID: "studio-check", Mono: true, Value: w.Form.Check.get, OnChange: w.Form.Check.set, OnSubmit: shut(w.Checking), Placeholder: func() string { return locales.StudioCheckHint(cx) }}),
			core.Each(w.checks, func(c string) string { return c }, func(cx *core.Scope, c func() string, i func() int) core.Node {
				return phone.ActionRow{TestID: "compose-check-" + strconv.Itoa(i()), Icon: lucide.Terminal, Text: c, Checked: func() bool { return w.Form.Check.get() == c() }, OnPress: func() {
					w.Form.Check.set(c())
					shut(w.Checking)()
				}}
			}),
		}},
		phone.Sheet{TestID: "compose-options-sheet", Open: w.Options.Get, OnClose: shut(w.Options), Title: func() string { return locales.PhWorkOptions(cx) }, Children: []core.Node{
			core.Show{When: func() bool { return w.To.Get().Order() }, Then: func(cx *core.Scope) core.Node { return w.Form.options(cx, w) }, Else: w.sessionOptions},
		}},
	}
}

// sessionOptions are what a session's task may set besides its project and branch: the computer, the model and its mode, how many work on it side by side, and the project's own tools.
func (w *WorkCompose) sessionOptions(cx *core.Scope) core.Node {
	app, h, colors := w.App, w.App.Home, phone.ColorsOf(cx)
	line := func(icon phone.Icon, label func(*core.Scope) string, value core.Node) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(50), Padding: core.Edges{Left: phone.Inset, Right: 8}}, Children: []core.Node{
			theme.IconOf(icon, 21, colors.Muted), phone.Label(func() string { return label(cx) }, phone.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: core.NoShrink}), colors.Text, 1), value,
		}}
	}
	tools := []core.Node{}
	for _, pane := range []state.PaneKind{state.PaneTerminal, state.PaneDiff, state.PaneScripts} {
		icon, label := shellkit.PaneMeta(cx, pane)
		tools = append(tools, phone.ActionRow{TestID: "home-tool-" + string(pane), Icon: icon, Text: label, Push: true, Disabled: func() bool { return h.Project() == nil || !phone.Online(app) }, OnPress: func() {
			w.Close()
			h.OpenProjectPane(pane)
		}})
	}
	return core.View{Style: core.Style{Padding: core.Edges{Bottom: 8}}, Children: []core.Node{
		phone.Actions(cx,
			line(lucide.Bot, locales.HomeSessionConfig, companydata.HomeConfigPicker(cx, app, func(_ func() *core.SVG, session, model func() string) core.Node {
				return phone.PickerFace(cx, nil, func() string { return cmp.Or(model(), session()) }, core.Style{MaxWidth: core.Pt(190)})
			})),
			line(lucide.Copy, locales.PhWorkCopies, companydata.HomeCountPicker(cx, app, phone.PickerFace(cx, nil, func() string { return strconv.Itoa(h.Count.Get()) }, core.Style{}))),
			phone.ActionRow{TestID: "home-dispatch-host", Icon: lucide.Monitor, Text: func() string { return locales.HomeHost(cx) }, Value: func() string { return phone.HostName(app) }, Push: true, OnPress: func() {
				w.Close()
				app.Shell.HostsOpen.Set(true)
			}},
		),
		phone.SectionHeader(cx, func() string { return locales.HomeProjectTools(cx) }, nil),
		phone.Actions(cx, tools...),
		phoneDispatchRecords(cx, h),
	}}
}

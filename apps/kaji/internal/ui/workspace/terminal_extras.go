package workspace

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// terminalActivityDot is a terminal tab's status dot (Paseo's running dot): working, finished or waiting for input, and nothing while the terminal's activity is unknown.
func terminalActivityDot(cx *core.Scope, item func() protocol.TerminalInfo) core.Node {
	state := func() string {
		a := item().Activity
		switch {
		case a == nil:
			return ""
		case a.AttentionReason == protocol.TerminalAttentionNeedsInput:
			return protocol.TerminalAttentionNeedsInput
		case a.AttentionReason == protocol.TerminalAttentionFinished:
			return protocol.TerminalAttentionFinished
		case a.State == protocol.TerminalActivityWorking:
			return protocol.TerminalActivityWorking
		}
		return ""
	}
	return core.Show{
		When: func() bool { return state() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "terminal-activity-" + item().ID,
				LabelFunc: func() string {
					switch state() {
					case protocol.TerminalAttentionNeedsInput:
						return locales.TerminalStatusNeedsInput(cx)
					case protocol.TerminalAttentionFinished:
						return locales.TerminalStatusFinished(cx)
					}
					return locales.TerminalStatusWorking(cx)
				},
				Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					dark := cx.Dark()
					switch state() {
					case protocol.TerminalAttentionNeedsInput:
						return core.Style{Background: theme.DotWarning(dark)}
					case protocol.TerminalAttentionFinished:
						return core.Style{Background: theme.DotSuccess(dark)}
					}
					return core.Style{Background: theme.DotRunning(dark)}
				},
			}
		},
	}
}

// terminalSearch looks for text in the active terminal's scrollback, with NSGo's terminal search highlighting the matches.
type terminalSearch struct {
	app    *state.AppState
	query  *core.Signal[string]
	status *core.Signal[terminal.SearchStatus]
}

// newTerminalSearch follows the active terminal's search status, and ends the search of a terminal it leaves.
func newTerminalSearch(cx *core.Scope, app *state.AppState) *terminalSearch {
	s := &terminalSearch{app: app, query: core.NewSignal(cx, ""), status: core.NewSignal(cx, terminal.SearchStatus{})}
	cx.Effect(func() {
		lt := app.LiveTerminal(app.ActiveTerminalID.Get())
		if lt == nil || lt.Session == nil {
			return
		}
		lt.SetSearchListener(func(st terminal.SearchStatus) { app.Scope.Post(func() { s.status.Set(st) }) })
		if q := s.query.GetUntracked(); q != "" {
			lt.Session.Search(q)
		}
		cx.Cleanup(func() {
			lt.SetSearchListener(nil)
			lt.Session.EndSearch()
		})
	})
	return s
}

// session is the active terminal's, nil without one.
func (s *terminalSearch) session() *terminal.Terminal {
	if lt := s.app.LiveTerminal(s.app.ActiveTerminalID.GetUntracked()); lt != nil {
		return lt.Session
	}
	return nil
}

func (s *terminalSearch) set(text string) {
	s.query.Set(text)
	if t := s.session(); t != nil {
		t.Search(text)
	}
}

func (s *terminalSearch) step(back bool) {
	switch t := s.session(); {
	case t == nil:
	case back:
		t.SearchPrevious()
	default:
		t.SearchNext()
	}
}

func (s *terminalSearch) end() {
	if t := s.session(); t != nil {
		t.EndSearch()
	}
	s.query.Set("")
	s.status.Set(terminal.SearchStatus{})
}

// terminalFindBar searches the active terminal's scrollback (Paseo's terminal find).
func terminalFindBar(cx *core.Scope, app *state.AppState, open *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	search := newTerminalSearch(cx, app)
	query, status, step := search.query, search.status, search.step
	closeBar := func() {
		search.end()
		open.Set(false)
	}

	return core.View{
		TestID: "terminal-find-bar",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
			Padding:    core.Symmetric(6, 12),
			Borders:    core.Edges{Bottom: 1},
			FlexShrink: core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}, Background: colors.Surface()}
		},
		Children: []core.Node{
			theme.Icon(lucide.Search, 14, colors.Muted),
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MaxWidth: core.Pt(360)},
				Children: []core.Node{
					motion.Input{
						TestID:          "terminal-find-input",
						Value:           query.Get,
						AutoFocus:       true,
						PlaceholderFunc: func() string { return locales.TerminalFindPlaceholder(cx) },
						LabelFunc:       func() string { return locales.TerminalFind(cx) },
						OnChange:        search.set,
						OnSubmit:        func(string) { step(false) },
						OnKeyPress: func(key string) {
							if key == "escape" {
								closeBar()
							}
						},
					},
				},
			},
			core.Text{
				TestID: "terminal-find-count",
				ContentFunc: func() string {
					st := status.Get()
					switch {
					case query.Get() == "":
						return ""
					case st.Total == 0 && !st.Searching:
						return locales.TerminalFindNoMatches(cx)
					}
					return locales.TerminalFindCount(cx, strconv.Itoa(st.Selected), strconv.Itoa(st.Total))
				},
				MaxLines:  1,
				Style:     core.Style{FontSize: 12, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			motion.IconButton{
				TestID:    "terminal-find-prev",
				Icon:      lucide.ChevronUp,
				LabelFunc: func() string { return locales.TerminalFindPrevious(cx) },
				Disabled:  func() bool { return status.Get().Total == 0 },
				OnPress:   func() { step(true) },
			},
			motion.IconButton{
				TestID:    "terminal-find-next",
				Icon:      lucide.ChevronDown,
				LabelFunc: func() string { return locales.TerminalFindNext(cx) },
				Disabled:  func() bool { return status.Get().Total == 0 },
				OnPress:   func() { step(false) },
			},
			motion.IconButton{
				TestID:    "terminal-find-close",
				Icon:      lucide.X,
				LabelFunc: func() string { return locales.TerminalFindClose(cx) },
				OnPress:   closeBar,
			},
		},
	}
}

// terminalRenameDialog renames the active terminal (Paseo terminal.rename).
func terminalRenameDialog(cx *core.Scope, app *state.AppState, open *core.Signal[bool], draft *core.Signal[string]) core.Node {
	submit := func() {
		title := strings.TrimSpace(draft.GetUntracked())
		if title == "" {
			return
		}
		app.RenameTerminal(app.ActiveTerminalID.GetUntracked(), title)
		open.Set(false)
	}
	return motion.Dialog{
		TestID:       "terminal-rename-dialog",
		Open:         open.Get,
		TitleFunc:    func() string { return locales.TerminalRename(cx) },
		OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
		OnConfirm:    submit,
		Children: []core.Node{
			core.View{
				Style: core.Style{MinWidth: core.Pt(300)},
				Children: []core.Node{
					motion.Input{
						TestID:    "terminal-rename-input",
						Value:     draft.Get,
						OnChange:  draft.Set,
						OnSubmit:  func(string) { submit() },
						AutoFocus: true,
						LabelFunc: func() string { return locales.TerminalName(cx) },
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  func() { open.Set(false) },
			},
			motion.Action{
				TestID:   "terminal-rename-submit",
				TextFunc: func() string { return locales.TerminalRename(cx) },
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool { return strings.TrimSpace(draft.Get()) == "" },
				OnPress:  submit,
			},
		},
	}
}

// terminalProfileMenu launches a terminal from one of the daemon's terminal profiles; it shows only when there is more than the default.
func terminalProfileMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	return core.Show{
		When: func() bool { return len(app.TerminalProfiles()) > 1 },
		Then: func(cx *core.Scope) core.Node {
			return motion.Menu{
				TestID:       "btn-new-terminal-profile",
				Open:         open.Get,
				OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
				LabelFunc:    func() string { return locales.TerminalNewFromProfile(cx) },
				Trigger: ui.Button{
					Icon:    lucide.ChevronDown,
					Variant: ui.ButtonOutline,
					Size:    ui.SizeSmall,
				},
				Children: []core.Node{
					core.Each(app.TerminalProfiles, func(p protocol.TerminalProfile) string { return p.ID },
						func(cx *core.Scope, item func() protocol.TerminalProfile, _ func() int) core.Node {
							return motion.MenuItem{
								TestID:   "terminal-profile-" + item().ID,
								TextFunc: func() string { return profileLabel(item()) },
								Icon:     lucide.Terminal,
								OnSelect: func() {
									open.Set(false)
									app.CreateAndAttachTerminalWithProfile(item().ID)
								},
							}
						}),
				},
			}
		},
	}
}

func profileLabel(p protocol.TerminalProfile) string {
	if p.Name != "" {
		return p.Name
	}
	return p.ID
}

var windowsPath = regexp.MustCompile(`^(?:[A-Za-z]:[\\/]|\\\\)`)

// quoteTerminalPath quotes a dropped path for the shell of the machine it belongs to, told by the path's shape (Paseo's prepareTerminalPath): single quotes for POSIX shells, double quotes around Windows paths with spaces.
func quoteTerminalPath(p string) string {
	if windowsPath.MatchString(p) {
		if strings.Contains(p, " ") {
			return `"` + p + `"`
		}
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

// droppedPathsText turns the file: URLs of a drop into the quoted paths typed into a terminal, separated and followed by a space.
func droppedPathsText(uris []string) string {
	var parts []string
	for _, raw := range uris {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "file" || u.Path == "" {
			continue
		}
		p := u.Path
		if len(p) > 2 && p[0] == '/' && p[2] == ':' {
			p = p[1:] // file:///C:/dir on Windows
		}
		parts = append(parts, quoteTerminalPath(p))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " ") + " "
}

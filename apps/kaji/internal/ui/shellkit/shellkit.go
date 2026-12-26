// Package shellkit holds workspace-shell controls shared by dialogs, onboarding and screens: the theme picker, host-side path and repository autocompletes, and the project suggestion list.
package shellkit

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HistoryButtons leaves compact headers and Settings to their own back buttons.
func HistoryButtons(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	return core.Show{When: func() bool {
		return cx.Env().Window().Width >= 940 && app.ActiveNav.Get() != state.NavSettings && (sh.CanGoBack.Get() || sh.CanGoForward.Get())
	}, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, FlexShrink: core.NoShrink}, Children: []core.Node{
			motion.IconButton{TestID: "nav-back", Icon: lucide.ArrowLeft, Size: 26, LabelFunc: func() string { return locales.NavigationBack(cx) }, Tooltip: shortcuts.Tooltip(cx, app, "nav.back"), Disabled: func() bool { return !sh.CanGoBack.Get() }, OnPress: func() { sh.Navigate(-1) }},
			motion.IconButton{TestID: "nav-forward", Icon: lucide.ArrowRight, Size: 26, LabelFunc: func() string { return locales.NavigationForward(cx) }, Tooltip: shortcuts.Tooltip(cx, app, "nav.forward"), Disabled: func() bool { return !sh.CanGoForward.Get() }, OnPress: func() { sh.Navigate(1) }},
		}}
	}}
}

// --- Theme picker (Paseo appearance/theme-picker.tsx) ---

type themeChoice struct {
	appearance, variant string
	swatch              core.Color
	label               func(cx *core.Scope) string
}

func themeChoices() []themeChoice {
	out := []themeChoice{
		{"light", "", core.RGB(0xffffff), locales.SettingsThemeLight},
		{"dark", "", core.RGB(0x2d8b62), locales.SettingsThemeDark},
		{"system", "", core.RGB(0x9a9a9a), locales.SettingsThemeSystem},
	}
	for _, v := range theme.DarkVariants {
		name := v.Name
		out = append(out, themeChoice{"dark", name, v.Swatch, func(cx *core.Scope) string { return VariantLabel(cx, name) }})
	}
	return out
}

// VariantLabel names a dark theme variant.
func VariantLabel(cx *core.Scope, name string) string {
	switch name {
	case "zinc":
		return locales.ShellThemeZinc(cx)
	case "midnight":
		return locales.ShellThemeMidnight(cx)
	case "claude":
		return locales.ShellThemeClaude(cx)
	case "ghostty":
		return locales.ShellThemeGhostty(cx)
	case "pureBlack":
		return locales.ShellThemePureBlack(cx)
	}
	return name
}

// ThemePicker is a grid of swatches for light, dark, system and the dark variants.
func ThemePicker(cx *core.Scope, app *state.AppState) core.Node {
	colors, compact := ui.ColorsOf(cx), motion.Look.Use(cx) != nil
	size := core.Style{Width: core.Pt(88)}
	if compact {
		size = core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	}
	swatch := func(ch themeChoice) core.Node {
		frame := core.Style{Width: core.Pct(100), Height: core.Pt(34), CornerRadius: 6, BorderWidth: 1}
		if compact {
			return core.View{Style: frame.Merge(core.Style{Direction: core.Row, Overflow: core.Hidden}), StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} }, Children: phoneSwatch(ch)}
		}
		return core.View{Style: frame, StyleFunc: func() core.Style { return core.Style{Background: ch.swatch, BorderColor: colors.Border()} }}
	}
	choices := themeChoices()
	nodes := make([]core.Node, 0, len(choices))
	for _, c := range choices {
		ch := c
		selected := func() bool {
			return app.AppearancePref.Get() == ch.appearance && app.Shell.ThemeVariant.Get() == ch.variant
		}
		id := "theme-choice-" + ch.appearance
		if ch.variant != "" {
			id += "-" + ch.variant
		}
		nodes = append(nodes, motion.Button{
			TestID:    id,
			LabelFunc: func() string { return ch.label(cx) },
			OnPress: func(core.PressEvent) {
				_ = app.AppearancePref.Set(ch.appearance)
				_ = app.Shell.ThemeVariant.Set(ch.variant)
			},
			Style: core.Style{Gap: 6, Padding: core.All(6), CornerRadius: 9, BorderWidth: 1.5, AlignItems: core.AlignCenter}.Merge(size),
			StyleFunc: func() core.Style {
				switch {
				case compact && selected():
					return core.Style{BorderColor: colors.Accent()}
				case selected():
					return core.Style{BorderColor: colors.Accent(), Background: colors.Now().Selection}
				}
				return core.Style{BorderColor: colors.Line()}
			},
			Children: []core.Node{
				swatch(ch),
				core.Text{ContentFunc: func() string { return ch.label(cx) }, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Text)},
			},
		})
	}
	if compact {
		// Two equal columns. An odd card at the end stays as wide as the others.
		if len(nodes)%2 == 1 {
			nodes = append(nodes, core.View{Style: size})
		}
		var rows []core.Node
		for pair := range slices.Chunk(nodes, 2) {
			rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: pair})
		}
		return core.View{TestID: "theme-picker", Style: core.Style{Gap: 8}, Children: rows}
	}
	return core.View{TestID: "theme-picker", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: nodes}
}

// phoneSwatch shows a phone's theme as it looks, its page with a card and its accent on it; the system's choice is half light and half dark.
func phoneSwatch(ch themeChoice) []core.Node {
	look := theme.PhoneTheme(ch.variant)
	half := func(p core.Palette) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Background: p.Background}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(26), Height: core.Pt(12), CornerRadius: 4, Background: p.Surface}},
			core.View{Style: core.Style{Width: core.Pt(12), Height: core.Pt(12), CornerRadius: 6, Background: p.Accent}},
		}}
	}
	switch ch.appearance {
	case "light":
		return []core.Node{half(look.Light)}
	case "system":
		return []core.Node{half(look.Light), half(look.Dark)}
	}
	return []core.Node{half(look.Dark)}
}

// --- Debounced host lookups ---

// debounce runs fetch for the latest query delay after it last changed, dropping answers to older queries. fetch runs on a goroutine of its own, so what it needs of the state goes into the query.
func debounce[Q, T any](cx *core.Scope, query func() Q, delay time.Duration, fetch func(q Q) (T, error), apply func(q Q, v T)) {
	var timer *time.Timer
	seq := 0
	cx.Effect(func() {
		q := query()
		seq++
		mine := seq
		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(delay, func() {
			v, err := fetch(q)
			if err != nil {
				return
			}
			cx.Post(func() {
				if mine == seq {
					apply(q, v)
				}
			})
		})
	})
	cx.Cleanup(func() {
		if timer != nil {
			timer.Stop()
		}
	})
}

// PathHits looks up the folders of the connected host that value could mean as it is typed. pick takes one of them, which ends the lookup.
func PathHits(cx *core.Scope, app *state.AppState, value *core.Signal[string]) (hits func() []protocol.DirectorySuggestion, pick func(path string)) {
	found := core.NewSignalFunc(cx, []protocol.DirectorySuggestion(nil), nil)
	picked := core.NewSignal(cx, "")
	debounce(cx, value.Get, 180*time.Millisecond, func(q string) ([]protocol.DirectorySuggestion, error) {
		cl := app.Client()
		if cl == nil || strings.TrimSpace(q) == "" {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return cl.SuggestDirectories(ctx, "", q, 8)
	}, func(q string, v []protocol.DirectorySuggestion) {
		if q == picked.GetUntracked() {
			v = nil
		}
		found.Set(v)
	})
	return found.Get, func(path string) {
		picked.Set(path)
		value.Set(path)
		found.Set(nil)
	}
}

// PathField is a folder input that autocompletes from the connected host's file system (Paseo add-project-flow/searches.ts getDirectorySuggestions), so a remote host lists its own folders.
func PathField(cx *core.Scope, app *state.AppState, value *core.Signal[string], testID string, placeholder func() string) core.Node {
	colors := ui.ColorsOf(cx)
	hits, pick := PathHits(cx, app, value)
	return core.View{
		Style: core.Style{Gap: 4},
		Children: []core.Node{
			motion.Input{
				TestID:          testID,
				Value:           value.Get,
				OnChange:        value.Set,
				PlaceholderFunc: placeholder,
				LabelFunc:       placeholder,
			},
			core.Show{
				When: func() bool { return len(hits()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: testID + "-suggestions",
						Style:  core.Style{Gap: 1, Padding: core.All(4), CornerRadius: 8, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Each(hits, func(d protocol.DirectorySuggestion) string { return d.Path },
								func(cx *core.Scope, item func() protocol.DirectorySuggestion, _ func() int) core.Node {
									return suggestionRow(cx, testID+"-hit-"+item().Name, lucide.Folder,
										func() string { return item().Name },
										func() string { return item().Path },
										func() bool { return item().IsGit },
										func() { pick(item().Path) })
								}),
						},
					}
				},
			},
		},
	}
}

// RepoHits looks up the repositories of the host's GitHub account that value could mean as it is typed. pick takes one of them, which ends the lookup.
func RepoHits(cx *core.Scope, app *state.AppState, value *core.Signal[string]) (hits func() []protocol.ForgeRepoSummary, pick func(name string)) {
	found := core.NewSignalFunc(cx, []protocol.ForgeRepoSummary(nil), nil)
	picked := core.NewSignal(cx, "")
	debounce(cx, value.Get, 300*time.Millisecond, func(q string) ([]protocol.ForgeRepoSummary, error) {
		cl := app.Client()
		q = strings.TrimSpace(q)
		if cl == nil || len(q) < 2 || strings.Contains(q, "://") {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return cl.SearchGitHubRepos(ctx, q, 8)
	}, func(q string, v []protocol.ForgeRepoSummary) {
		if q == picked.GetUntracked() {
			v = nil
		}
		found.Set(v)
	})
	return found.Get, func(name string) {
		picked.Set(name)
		value.Set(name)
		found.Set(nil)
	}
}

// RepoField is a GitHub repository input that searches the host's GitHub account as the user types (Paseo add-project-flow/searches.ts searchGithubRepositories).
func RepoField(cx *core.Scope, app *state.AppState, value *core.Signal[string], testID string) core.Node {
	colors := ui.ColorsOf(cx)
	hits, pick := RepoHits(cx, app, value)
	return core.View{
		Style: core.Style{Gap: 4},
		Children: []core.Node{
			motion.Input{
				TestID:          testID,
				Value:           value.Get,
				OnChange:        value.Set,
				PlaceholderFunc: func() string { return locales.ShellRepoPlaceholder(cx) },
				LabelFunc:       func() string { return locales.ShellRepository(cx) },
			},
			core.Show{
				When: func() bool { return len(hits()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: testID + "-suggestions",
						Style:  core.Style{Gap: 1, Padding: core.All(4), CornerRadius: 8, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Each(hits, func(r protocol.ForgeRepoSummary) string { return r.FullName },
								func(cx *core.Scope, item func() protocol.ForgeRepoSummary, _ func() int) core.Node {
									return suggestionRow(cx, testID+"-hit-"+item().FullName, lucide.GitBranch,
										func() string { return item().FullName },
										func() string { return item().Description },
										func() bool { return item().Private },
										func() { pick(item().FullName) })
								}),
						},
					}
				},
			},
		},
	}
}

// GitHubRepos is what the host's GitHub sign-in can reach of what is searched for.
type GitHubRepos struct {
	Repos []protocol.ForgeRepoSummary
	Total int
	Err   error
	// Loaded is set once the host answered.
	Loaded bool
}

// SearchGitHubRepos searches the repositories of the host's GitHub sign-in as query is typed, while on. Without a query it lists those pushed to last.
func SearchGitHubRepos(cx *core.Scope, app *state.AppState, query func() string, on func() bool) func() GitHubRepos {
	found := core.NewSignalFunc(cx, GitHubRepos{}, nil)
	type search struct {
		text string
		on   bool
	}
	searching := false
	debounce(cx, func() search {
		q := strings.TrimSpace(query())
		// Another host has another sign-in.
		app.ActiveHostID.Get()
		if searching = on(); !searching {
			found.Set(GitHubRepos{})
			return search{}
		}
		return search{q, true}
	}, 250*time.Millisecond, func(q search) (GitHubRepos, error) {
		cl := app.Client()
		if cl == nil || !q.on {
			return GitHubRepos{}, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		resp, err := cl.GitHubRepos(ctx, protocol.GitHubRepoListRequest{Query: q.text, Limit: 50})
		return GitHubRepos{Repos: resp.Repos, Total: resp.Total, Err: err, Loaded: true}, nil
	}, func(_ search, v GitHubRepos) {
		if searching {
			found.Set(v)
		}
	})
	return found.Get
}

func suggestionRow(cx *core.Scope, testID string, icon func() *core.SVG, title, detail func() string, marked func() bool, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Button{
		TestID:    testID,
		LabelFunc: title,
		OnPress:   func(core.PressEvent) { onPress() },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(5, 8), CornerRadius: 6},
		Children: []core.Node{
			theme.Icon(icon, 13, colors.Muted),
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{
						When: func() bool { return detail() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{ContentFunc: detail, MaxLines: 1, Style: core.Style{FontSize: 11, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Faint)}
						},
					},
				},
			},
			core.Show{
				When: marked,
				Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.GitBranch, 11, colors.Faint) },
			},
		},
	}
}

// --- Project suggestions (Paseo project-suggestions/internal/project-suggestions.tsx) ---

// SuggestionPicks is which of the folders the user already ran sessions in are to become projects.
type SuggestionPicks struct {
	Checked func(protocol.ProjectSuggestion) bool
	Check   func(path string, on bool)
	// Paths are the checked folders, and Add makes projects of them while Busy.
	Paths func() []string
	Busy  func() bool
	Add   func()
}

// NewSuggestionPicks preselects the busy recent folders and reads the history of the sessions when nothing has yet. onAdded runs once a folder was added.
func NewSuggestionPicks(cx *core.Scope, app *state.AppState, onAdded func()) SuggestionPicks {
	sh := app.Shell
	// choices holds the rows the user toggled; untouched rows follow the preselection, so counts that change as providers answer never flip a choice.
	choices := core.NewSignalFunc(cx, map[string]bool{}, nil)
	busy := core.NewSignal(cx, false)
	now := time.Now()
	checked := func(s protocol.ProjectSuggestion) bool {
		if v, ok := choices.Get()[s.RootPath]; ok {
			return v
		}
		return state.IsSuggestionPreselected(s, now)
	}
	selectedPaths := func() []string {
		var out []string
		for _, s := range sh.ProjectSuggestions.Get() {
			if checked(s) {
				out = append(out, s.RootPath)
			}
		}
		return out
	}
	if !core.Untracked(cx, sh.ProjectSuggestionsLoaded.Get) {
		cx.Post(sh.RefreshProjectSuggestions)
	}
	return SuggestionPicks{Checked: checked, Paths: selectedPaths, Busy: busy.Get,
		Check: func(p string, v bool) {
			choices.Update(func(m map[string]bool) map[string]bool {
				next := make(map[string]bool, len(m)+1)
				for k, x := range m {
					next[k] = x
				}
				next[p] = v
				return next
			})
		},
		Add: func() {
			paths := core.Untracked(cx, selectedPaths)
			busy.Set(true)
			sh.AddProjects(paths, func(failed map[string]string) {
				busy.Set(false)
				if len(failed) > 0 {
					msgs := make([]string, 0, len(failed))
					for p, e := range failed {
						msgs = append(msgs, p+": "+e)
					}
					app.NotifyError(strings.Join(msgs, "\n"))
				}
				if onAdded != nil && len(failed) < len(paths) {
					onAdded()
				}
			})
		},
	}
}

// SuggestionList shows the folders the user already ran sessions in and adds the checked ones as projects.
func SuggestionList(cx *core.Scope, app *state.AppState, onAdded func()) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	picks := NewSuggestionPicks(cx, app, onAdded)
	return core.View{
		TestID: "project-suggestions",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.Show{
				When: func() bool { return sh.ProjectSuggestionsLoading.Get() && len(sh.ProjectSuggestions.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.ShellReadingHistory(cx) }, 12, ui.Regular, colors.Muted)
				},
			},
			core.Show{
				When: func() bool {
					return sh.ProjectSuggestionsLoaded.Get() && !sh.ProjectSuggestionsLoading.Get() && len(sh.ProjectSuggestions.Get()) == 0
				},
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.ShellNoSuggestions(cx) }, 12, ui.Regular, colors.Muted)
				},
			},
			core.Each(sh.ProjectSuggestions.Get, func(s protocol.ProjectSuggestion) string { return s.RootPath },
				func(cx *core.Scope, item func() protocol.ProjectSuggestion, _ func() int) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(6, 8), CornerRadius: 8, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{BorderColor: colors.Line()}
						},
						Children: []core.Node{
							motion.Checkbox{
								TestID:    "suggestion-check-" + item().DisplayName,
								Checked:   func() bool { return picks.Checked(item()) },
								LabelFunc: func() string { return item().DisplayName },
								OnChange:  func(v bool) { picks.Check(item().RootPath, v) },
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
								Children: []core.Node{
									core.Text{ContentFunc: func() string { return item().DisplayName }, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium}, StyleFunc: theme.Colored(colors.Text)},
									core.Text{ContentFunc: func() string { return item().RootPath }, MaxLines: 1, Style: core.Style{FontSize: 11, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Faint)},
								},
							},
							core.Text{
								ContentFunc: func() string {
									s := item()
									return fmt.Sprintf("%s · %s", locales.ShellSessionCount(cx, s.SessionCount), strings.Join(s.ProviderIDs, ", "))
								},
								MaxLines:  1,
								Style:     core.Style{FontSize: 11, FlexShrink: core.NoShrink},
								StyleFunc: theme.Colored(colors.Muted),
							},
						},
					}
				}),
			core.Show{
				When: func() bool { return len(sh.ProjectSuggestions.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID: "suggestions-add",
								TextFunc: func() string {
									return locales.ShellAddSelected(cx, len(picks.Paths()))
								},
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return picks.Busy() || len(picks.Paths()) == 0 },
								OnPress:  picks.Add,
							},
						},
					}
				},
			},
		},
	}
}

// --- Project shared directories (Orca Worktree Shared Paths) ---

// SharedPathsText renders a project's shared directories for a one-line input.
func SharedPathsText(paths []string) string { return strings.Join(paths, ", ") }

// ParseSharedPaths splits a shared directories input on commas and newlines, dropping blanks and repeats.
func ParseSharedPaths(text string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' }) {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// WorkspacePanes lists the main destinations first and then the optional tools. Split-only conversations are not launch targets.
var WorkspacePanes = []state.PaneKind{
	state.PaneChat, state.PaneDesign, state.PaneDiff, state.PaneGit,
	state.PaneTerminal, state.PaneEditor, state.PaneBrowser, state.PaneScripts,
}

// PaneIconAndLabel returns the resolved icon and localized name for k directly without allocating closures.
func PaneIconAndLabel(cx *core.Scope, k state.PaneKind) (*core.SVG, string) {
	switch k {
	case state.PaneTerminal:
		return lucide.Terminal(), locales.PaneTerminal(cx)
	case state.PaneEditor:
		return lucide.FileCode(), locales.PaneEditor(cx)
	case state.PaneDiff:
		return lucide.GitCompare(), locales.PaneDiff(cx)
	case state.PaneGit:
		return lucide.GitBranch(), locales.PaneGit(cx)
	case state.PaneBrowser:
		return lucide.Globe(), locales.PaneBrowser(cx)
	case state.PaneScripts:
		return lucide.Play(), locales.PaneScripts(cx)
	case state.PaneDesign:
		return lucide.PencilRuler(), locales.PaneDesign(cx)
	case state.PaneRepository:
		return lucide.GitGraph(), locales.PaneRepository(cx)
	case state.PaneDeploy:
		return lucide.CloudUpload(), locales.PaneDeploy(cx)
	case state.PaneCanvas:
		return lucide.Palette(), locales.PaneCanvas(cx)
	case state.PaneSideChat:
		return lucide.MessagesSquare(), locales.SideChatTitle(cx)
	case state.PaneSessionChat:
		return lucide.Columns2(), locales.SessionSplitOpen(cx)
	default:
		return lucide.MessageSquare(), locales.PaneChat(cx)
	}
}

// PaneMeta keeps the same icon and localized name across tabs, menus and the command center.
func PaneMeta(cx *core.Scope, k state.PaneKind) (func() *core.SVG, func() string) {
	switch k {
	case state.PaneTerminal:
		return lucide.Terminal, func() string { return locales.PaneTerminal(cx) }
	case state.PaneEditor:
		return lucide.FileCode, func() string { return locales.PaneEditor(cx) }
	case state.PaneDiff:
		return lucide.GitCompare, func() string { return locales.PaneDiff(cx) }
	case state.PaneGit:
		return lucide.GitBranch, func() string { return locales.PaneGit(cx) }
	case state.PaneBrowser:
		return lucide.Globe, func() string { return locales.PaneBrowser(cx) }
	case state.PaneScripts:
		return lucide.Play, func() string { return locales.PaneScripts(cx) }
	case state.PaneDesign:
		return lucide.PencilRuler, func() string { return locales.PaneDesign(cx) }
	case state.PaneRepository:
		return lucide.GitGraph, func() string { return locales.PaneRepository(cx) }
	case state.PaneDeploy:
		return lucide.CloudUpload, func() string { return locales.PaneDeploy(cx) }
	case state.PaneCanvas:
		return lucide.Palette, func() string { return locales.PaneCanvas(cx) }
	case state.PaneSideChat:
		return lucide.MessagesSquare, func() string { return locales.SideChatTitle(cx) }
	case state.PaneSessionChat:
		return lucide.Columns2, func() string { return locales.SessionSplitOpen(cx) }
	default:
		return lucide.MessageSquare, func() string { return locales.PaneChat(cx) }
	}
}

// IconTip closes the tooltip while the trigger owns a popup, so a pending hover cannot cover the menu or reopen its tip after dismissal.
func IconTip(cx *core.Scope, testID string, label func() string, popupOpen func() bool, trigger core.Node) core.Node {
	shown := core.NewSignal(cx, false)
	cx.Effect(func() {
		if popupOpen() {
			shown.Set(false)
		}
	})
	return ui.Tooltip{
		TestID:       testID,
		TextFunc:     label,
		Open:         shown.Get,
		OnOpenChange: func(o bool, _ base.Reason) { shown.Set(o && !popupOpen()) },
		Trigger:      trigger,
	}
}

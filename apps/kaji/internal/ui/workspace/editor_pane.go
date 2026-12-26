package workspace

import (
	"hash/maphash"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/elastic/go-freelru"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// editorPane renders NSGo's native syntax-highlighted multi-tab code editor for workspace files.
func editorPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	isDirty := func() bool {
		return app.OpenFilePath.Get() != "" && app.OpenFileContent.Get() != app.OpenFileOriginal.Get()
	}
	anyDirty := func() bool {
		for _, t := range app.OpenFiles.Get() {
			if t.Dirty() {
				return true
			}
		}
		return false
	}

	outline := newDocumentOutline(cx, app)
	instrumentOpen, toggleInstrument := instrumentState(cx)
	return core.View{
		TestID: "pane-editor",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Multi-tab strip + Save/Revert actions
			equipment(cx, state.PaneEditor, instrumentOpen, toggleInstrument, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(5, 10),
					Borders:        core.Edges{Bottom: 1},
					Gap:            8,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Scroll{
						Horizontal: true,
						Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
								Children: []core.Node{
									core.Show{
										When: func() bool { return len(app.OpenFiles.Get()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.EachFunc(app.OpenFiles.Get, func(t state.OpenFileTab) string { return t.Path }, equalOpenFileTab,
												func(cx *core.Scope, item func() state.OpenFileTab, _ func() int) core.Node {
													active := func() bool { return app.OpenFilePath.Get() == item().Path }
													chip := core.View{
														Style: core.Style{
															Direction:    core.Row,
															AlignItems:   core.AlignCenter,
															Gap:          4,
															Padding:      core.Symmetric(3, 8),
															CornerRadius: 6,
															BorderWidth:  1,
														},
														StyleFunc: func() core.Style {
															if active() {
																return core.Style{Background: colors.Raised(), BorderColor: colors.Border()}
															}
															return core.Style{BorderColor: colors.Line()}
														},
														Children: []core.Node{
															motion.Button{
																TestID:  "editor-tab-" + filepath.Base(item().Path),
																Label:   item().Path,
																OnPress: func(core.PressEvent) { app.SwitchOpenFile(item().Path) },
																Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
																Children: []core.Node{
																	theme.Icon(lucide.FileCode, 12.5, colors.Muted),
																	core.Text{
																		ContentFunc: func() string {
																			t := item()
																			name := filepath.Base(t.Path)
																			if t.Dirty() {
																				return name + " •"
																			}
																			return name
																		},
																		MaxLines: 1,
																		Style:    core.Style{FontSize: 12, FontFamily: ui.Mono},
																		StyleFunc: func() core.Style {
																			if active() {
																				return core.Style{Color: colors.Text()}
																			}
																			return core.Style{Color: colors.Muted()}
																		},
																	},
																},
															},
															motion.IconButton{
																TestID:    "editor-tab-close-" + filepath.Base(item().Path),
																Icon:      lucide.X,
																Size:      16,
																LabelFunc: func() string { return locales.ShellCloseTab(cx) },
																OnPress:   func() { app.Shell.RequestCloseFiles([]string{item().Path}) },
															},
														},
													}
													return tabContextMenu(cx, chip, "editor-tab-menu-"+filepath.Base(item().Path),
														func() { app.Shell.RequestCloseFiles([]string{item().Path}) },
														func(side string) { app.Shell.RequestCloseFiles(app.Shell.FileTabsBeside(item().Path, side)) },
														motion.MenuItem{
															TextFunc: func() string { return locales.ShellCopyFilePath(cx) },
															Icon:     lucide.Copy,
															OnSelect: func() {
																if ws := app.SelectedWorkspace(); ws != nil {
																	cx.SetClipboard(filepath.Join(ws.Cwd, filepath.FromSlash(item().Path)))
																}
															},
														})
												})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													theme.Icon(lucide.FileCode, 14, colors.Muted),
													theme.Textf(func() string { return locales.PaneEditor(cx) }, 12.5, ui.Medium, colors.Muted),
												},
											}
										},
									},
								},
							},
						},
					},
					core.Show{
						When: func() bool { return app.OpenFilePath.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
								Children: []core.Node{
									editorViewerToggle(cx, app),
									outline.toggle(cx),
									motion.IconButton{
										TestID:    "editor-reveal-in-files",
										Icon:      lucide.LocateFixed,
										Size:      26,
										LabelFunc: func() string { return locales.EditorRevealInFiles(cx) },
										OnPress:   func() { app.RevealInExplorer(app.OpenFilePath.GetUntracked()) },
									},
									motion.IconButton{
										TestID:    "editor-find-toggle",
										Icon:      lucide.Search,
										Size:      26,
										Selected:  app.PaneFindOpen.Get,
										Disabled:  func() bool { return officeOpen(app) },
										LabelFunc: func() string { return shortcuts.Label(cx, "pane.find") },
										Tooltip:   shortcuts.Tooltip(cx, app, "pane.find"),
										OnPress:   func() { app.PaneFindOpen.Update(func(v bool) bool { return !v }) },
									},
									motion.Action{
										TestID:   "editor-revert",
										TextFunc: func() string { return locales.EditorRevert(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return !isDirty() },
										OnPress:  func() { app.UpdateOpenFileContent(app.OpenFileOriginal.GetUntracked()) },
									},
									motion.Action{
										TestID:   "editor-save",
										TextFunc: func() string { return locales.EditorSave(cx) },
										Icon:     lucide.Save,
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return !anyDirty() },
										OnPress: func() {
											if len(app.OpenFiles.GetUntracked()) > 1 {
												app.SaveAllOpenFiles()
											} else {
												app.SaveOpenFile()
											}
										},
									},
								},
							}
						},
					},
				},
			}),
			editorConflictBanner(cx, app),
			editorOfflineBanner(cx, app),

			// In-pane Find & Replace bar (Cmd+F)
			core.Show{
				When: func() bool { return app.PaneFindOpen.Get() && app.OpenFilePath.Get() != "" && !officeOpen(app) },
				Then: func(cx *core.Scope) core.Node {
					replaceQuery := core.NewSignal(cx, "")
					matchSummary := core.NewMemo(cx, func() string {
						q := strings.TrimSpace(app.PaneFindQuery.Get())
						if q == "" {
							return ""
						}
						return strconv.Itoa(countCaseInsensitiveMatches(app.OpenFileContent.Get(), q))
					}).Get
					replaceOne := func() { replaceInFile(app, replaceQuery.GetUntracked(), false) }
					replaceAll := func() { replaceInFile(app, replaceQuery.GetUntracked(), true) }
					return core.View{
						TestID: "editor-find-bar",
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Wrap:       core.Wrap,
							Gap:        6,
							Padding:    core.Symmetric(5, 10),
							Borders:    core.Edges{Bottom: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							theme.Icon(lucide.Search, 13, colors.Muted),
							motion.Input{
								TestID:          "editor-find-input",
								Value:           app.PaneFindQuery.Get,
								OnChange:        app.PaneFindQuery.Set,
								PlaceholderFunc: func() string { return locales.EditorFindPlaceholder(cx) },
								LabelFunc:       func() string { return locales.EditorFindPlaceholder(cx) },
								Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(120), Height: core.Pt(26)},
							},
							motion.Input{
								TestID:          "editor-replace-input",
								Value:           replaceQuery.Get,
								OnChange:        replaceQuery.Set,
								PlaceholderFunc: func() string { return locales.EditorReplacePlaceholder(cx) },
								LabelFunc:       func() string { return locales.EditorReplacePlaceholder(cx) },
								Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(120), Height: core.Pt(26)},
							},
							theme.Textf(matchSummary, 11.5, ui.Medium, colors.Muted),
							motion.Action{
								TestID:   "editor-replace-one",
								TextFunc: func() string { return locales.EditorReplace(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  replaceOne,
							},
							motion.Action{
								TestID:   "editor-replace-all",
								TextFunc: func() string { return locales.EditorReplaceAll(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  replaceAll,
							},
							motion.IconButton{
								Icon:      lucide.X,
								Size:      22,
								LabelFunc: func() string { return locales.ActionClose(cx) },
								OnPress:   func() { app.PaneFindOpen.Set(false) },
							},
						},
					}
				},
			},

			// Editor surface
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return app.OpenFilePath.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return editorSurface(cx, app, outline, true)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8},
								Children: []core.Node{
									motion.Button{TestID: "editor-book", LabelFunc: func() string { return locales.PaneFiles(cx) }, OnPress: func(core.PressEvent) { app.ExplorerTab.Set("files"); app.ExplorerOpen.Set(true) }, Children: []core.Node{motion.Dial(cx, "pane-editor")}},
									theme.Textf(func() string { return locales.EditorNoFile(cx) }, 14, ui.Regular, colors.Text),
									motion.Action{TestID: "editor-open-files", Icon: lucide.FolderOpen, TextFunc: func() string { return locales.PaneFiles(cx) }, OnPress: func() { app.ExplorerTab.Set("files"); app.ExplorerOpen.Set(true) }},
								},
							}
						},
					},
				},
			},
		},
	}
}

var findPatternCache = func() *freelru.SyncedLRU[string, *regexp.Regexp] {
	seed := maphash.MakeSeed()
	lru, err := freelru.NewSynced[string, *regexp.Regexp](128, func(k string) uint32 {
		return uint32(maphash.String(seed, k))
	})
	if err != nil {
		panic(err)
	}
	return lru
}()

// findPattern matches the find bar's query as the bar counts it, literally and ignoring case, so Replace and Replace All change exactly the matches the count reports.
func findPattern(q string) *regexp.Regexp {
	if re, ok := findPatternCache.Get(q); ok {
		return re
	}
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(q))
	findPatternCache.Add(q, re)
	return re
}

func isASCIIString(s string) bool {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		v := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if v&0x8080808080808080 != 0 {
			return false
		}
	}
	for ; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func asciiLowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// countCaseInsensitiveMatches counts non-overlapping case-insensitive literal occurrences of q in text, matching len(findPattern(q).FindAllStringIndex(text, -1)) without compiling regexes or allocating match slices for ASCII queries.
func countCaseInsensitiveMatches(text, q string) int {
	if q == "" || len(text) < len(q) {
		return 0
	}
	if !isASCIIString(q) {
		return len(findPattern(q).FindAllStringIndex(text, -1))
	}
	// Note: ASCII 'k'/'K' and 's'/'S' can fold to Unicode Kelvin sign (U+212A) or long s (U+017F) in Go's (?i) regexp when text contains non-ASCII bytes; fall back only if text has non-ASCII bytes and q contains k/s.
	var hasKOrS bool
	for i := 0; i < len(q); i++ {
		c := asciiLowerByte(q[i])
		if c == 'k' || c == 's' {
			hasKOrS = true
			break
		}
	}
	if hasKOrS && !isASCIIString(text) {
		return len(findPattern(q).FindAllStringIndex(text, -1))
	}
	var lowerBuf [64]byte
	var ql []byte
	if len(q) <= len(lowerBuf) {
		ql = lowerBuf[:len(q)]
	} else {
		ql = make([]byte, len(q))
	}
	for i := 0; i < len(q); i++ {
		ql[i] = asciiLowerByte(q[i])
	}
	firstLo := ql[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	n := len(ql)
	lastLo := ql[n-1]
	count := 0
	for i := 0; i <= len(text)-n; {
		// Jump to the next candidate matching first byte (upper or lower) in O(N) total time:
		// search firstLo first, then search firstHi only within the prefix before iLo so an absent case never causes O(N^2) rescanning.
		rem := text[i : len(text)-n+1]
		var idx int
		if firstLo == firstHi {
			idx = strings.IndexByte(rem, firstLo)
		} else {
			iLo := strings.IndexByte(rem, firstLo)
			switch {
			case iLo == 0:
				idx = 0
			case iLo > 0:
				if iHi := strings.IndexByte(rem[:iLo], firstHi); iHi >= 0 {
					idx = iHi
				} else {
					idx = iLo
				}
			default:
				idx = strings.IndexByte(rem, firstHi)
			}
		}
		if idx < 0 {
			break
		}
		i += idx
		if n == 1 {
			count++
			i++
			continue
		}
		if asciiLowerByte(text[i+n-1]) != lastLo {
			i++
			continue
		}
		matched := true
		for j := 1; j < n-1; j++ {
			if asciiLowerByte(text[i+j]) != ql[j] {
				matched = false
				break
			}
		}
		if matched {
			count++
			i += n
		} else {
			i++
		}
	}
	return count
}

// replaceInFile puts with in place of the find bar's first match in the open file, or of all of them.
func replaceInFile(app *state.AppState, with string, all bool) {
	q := strings.TrimSpace(app.PaneFindQuery.GetUntracked())
	if q == "" {
		return
	}
	cur := app.OpenFileContent.GetUntracked()
	next := cur
	if all {
		next = findPattern(q).ReplaceAllLiteralString(cur, with)
	} else if loc := findPattern(q).FindStringIndex(cur); loc != nil {
		next = cur[:loc[0]] + with + cur[loc[1]:]
	}
	if next != cur {
		app.UpdateOpenFileContent(next)
	}
}

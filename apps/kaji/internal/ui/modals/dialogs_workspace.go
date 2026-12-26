package modals

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math/bits"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type modelBrowserEntry struct {
	Key             string
	ProviderID      string
	ProviderName    string
	ProviderExtends string
	Model           protocol.AgentModelDefinition
}

// containsFoldASCII reports whether strings.Contains(strings.ToLower(s), lowerNeedle) for a pre-verified ASCII lowerNeedle.
func containsFoldASCII(s, lowerNeedle string) bool {
	return containsFoldASCIIAnchored(s, lowerNeedle, findFoldAnchor(lowerNeedle))
}

// modelBrowserEntries are the models of every provider that answer query (tracked).
func modelBrowserEntries(app *state.AppState, query string) []modelBrowserEntry {
	q := toLowerFast(strings.TrimSpace(query))
	providers := app.Providers.Get()
	if len(providers) == 0 {
		return nil
	}
	qASCII := isASCII(q)
	qAnchor := -1
	if qASCII && q != "" {
		qAnchor = findFoldAnchor(q)
	}
	type idxPair struct{ pi, mi int }
	var stackPairs [64]idxPair
	pairs := stackPairs[:0]
	keyBytes := 0
	for pi := range providers {
		p := &providers[pi]
		if len(p.Models) == 0 {
			continue
		}
		pName := p.Label
		if pName == "" {
			pName = p.Provider
		}
		pMatch := q == ""
		if !pMatch {
			if qASCII {
				pMatch = containsFoldASCIIAnchored(pName, q, qAnchor)
			} else {
				pMatch = containsFoldLower(pName, q)
			}
		}
		for mi := range p.Models {
			m := &p.Models[mi]
			if !pMatch {
				if qASCII {
					if !containsFoldASCIIAnchored(m.Label, q, qAnchor) && !containsFoldASCIIAnchored(m.ID, q, qAnchor) {
						continue
					}
				} else if !containsFoldLower(m.Label, q) && !containsFoldLower(m.ID, q) {
					continue
				}
			}
			pairs = append(pairs, idxPair{pi, mi})
			keyBytes += len(p.Provider) + 1 + len(m.ID)
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	var kb strings.Builder
	kb.Grow(keyBytes)
	for _, pair := range pairs {
		p := &providers[pair.pi]
		kb.WriteString(p.Provider)
		kb.WriteByte(':')
		kb.WriteString(p.Models[pair.mi].ID)
	}
	allKeys := kb.String()
	out := make([]modelBrowserEntry, len(pairs))
	off := 0
	for i, pair := range pairs {
		p := &providers[pair.pi]
		m := &p.Models[pair.mi]
		pName := p.Label
		if pName == "" {
			pName = p.Provider
		}
		end := off + len(p.Provider) + 1 + len(m.ID)
		out[i] = modelBrowserEntry{
			Key:             allKeys[off:end],
			ProviderID:      p.Provider,
			ProviderName:    pName,
			ProviderExtends: p.Extends,
			Model:           *m,
		}
		off = end
	}
	return out
}

// chooseBrowsedModel puts the composer and the open session on e and closes the browser.
func chooseBrowsedModel(app *state.AppState, e modelBrowserEntry) {
	app.SelectModel(e.ProviderID, e.Model.ID)
	app.ModelBrowserOpen.Set(false)
}

// favoriteEntries are the entries the user marked, in the order of the marks (tracked).
func favoriteEntries(app *state.AppState, entries []modelBrowserEntry) []modelBrowserEntry {
	var out []modelBrowserEntry
	for _, f := range app.FavoriteModels() {
		if i := slices.IndexFunc(entries, func(e modelBrowserEntry) bool { return e.Key == f.Key() }); i >= 0 {
			out = append(out, entries[i])
		}
	}
	return out
}

// favoriteLabel says what the star of e does.
func favoriteLabel(cx *core.Scope, app *state.AppState, e modelBrowserEntry) string {
	if app.IsFavoriteModel(e.ProviderID, e.Model.ID) {
		return locales.ModelFavoriteRemove(cx)
	}
	return locales.ModelFavoriteAdd(cx)
}

// markedStar is Lucide's star filled, so that a mark can be told without its color.
var markedStar = sync.OnceValue(func() *core.SVG {
	return core.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.123 2.123 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.123 2.123 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.122 2.122 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.122 2.122 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.122 2.122 0 0 0 1.597-1.16z"/></svg>`))
})

// favoriteStar is filled while e is marked.
func favoriteStar(app *state.AppState, e modelBrowserEntry) *core.SVG {
	if app.IsFavoriteModel(e.ProviderID, e.Model.ID) {
		return markedStar()
	}
	return lucide.Star()
}

// modelBrowserRow is one model with its star.
func modelBrowserRow(cx *core.Scope, app *state.AppState, e modelBrowserEntry, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	isSelected := func() bool {
		return app.ComposerProvider.Get() == e.ProviderID && app.ComposerModel.Get() == e.Model.ID
	}
	choice := motion.Button{
		TestID:  testID + e.Model.ID,
		Label:   e.Model.Label,
		OnPress: func(core.PressEvent) { chooseBrowsedModel(app, e) },
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(8, 10),
			CornerRadius:   8,
			BorderWidth:    1,
			Gap:            8,
			FlexGrow:       1,
			MinWidth:       core.Pt(0),
		},
		StyleFunc: func() core.Style {
			if isSelected() {
				return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent()}
			}
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			theme.ProviderMark{Provider: e.ProviderID, Extends: e.ProviderExtends, Size: 18},
			core.View{
				Style: core.Style{Gap: 2, FlexGrow: 1},
				Children: []core.Node{
					theme.Text(e.Model.Label, 13, ui.Semibold, colors.Text),
					theme.Text(e.ProviderName+" · "+e.Model.ID, 11.5, ui.Regular, colors.Muted),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 4},
				Children: []core.Node{
					core.Show{
						When: func() bool { return e.Model.ContextWindowMaxTokens > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Badge{Text: fmt.Sprintf("%dK", e.Model.ContextWindowMaxTokens/1000)}
						},
					},
					core.Show{
						When: func() bool { return len(e.Model.ThinkingOptions) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Badge{TextFunc: func() string { return locales.ModelBadgeReasoning(cx) }}
						},
					},
				},
			},
		},
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
		choice,
		motion.IconButton{TestID: testID + "star-" + e.Model.ID, Icon: func() *core.SVG { return favoriteStar(app, e) }, Size: 28,
			Tint: func() core.Color {
				if app.IsFavoriteModel(e.ProviderID, e.Model.ID) {
					return colors.Accent()
				}
				return colors.Faint()
			},
			LabelFunc: func() string { return favoriteLabel(cx, app, e) + ", " + e.Model.Label },
			Tooltip:   func() string { return favoriteLabel(cx, app, e) },
			OnPress:   func() { app.ToggleFavoriteModel(e.ProviderID, e.Model.ID) },
		},
	}}
}

// modelBrowserDialog provides Paseo-style cross-provider searchable model selection.
func modelBrowserDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return modelBrowserSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)
	query := core.NewSignal(cx, "")

	filtered := core.NewMemoFunc(cx, func() []modelBrowserEntry { return modelBrowserEntries(app, query.Get()) }, nil)
	favorites := core.NewMemoFunc(cx, func() []modelBrowserEntry { return favoriteEntries(app, filtered.Get()) }, nil)
	section := func(text func() string) core.Node {
		return core.View{Style: core.Style{Padding: core.Symmetric(4, 2)}, Children: []core.Node{theme.Textf(text, 11.5, ui.Semibold, colors.Muted)}}
	}

	return motion.Dialog{
		TestID:    "model-browser-dialog",
		Open:      app.ModelBrowserOpen.Get,
		TitleFunc: func() string { return locales.ModelBrowserTitle(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(600, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ModelBrowserOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				StyleFunc: responsiveBodyStyle(cx, 10, core.Pt(440), core.Pt(600)),
				Children: []core.Node{
					motion.Input{
						TestID:          "model-browser-search",
						Value:           query.Get,
						OnChange:        query.Set,
						PlaceholderFunc: func() string { return locales.ModelBrowserPlaceholder(cx) },
						LabelFunc:       func() string { return locales.ModelBrowserTitle(cx) },
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(360)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 6},
								Children: []core.Node{
									core.Show{When: func() bool { return len(favorites.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
										return core.Group{
											section(func() string { return locales.ModelFavorites(cx) }),
											core.Each(favorites.Get, func(e modelBrowserEntry) string { return e.Key }, func(cx *core.Scope, item func() modelBrowserEntry, _ func() int) core.Node {
												return modelBrowserRow(cx, app, item(), "model-favorite-")
											}),
											section(func() string { return locales.ModelAll(cx) }),
										}
									}},
									core.Each(filtered.Get, func(e modelBrowserEntry) string { return e.Key }, func(cx *core.Scope, item func() modelBrowserEntry, _ func() int) core.Node {
										return modelBrowserRow(cx, app, item(), "model-opt-")
									}),
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID:   "model-browser-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ModelBrowserOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// filterSessions filters sessions by a pre-lowercased query q with a single output allocation.
func filterSessions(sessions []protocol.ProviderSessionSummary, q string) []protocol.ProviderSessionSummary {
	if q == "" || len(sessions) == 0 {
		return sessions
	}
	qASCII := isASCII(q)
	var stackMask [128]uint64
	var mask []uint64
	words := (len(sessions) + 63) >> 6
	if words <= len(stackMask) {
		mask = stackMask[:words]
	} else {
		mask = make([]uint64, words)
	}
	matched := 0
	if qASCII {
		qAnchor := findFoldAnchor(q)
		for i := range sessions {
			s := &sessions[i]
			if containsFoldASCIIAnchored(s.Title, q, qAnchor) || containsFoldASCIIAnchored(s.Provider, q, qAnchor) || containsFoldASCIIAnchored(s.Cwd, q, qAnchor) {
				mask[i>>6] |= 1 << (uint(i) & 63)
				matched++
			}
		}
	} else {
		for i := range sessions {
			s := &sessions[i]
			if containsFoldLower(s.Title, q) || containsFoldLower(s.Provider, q) || containsFoldLower(s.Cwd, q) {
				mask[i>>6] |= 1 << (uint(i) & 63)
				matched++
			}
		}
	}
	if matched == 0 {
		return nil
	}
	if matched == len(sessions) {
		out := make([]protocol.ProviderSessionSummary, len(sessions))
		copy(out, sessions)
		return out
	}
	out := make([]protocol.ProviderSessionSummary, matched)
	idx := 0
	for wi, w := range mask {
		base := wi << 6
		for w != 0 {
			bit := bits.TrailingZeros64(w)
			out[idx] = sessions[base+bit]
			idx++
			w &= w - 1
		}
	}
	return out
}

// importableSessions are the sessions of the host's providers that answer query (tracked).
func importableSessions(app *state.AppState, query string) []protocol.ProviderSessionSummary {
	return filterSessions(app.ProviderSessions.Get(), toLowerFast(strings.TrimSpace(query)))
}

// importSession goes on with s in the workspace the list was opened for and shows its conversation. done runs once the host has answered.
func importProviderSession(app *state.AppState, s protocol.ProviderSessionSummary, done func()) {
	cl := app.Client()
	if cl == nil {
		done()
		return
	}
	target := app.ImportSessionInto.GetUntracked()
	wsID := cmp.Or(target, app.SelectedWorkspaceID.GetUntracked())
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{
			WorkspaceID: wsID,
			Cwd:         s.Cwd,
			Config:      protocol.SessionConfig{Provider: s.Provider, Title: s.Title},
			ResumeFrom:  &protocol.SessionPersistenceHandle{Provider: s.Provider, ProviderSessionID: s.ProviderSessionID},
		})
		app.Scope.Post(func() {
			done()
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			app.ImportSessionOpen.Set(false)
			if target != "" {
				app.SelectWorkspace(target)
			}
			app.SelectSession(ag.ID)
			app.ActiveNav.Set(state.NavWorkspace)
		})
		app.RefreshAll()
	}()
}

// importSessionDialog lets users search, refresh and resume historical Claude/Codex/OpenCode/Pi sessions in the workspace; it is where the former Sessions screen went.
func importSessionDialog(cx *core.Scope, app *state.AppState) core.Node {
	cx.Effect(func() {
		if !app.ImportSessionOpen.Get() {
			app.ImportSessionInto.Set("")
		}
	})
	if cx.Env().Idiom() == core.IdiomPhone {
		return importSessionSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)
	filter := core.NewSignal(cx, "")

	filtered := core.NewMemoFunc(cx, func() []protocol.ProviderSessionSummary { return importableSessions(app, filter.Get()) }, nil)

	return motion.Dialog{
		TestID:    "import-session-dialog",
		Open:      app.ImportSessionOpen.Get,
		TitleFunc: func() string { return locales.ImportSessionTitle(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(620, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ImportSessionOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				StyleFunc: responsiveBodyStyle(cx, 10, core.Pt(440), core.Pt(620)),
				Children: []core.Node{
					shellkit.MissionHeading("session-archive", lucide.ClockFading, func() string { return locales.CampusSession(cx) }, func() string {
						return fmt.Sprintf("%s  ·  %d / %d", app.ActiveHostName(), len(filtered.Get()), len(app.ProviderSessions.Get()))
					}),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									motion.Input{
										TestID:          "import-session-filter",
										Value:           filter.Get,
										OnChange:        filter.Set,
										PlaceholderFunc: func() string { return locales.ImportSessionPlaceholder(cx) },
										LabelFunc:       func() string { return locales.ImportSessionTitle(cx) },
									},
								},
							},
							motion.IconButton{
								TestID:    "import-session-refresh",
								Icon:      lucide.RefreshCw,
								Size:      30,
								LabelFunc: func() string { return locales.ExplorerRefresh(cx) },
								OnPress:   app.RefreshAll,
							},
						},
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(340)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(filtered.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style:    core.Style{Padding: core.All(16), AlignItems: core.AlignCenter},
										Children: []core.Node{theme.Textf(func() string { return locales.SessionsEmpty(cx) }, 12.5, ui.Regular, colors.Muted)},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 6},
										Children: []core.Node{
											core.Each(filtered.Get, func(s protocol.ProviderSessionSummary) string { return s.Provider + ":" + s.ProviderSessionID },
												func(cx *core.Scope, item func() protocol.ProviderSessionSummary, _ func() int) core.Node {
													s := item()
													return core.View{
														Style: core.Style{
															Direction:      core.Row,
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifySpaceBetween,
															Padding:        core.All(10),
															CornerRadius:   8,
															BorderWidth:    1,
															Gap:            8,
														},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
														},
														Children: []core.Node{
															theme.ProviderMark{Provider: s.Provider, Extends: app.ProviderExtends(s.Provider), Size: 18},
															core.View{
																Style: core.Style{Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																Children: []core.Node{
																	theme.Text(s.Title, 12.5, ui.Semibold, colors.Text),
																	theme.Text(s.Provider+" · "+s.UpdatedAt.Format("2006-01-02 15:04")+" · "+s.Cwd, 11, ui.Regular, colors.Muted),
																},
															},
															motion.Action{
																TextFunc: func() string { return locales.SessionsImport(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																OnPress:  func() { importProviderSession(app, s, func() {}) },
															},
														},
													}
												}),
										},
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID:   "import-session-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ImportSessionOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// realtimeVoiceOverlay renders Paseo's dedicated two-way voice session UI with animated live microphone volume bars.
func realtimeVoiceOverlay(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	barWeights := []float32{0.45, 0.72, 0.92, 1.0, 0.88, 0.65, 0.4}
	bars := make([]core.Node, 0, len(barWeights))
	for _, w := range barWeights {
		weight := w
		bars = append(bars, core.View{
			Style: core.Style{Width: core.Pt(8), CornerRadius: 4},
			StyleFunc: func() core.Style {
				lvl := app.VoiceLevel.Get()
				if app.VoiceRecording.Get() && lvl < 0.15 {
					lvl = 0.25
				}
				if app.VoiceSpeaking.Get() && lvl < 0.35 {
					lvl = 0.55
				}
				h := core.Points(10 + lvl*weight*46)
				bg := colors.Accent()
				if app.VoiceSpeaking.Get() {
					bg = theme.StatusSuccess(cx.Dark())
				} else if app.VoiceMuted.Get() {
					bg = colors.Faint()
				}
				return core.Style{Height: core.Pt(h), Background: bg}
			},
		})
	}

	statusLabel := func() string {
		if app.VoiceSpeaking.Get() {
			return locales.VoiceStateSpeaking(cx)
		}
		if app.VoiceMuted.Get() {
			return locales.VoiceStateMuted(cx)
		}
		switch app.Speech.Phase.Get() {
		case state.VoicePhasePreparing:
			return app.Speech.LocalStatus.Get()
		case state.VoicePhaseTranscribing:
			return locales.VoiceStateTranscribing(cx)
		case state.VoicePhaseWaiting:
			return locales.VoiceStateThinking(cx)
		}
		if ag := app.SelectedSession(); ag != nil && ag.Status == protocol.SessionStatusRunning {
			return locales.VoiceStateThinking(cx)
		}
		return locales.VoiceStateListening(cx)
	}

	return motion.Dialog{
		TestID:    "realtime-voice-overlay",
		Open:      app.VoiceOverlayOpen.Get,
		TitleFunc: func() string { return locales.VoiceOverlayTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.VoiceOverlayOpen.Set(open)
			if !open {
				app.Speech.CancelLocalDictation()
				app.StopAudioPlayback()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 16, Padding: core.Symmetric(12, 16), MinWidth: core.Pt(340)},
				Children: []core.Node{
					motion.Badge{TextFunc: statusLabel},
					// Live animated 7-bar audio level meter
					core.View{
						TestID: "voice-volume-meter",
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            6,
							Height:         core.Pt(64),
						},
						Children: bars,
					},
					theme.Textf(func() string {
						if txt := strings.TrimSpace(app.VoiceLiveTranscript.Get()); txt != "" {
							return txt
						}
						return app.ComposerDraft.Get()
					}, 13, ui.Regular, colors.Muted),
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TestID: "voice-overlay-mic-toggle",
								TextFunc: func() string {
									if app.Speech.Phase.Get() == state.VoicePhasePreparing {
										return locales.ActionCancel(cx)
									}
									if app.VoiceRecording.Get() {
										return locales.ComposerVoiceStop(cx)
									}
									return locales.ComposerVoice(cx)
								},
								Icon:    lucide.Mic,
								Variant: ui.ButtonPrimary,
								Size:    ui.SizeSmall,
								OnPress: func() {
									app.VoiceModeEnabled.Set(true)
									app.ToggleVoiceDictation(cx)
								},
							},
							motion.Action{
								TestID: "voice-overlay-mute",
								TextFunc: func() string {
									if app.VoiceMuted.Get() {
										return locales.VoiceUnmute(cx)
									}
									return locales.VoiceMute(cx)
								},
								Variant: ui.ButtonOutline,
								Size:    ui.SizeSmall,
								OnPress: func() { app.VoiceMuted.Update(func(v bool) bool { return !v }) },
							},
							motion.Action{
								TestID:   "voice-overlay-end",
								TextFunc: func() string { return locales.VoiceEndSession(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress: func() {
									app.Speech.CancelLocalDictation()
									if app.VoiceRecording.GetUntracked() {
										app.ToggleVoiceDictation(cx)
									}
									app.StopAudioPlayback()
									app.VoiceModeEnabled.Set(false)
									app.VoiceOverlayOpen.Set(false)
								},
							},
						},
					},
				},
			},
		},
	}
}

// workspaceRenameDialog is the workspace details dialog: it renames the workspace, edits its status comment (Orca worktree checkpoints), and says where the workspace came from and what it is nested under.
func workspaceRenameDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	draft := core.NewSignal(cx, "")
	comment := core.NewSignal(cx, "")
	// opened holds the title and comment the dialog showed when it opened, so saving sends only what the user edited.
	var opened state.WorkspaceDetailsDraft
	cx.Effect(func() {
		id := app.RenameWorkspaceID.Get()
		if id == "" {
			return
		}
		for _, w := range app.Workspaces.GetUntracked() {
			if w.ID == id {
				opened = state.WorkspaceDetailsDraft{OpenedTitle: w.Title, OpenedComment: w.Comment}
				draft.Set(w.Title)
				comment.Set(w.Comment)
				return
			}
		}
	})
	current := func() protocol.Workspace {
		id := app.RenameWorkspaceID.Get()
		for _, w := range app.Workspaces.Get() {
			if w.ID == id {
				return w
			}
		}
		return protocol.Workspace{}
	}
	origin := func() string {
		w := current()
		if w.ID == "" {
			return ""
		}
		parts := []string{state.WorkspaceProvenanceText(cx, w, app.Sessions.Get())}
		if w.ParentWorkspaceID != "" {
			for _, p := range app.Workspaces.Get() {
				if p.ID == w.ParentWorkspaceID {
					parts = append(parts, locales.WorkspaceNestedUnder(cx, p.Title))
				}
			}
		}
		return strings.Join(parts, " · ")
	}
	save := func() {
		d := opened
		d.Title, d.Comment = draft.GetUntracked(), comment.GetUntracked()
		app.SaveWorkspaceDetails(app.RenameWorkspaceID.GetUntracked(), d)
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return workspaceRenameSheet(cx, app, draft, comment, save)
	}
	return motion.Dialog{
		TestID:    "workspace-rename-dialog",
		Open:      func() bool { return app.RenameWorkspaceID.Get() != "" },
		TitleFunc: func() string { return locales.WorkspaceDetailsTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.RenameWorkspaceID.Set("")
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(320)},
				Children: []core.Node{
					// Visible labels name both fields, as the other workspace dialogs do; without them the comment field reads as a second, unnamed title box.
					modalField(cx, func() string { return locales.WorkspaceNameLabel(cx) }, "",
						motion.Input{
							TestID:    "workspace-rename-input",
							Value:     draft.Get,
							OnChange:  draft.Set,
							OnSubmit:  func(string) { save() },
							LabelFunc: func() string { return locales.WorkspaceNameLabel(cx) },
						}),
					modalField(cx, func() string { return locales.WorkspaceStatusComment(cx) }, "",
						motion.Input{
							TestID:          "workspace-comment-input",
							Value:           comment.Get,
							OnChange:        comment.Set,
							Multiline:       true,
							LabelFunc:       func() string { return locales.WorkspaceStatusComment(cx) },
							PlaceholderFunc: func() string { return locales.WorkspaceStatusCommentPlaceholder(cx) },
						}),
					core.Text{
						TestID:      "workspace-details-origin",
						ContentFunc: origin,
						MaxLines:    2,
						Style:       core.Style{FontSize: 12},
						StyleFunc:   theme.Colored(colors.Muted),
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.RenameWorkspaceID.Set("") },
							},
							motion.Action{
								TestID:   "workspace-rename-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  save,
							},
						},
					},
				},
			},
		},
	}
}

// projectEditDialog edits project name & worktree setup script.
func projectEditDialog(cx *core.Scope, app *state.AppState) core.Node {
	nameIn := core.NewSignal(cx, "")
	setupIn := core.NewSignal(cx, "")
	sharedIn := core.NewSignal(cx, "")
	cx.Effect(func() {
		id := app.EditingProjectID.Get()
		if id == "" {
			return
		}
		for _, p := range app.Projects.GetUntracked() {
			if p.ID == id {
				nameIn.Set(p.Name)
				setupIn.Set(p.WorktreeSetup)
				sharedIn.Set(shellkit.SharedPathsText(p.SharedPaths))
				return
			}
		}
	})
	save := func() {
		cl := app.Client()
		pid := app.EditingProjectID.GetUntracked()
		if cl == nil || pid == "" {
			return
		}
		var target protocol.Project
		found := false
		for _, p := range app.Projects.GetUntracked() {
			if p.ID == pid {
				target = p
				found = true
				break
			}
		}
		if !found {
			return
		}
		target.Name = strings.TrimSpace(nameIn.GetUntracked())
		target.WorktreeSetup = strings.TrimSpace(setupIn.GetUntracked())
		target.SharedPaths = shellkit.ParseSharedPaths(sharedIn.GetUntracked())
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if _, err := cl.UpdateProject(ctx, target); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() { app.EditingProjectID.Set("") })
			app.RefreshAll()
		}()
	}
	return motion.Dialog{
		TestID:    "project-edit-dialog",
		Open:      func() bool { return app.EditingProjectID.Get() != "" },
		TitleFunc: func() string { return locales.ProjectEditTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.EditingProjectID.Set("")
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, MinWidth: core.Pt(360)},
				Children: []core.Node{
					motion.Input{Value: nameIn.Get, OnChange: nameIn.Set, LabelFunc: func() string { return locales.ProjectsName(cx) }},
					motion.Input{Value: setupIn.Get, OnChange: setupIn.Set, LabelFunc: func() string { return locales.ProjectsWorktreeSetup(cx) }, Placeholder: "npm ci && go mod download"},
					motion.Input{Value: sharedIn.Get, OnChange: sharedIn.Set, LabelFunc: func() string { return locales.ProjectsSharedPaths(cx) }, Placeholder: "node_modules, .venv"},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { app.EditingProjectID.Set("") }},
							motion.Action{TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: save},
						},
					},
				},
			},
		},
	}
}

// shortcutsDialog presents all Kaji global & workspace keyboard shortcuts.
func shortcutsDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	query := core.NewSignal(cx, "")
	// Rows follow the live bindings, overrides included, and filter by action name or key (Paseo keyboard/shortcut-help-search.ts).
	visible := core.NewMemoFunc(cx, func() []state.ShortcutAction {
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		hasSpace := strings.ContainsRune(q, ' ')
		out := make([]state.ShortcutAction, 0, len(state.ShortcutActions))
		for _, a := range state.ShortcutActions {
			combo := app.Shell.ShortcutCombo(a.ID)
			if combo == "" {
				continue
			}
			if q != "" {
				lbl := shortcuts.Label(cx, a.ID)
				disp := shortcuts.Display(cx, combo)
				if !containsFoldLower(lbl, q) && !containsFoldLower(disp, q) && !containsFoldLower(combo, q) {
					if !hasSpace || !containsFoldLower(lbl+" "+disp+" "+combo, q) {
						continue
					}
				}
			}
			out = append(out, a)
		}
		return out
	}, nil).Get
	return motion.Dialog{
		TestID:    "shortcuts-dialog",
		Open:      app.ShortcutsDialogOpen.Get,
		TitleFunc: func() string { return locales.ShortcutsModalTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ShortcutsDialogOpen.Set(open)
		},
		Children: []core.Node{
			// The key that opened the dialog closes it again (shortcuts.dialog.toggle): the app-wide binding rests while the dialog covers the window, so the dialog binds the key itself.
			core.Dynamic(func(cx *core.Scope) core.Node {
				if combo := app.Shell.ShortcutCombo("shortcuts.dialog.toggle"); combo != "" {
					cx.OnKeyWith(combo, core.KeyOptions{When: core.KeyAlways}, func() { app.ShortcutsDialogOpen.Set(false) })
				}
				return core.Group{}
			}),
			core.View{
				Style: core.Style{Gap: 8, MinWidth: core.Pt(360)},
				Children: []core.Node{
					motion.Input{
						TestID:          "shortcuts-search",
						Value:           query.Get,
						OnChange:        query.Set,
						PlaceholderFunc: func() string { return locales.ShellSearchShortcuts(cx) },
						LabelFunc:       func() string { return locales.ShellSearchShortcuts(cx) },
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(380)},
						Children: []core.Node{
							core.Each(visible, func(a state.ShortcutAction) string { return a.ID },
								func(cx *core.Scope, item func() state.ShortcutAction, _ func() int) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 4), Borders: core.Edges{Bottom: 1}},
										StyleFunc: func() core.Style {
											return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
										},
										Children: []core.Node{
											theme.Textf(func() string { return shortcuts.Label(cx, item().ID) }, 12.5, ui.Regular, colors.Text),
											motion.Badge{TextFunc: func() string { return shortcuts.Display(cx, app.Shell.ShortcutCombo(item().ID)) }},
										},
									}
								}),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							motion.Action{
								TestID:   "shortcuts-customize",
								TextFunc: func() string { return locales.ShellCustomize(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress: func() {
									app.ShortcutsDialogOpen.Set(false)
									app.SettingsSection.Set("shortcuts")
									app.ActiveNav.Set(state.NavSettings)
								},
							},
							motion.Action{
								TestID:   "shortcuts-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ShortcutsDialogOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// selectedUsage is what the open session has used, the zero one while none is open (tracked).
func selectedUsage(app *state.AppState) protocol.SessionUsage {
	if ag := app.SelectedSession(); ag != nil && ag.Usage != nil {
		return *ag.Usage
	}
	return protocol.SessionUsage{}
}

// compactContext has the open session shorten what it holds.
func compactContext(app *state.AppState) {
	app.ContextWindowOpen.Set(false)
	app.SendPrompt("/compact")
}

// contextWindowDetailsDialog displays detailed token usage, cached tokens, context fill progress,
// and a one-click Compact Context trigger for the active session.
func contextWindowDetailsDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return contextWindowSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)
	metricRow := func(label func() string, value func() string) core.Node {
		return core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(6, 4),
				Borders:        core.Edges{Bottom: 1},
			},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				theme.Textf(label, 12.5, ui.Regular, colors.Muted),
				theme.Textf(value, 12.5, ui.Semibold, colors.Text),
			},
		}
	}

	usageOf := func() protocol.SessionUsage { return selectedUsage(app) }

	return motion.Dialog{
		TestID:    "context-window-dialog",
		Open:      app.ContextWindowOpen.Get,
		TitleFunc: func() string { return locales.ContextWindowTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(440), core.Pt(480)),
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ContextWindowOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100)},
				Children: []core.Node{
					// Progress bar
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(func() string {
										u := usageOf()
										if u.ContextWindowMaxTokens <= 0 {
											return "0 / —"
										}
										return usageview.CompactTokens(int64(u.ContextWindowUsed)) + " / " + usageview.CompactTokens(int64(u.ContextWindowMaxTokens)) + " tokens"
									}, 12, ui.Medium, colors.Text),
									theme.Textf(func() string {
										u := usageOf()
										if u.ContextWindowMaxTokens <= 0 {
											return "0%"
										}
										return fmt.Sprintf("%d%%", int(100*float64(u.ContextWindowUsed)/float64(u.ContextWindowMaxTokens)))
									}, 12, ui.Semibold, colors.Accent),
								},
							},
							core.View{
								Style:     core.Style{Height: core.Pt(8), Width: core.Pct(100), CornerRadius: 4},
								StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
								Children: []core.Node{
									core.View{
										Style: core.Style{Height: core.Pct(100), CornerRadius: 4},
										StyleFunc: func() core.Style {
											u := usageOf()
											pct := float32(0)
											if u.ContextWindowMaxTokens > 0 {
												pct = float32(100 * float64(u.ContextWindowUsed) / float64(u.ContextWindowMaxTokens))
												if pct > 100 {
													pct = 100
												}
											}
											fill := colors.Accent()
											if pct >= 85 {
												fill = core.RGB(0xdc2626)
											} else if pct >= 65 {
												fill = core.RGB(0xd97706)
											}
											return core.Style{Width: core.Pct(pct), Background: fill}
										},
									},
								},
							},
						},
					},
					core.View{
						Children: []core.Node{
							metricRow(func() string { return locales.ContextInputTokens(cx) }, func() string { return usageview.CompactTokens(int64(usageOf().InputTokens)) }),
							metricRow(func() string { return locales.ContextCachedTokens(cx) }, func() string { return usageview.CompactTokens(int64(usageOf().CachedInputTokens)) }),
							metricRow(func() string { return locales.ContextOutputTokens(cx) }, func() string { return usageview.CompactTokens(int64(usageOf().OutputTokens)) }),
							metricRow(func() string { return locales.ContextEstCost(cx) }, func() string { return usageview.Spend(usageOf().TotalCostUSD) }),
						},
					},
					usageview.AgentAccountUsage(cx, app, func() string {
						if ag := app.SelectedSession(); ag != nil {
							return ag.Provider
						}
						return ""
					}),
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
						Children: []core.Node{
							motion.Action{
								TestID:   "btn-compact-context",
								TextFunc: func() string { return locales.ContextCompactNow(cx) },
								Icon:     lucide.Sparkles,
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  func() { compactContext(app) },
							},
							motion.Action{
								TestID:   "context-window-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ContextWindowOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// readyProviders counts the providers that can run a session, and all of them (tracked).
func readyProviders(app *state.AppState) (ready, all int) {
	list := app.Providers.Get()
	for _, p := range list {
		if p.Status == protocol.ProviderStatusReady {
			ready++
		}
	}
	return ready, len(list)
}

// copyDiagnostics puts the client's side of the diagnostics on the clipboard as JSON.
func copyDiagnostics(cx *core.Scope, app *state.AppState) {
	var ready, all int
	cx.Untrack(func() { ready, all = readyProviders(app) })
	srv := app.ServerInfo.GetUntracked()
	b, _ := json.MarshalIndent(map[string]any{
		"appVersion":     core.App().Version,
		"goVersion":      runtime.Version(),
		"platform":       runtime.GOOS + "/" + runtime.GOARCH,
		"goroutines":     runtime.NumGoroutine(),
		"connection":     app.ConnStatus.GetUntracked(),
		"serverId":       srv.ServerID,
		"daemonVersion":  srv.Version,
		"providersReady": ready,
		"providersTotal": all,
		"workspaces":     len(app.Workspaces.GetUntracked()),
		"sessions":       len(app.Sessions.GetUntracked()),
		"hubHosts":       len(app.HubHosts.GetUntracked()),
	}, "", "  ")
	cx.SetClipboard(string(b))
	app.NotifyInfo(locales.DiagnosticsCopied(cx))
}

// diagnosticsDialog shows live Kaji daemon, transport, provider, and Go runtime diagnostics
// with one-click JSON export to clipboard.
func diagnosticsDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return diagnosticsSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)

	diagRow := func(label string, val func() string) core.Node {
		return core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(5, 4),
				Borders:        core.Edges{Bottom: 1},
			},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				theme.Text(label, 12, ui.Regular, colors.Muted),
				theme.Textf(val, 12, ui.Medium, colors.Text),
			},
		}
	}

	return motion.Dialog{
		TestID:    "diagnostics-dialog",
		Open:      app.DiagnosticsOpen.Get,
		TitleFunc: func() string { return locales.DiagnosticsTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(460), core.Pt(520)),
		OnOpenChange: func(open bool, _ base.Reason) {
			app.DiagnosticsOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100)},
				Children: []core.Node{
					core.View{
						Children: []core.Node{
							diagRow("Connection", app.ConnStatus.Get),
							diagRow("Server ID", func() string {
								if id := app.ServerInfo.Get().ServerID; id != "" {
									return id
								}
								return "—"
							}),
							diagRow("Platform", func() string { return runtime.GOOS + "/" + runtime.GOARCH + " · " + runtime.Version() }),
							diagRow("Goroutines", func() string { return fmt.Sprintf("%d", runtime.NumGoroutine()) }),
							diagRow("Providers", func() string {
								ready, all := readyProviders(app)
								return fmt.Sprintf("%d ready / %d total", ready, all)
							}),
							diagRow("Workspaces / Sessions", func() string {
								return fmt.Sprintf("%d workspaces · %d sessions", len(app.Workspaces.Get()), len(app.Sessions.Get()))
							}),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TestID:   "btn-copy-diagnostics",
										TextFunc: func() string { return locales.DiagnosticsCopy(cx) },
										Icon:     lucide.Copy,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress:  func() { copyDiagnostics(cx, app) },
									},
									motion.Action{
										TestID:   "btn-copy-daemon-diagnostics",
										TextFunc: func() string { return locales.DiagnosticsCopyDaemon(cx) },
										Icon:     lucide.FileText,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return app.ConnStatus.Get() != "connected" },
										OnPress:  func() { copyDaemonDiagnostics(cx, app) },
									},
								},
							},
							motion.Action{
								TestID:   "diagnostics-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.DiagnosticsOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

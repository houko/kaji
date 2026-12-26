package forms

import (
	"cmp"
	"context"
	"encoding/json"
	"math/bits"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type ModelBrowserEntry struct {
	Key             string
	ProviderID      string
	ProviderName    string
	ProviderExtends string
	Model           protocol.AgentModelDefinition
}

// ModelBrowserEntries are the models of every provider that answer query (tracked).
func ModelBrowserEntries(app *state.AppState, query string) []ModelBrowserEntry {
	q := ToLowerFast(strings.TrimSpace(query))
	providers := app.Providers.Get()
	if len(providers) == 0 {
		return nil
	}
	qASCII := IsASCII(q)
	qAnchor := -1
	if qASCII && q != "" {
		qAnchor = FindFoldAnchor(q)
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
				pMatch = ContainsFoldASCIIAnchored(pName, q, qAnchor)
			} else {
				pMatch = ContainsFoldLower(pName, q)
			}
		}
		for mi := range p.Models {
			m := &p.Models[mi]
			if !pMatch {
				if qASCII {
					if !ContainsFoldASCIIAnchored(m.Label, q, qAnchor) && !ContainsFoldASCIIAnchored(m.ID, q, qAnchor) {
						continue
					}
				} else if !ContainsFoldLower(m.Label, q) && !ContainsFoldLower(m.ID, q) {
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
	out := make([]ModelBrowserEntry, len(pairs))
	off := 0
	for i, pair := range pairs {
		p := &providers[pair.pi]
		m := &p.Models[pair.mi]
		pName := p.Label
		if pName == "" {
			pName = p.Provider
		}
		end := off + len(p.Provider) + 1 + len(m.ID)
		out[i] = ModelBrowserEntry{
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

// ChooseBrowsedModel puts the composer and the open session on e and closes the browser.
func ChooseBrowsedModel(app *state.AppState, e ModelBrowserEntry) {
	app.SelectModel(e.ProviderID, e.Model.ID)
	app.ModelBrowserOpen.Set(false)
}

// FavoriteEntries are the entries the user marked, in the order of the marks (tracked).
func FavoriteEntries(app *state.AppState, entries []ModelBrowserEntry) []ModelBrowserEntry {
	var out []ModelBrowserEntry
	for _, f := range app.FavoriteModels() {
		if i := slices.IndexFunc(entries, func(e ModelBrowserEntry) bool { return e.Key == f.Key() }); i >= 0 {
			out = append(out, entries[i])
		}
	}
	return out
}

// FavoriteLabel says what the star of e does.
func FavoriteLabel(cx *core.Scope, app *state.AppState, e ModelBrowserEntry) string {
	if app.IsFavoriteModel(e.ProviderID, e.Model.ID) {
		return locales.ModelFavoriteRemove(cx)
	}
	return locales.ModelFavoriteAdd(cx)
}

// markedStar is Lucide's star filled, so that a mark can be told without its color.
var markedStar = sync.OnceValue(func() *core.SVG {
	return core.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="currentColor" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.123 2.123 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.123 2.123 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.122 2.122 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.122 2.122 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.122 2.122 0 0 0 1.597-1.16z"/></svg>`))
})

// FavoriteStar is filled while e is marked.
func FavoriteStar(app *state.AppState, e ModelBrowserEntry) *core.SVG {
	if app.IsFavoriteModel(e.ProviderID, e.Model.ID) {
		return markedStar()
	}
	return lucide.Star()
}

// FilterSessions filters sessions by a pre-lowercased query q with a single output allocation.
func FilterSessions(sessions []protocol.ProviderSessionSummary, q string) []protocol.ProviderSessionSummary {
	if q == "" || len(sessions) == 0 {
		return sessions
	}
	qASCII := IsASCII(q)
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
		qAnchor := FindFoldAnchor(q)
		for i := range sessions {
			s := &sessions[i]
			if ContainsFoldASCIIAnchored(s.Title, q, qAnchor) || ContainsFoldASCIIAnchored(s.Provider, q, qAnchor) || ContainsFoldASCIIAnchored(s.Cwd, q, qAnchor) {
				mask[i>>6] |= 1 << (uint(i) & 63)
				matched++
			}
		}
	} else {
		for i := range sessions {
			s := &sessions[i]
			if ContainsFoldLower(s.Title, q) || ContainsFoldLower(s.Provider, q) || ContainsFoldLower(s.Cwd, q) {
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

// importSession goes on with s in the workspace the list was opened for and shows its conversation. done runs once the host has answered.
func ImportProviderSession(app *state.AppState, s protocol.ProviderSessionSummary, done func()) {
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

// SelectedUsage is what the open session has used, the zero one while none is open (tracked).
func SelectedUsage(app *state.AppState) protocol.SessionUsage {
	if ag := app.SelectedSession(); ag != nil && ag.Usage != nil {
		return *ag.Usage
	}
	return protocol.SessionUsage{}
}

// CompactContext has the open session shorten what it holds.
func CompactContext(app *state.AppState) {
	app.ContextWindowOpen.Set(false)
	app.SendPrompt("/compact")
}

// ReadyProviders counts the providers that can run a session, and all of them (tracked).
func ReadyProviders(app *state.AppState) (ready, all int) {
	list := app.Providers.Get()
	for _, p := range list {
		if p.Status == protocol.ProviderStatusReady {
			ready++
		}
	}
	return ready, len(list)
}

// CopyDiagnostics puts the client's side of the diagnostics on the clipboard as JSON.
func CopyDiagnostics(cx *core.Scope, app *state.AppState) {
	var ready, all int
	cx.Untrack(func() { ready, all = ReadyProviders(app) })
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

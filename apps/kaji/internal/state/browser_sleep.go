package state

import (
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// A page nobody looks at keeps running while it is one of the unseenPagesMax seen last, and for unseenPageLasts at most. Then its web view goes, and the tab loads its address again when it is shown or a session uses it.
const (
	unseenPagesMax  = 3
	unseenPageLasts = 20 * time.Minute
	// unseenPageAnswers is how long a page may take to say that it still does something for the user.
	unseenPageAnswers = 3 * time.Second
)

// pageBusyScript says whether a page plays something, or holds something typed that would go with it.
const pageBusyScript = `(function(){
var all=function(q){return Array.prototype.slice.call(document.querySelectorAll(q));};
return all('video,audio').some(function(m){return !m.paused&&!m.ended&&!m.muted&&m.volume>0;})
||all('input,textarea').some(function(e){return !/^(hidden|submit|button|reset|checkbox|radio|range|color|image|file)$/.test(e.type)&&e.value!==''&&e.value!==e.defaultValue;});
})()`

// pageRest is what decides which pages run. It is touched only on the UI goroutine.
type pageRest struct {
	// held are the tabs on screen, in use by a session or still delivering a file.
	held map[string]bool
	// seen is when a tab was held last, or came to be.
	seen map[string]time.Time
	// busy is until when a page that did something is left alone, and asked are those that have not answered yet.
	busy  map[string]time.Time
	asked map[string]bool
	// ended are the tabs whose web view went after it had loaded something.
	ended map[string]bool
	// stop ends the timer for the next tab that is due.
	stop func() bool
}

func newPageRest() pageRest {
	return pageRest{held: map[string]bool{}, seen: map[string]time.Time{}, busy: map[string]time.Time{}, asked: map[string]bool{}, ended: map[string]bool{}}
}

// Awake reports whether a tab has a running page (tracked).
func (b *BrowserState) Awake(id string) bool { return b.awake.Get()[id] }

// PagesRun reports whether any tab with an address has a running page (tracked).
func (b *BrowserState) PagesRun() bool {
	awake := b.awake.Get()
	return slices.ContainsFunc(b.Tabs.Get(), func(t BrowserTab) bool { return t.SourceURL != "" && awake[t.ID] })
}

// followSight lets the pages go that nobody has looked at for a while.
func (b *BrowserState) followSight(cx *core.Scope) {
	cx.Effect(func() {
		held, tabs := b.heldTabs(), b.Tabs.Get()
		cx.Untrack(func() { b.settle(held, tabs) })
	})
	cx.Cleanup(b.stopRest)
}

func (b *BrowserState) stopRest() {
	if b.rest.stop != nil {
		b.rest.stop()
		b.rest.stop = nil
	}
}

// heldTabs are the tabs whose pages have to run (tracked).
func (b *BrowserState) heldTabs() map[string]bool {
	held := map[string]bool{}
	if b.app.ActivePane.Get() == PaneBrowser || b.app.SplitPane.Get() == PaneBrowser {
		held[b.Active.Get()[b.app.SelectedWorkspaceID.Get()]] = true
	}
	for _, use := range b.uses.Get() {
		held[use.tab] = true
	}
	for _, d := range b.Downloads.Get() {
		if d.State == core.WebDownloadStarted {
			held[d.TabID] = true
		}
	}
	return held
}

// settle notes which tabs are held, and asks the others that are too many or too old to go.
func (b *BrowserState) settle(held map[string]bool, tabs []BrowserTab) {
	r, now := &b.rest, b.app.Scope.Now()
	was, awake := b.awake.GetUntracked(), map[string]bool{}
	open := make(map[string]bool, len(tabs))
	var unseen []string
	var next time.Time
	due := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for _, t := range tabs {
		id := t.ID
		open[id] = true
		_, known := r.seen[id]
		if held[id] || r.held[id] || !known {
			r.seen[id] = now
		}
		switch {
		case held[id]:
			awake[id] = true
		case r.asked[id]:
			awake[id] = true
		case was[id] && now.Before(r.busy[id]):
			awake[id] = true
			due(r.busy[id])
		case was[id] || !known:
			awake[id] = true
			unseen = append(unseen, id)
		}
	}
	gone := func(id string, _ time.Time) bool { return !open[id] }
	maps.DeleteFunc(r.seen, gone)
	maps.DeleteFunc(r.busy, gone)
	maps.DeleteFunc(r.ended, func(id string, _ bool) bool { return !open[id] })
	r.held = held
	if !maps.Equal(was, awake) {
		b.awake.Set(awake)
	}
	slices.SortStableFunc(unseen, func(x, y string) int { return r.seen[y].Compare(r.seen[x]) })
	for i, id := range unseen {
		if until := r.seen[id].Add(unseenPageLasts); i < unseenPagesMax && now.Before(until) {
			due(until)
		} else {
			b.askToRest(id)
		}
	}
	b.stopRest()
	if !next.IsZero() {
		r.stop = b.app.Scope.AfterFunc(next.Sub(now), b.settleNow)
	}
}

func (b *BrowserState) settleNow() {
	b.app.Scope.Untrack(func() { b.settle(b.heldTabs(), b.Tabs.Get()) })
}

// askToRest ends a tab's page unless it does something for the user. One that does not answer ends as well.
func (b *BrowserState) askToRest(id string) {
	r, ref := &b.rest, b.refs[id]
	if ref == nil {
		b.sleep(id)
		return
	}
	r.asked[id] = true
	var stop func() bool
	answer := func(busy bool) {
		if !r.asked[id] {
			return
		}
		stop()
		delete(r.asked, id)
		switch {
		case r.held[id]:
		case busy:
			r.busy[id] = b.app.Scope.Now().Add(unseenPageLasts)
			b.settleNow()
		default:
			b.sleep(id)
		}
	}
	stop = b.app.Scope.AfterFunc(unseenPageAnswers, func() { answer(false) })
	ref.Evaluate(pageBusyScript, func(out string, err error) { answer(err == nil && out == "true") })
}

func (b *BrowserState) sleep(id string) {
	b.awake.Update(func(m map[string]bool) map[string]bool {
		next := maps.Clone(m)
		delete(next, id)
		return next
	})
}

// wake has a tab's page run, as a session is about to use it.
func (b *BrowserState) wake(id string) {
	b.rest.seen[id] = b.app.Scope.Now()
	if b.awake.GetUntracked()[id] {
		return
	}
	b.awake.Update(func(m map[string]bool) map[string]bool {
		next := maps.Clone(m)
		next[id] = true
		return next
	})
}

// pageEnded follows a tab whose web view went.
func (b *BrowserState) pageEnded(id string) {
	b.refStore.Clear(id)
	t, ok := b.Tab(id)
	if !ok || t.Away || t.SourceURL == "" {
		return
	}
	b.rest.ended[id] = true
	b.updateTab(id, func(t *BrowserTab) { t.Loading, t.CanGoBack, t.CanGoForward = false, false, false })
	if !b.rest.held[id] {
		b.sleep(id)
	}
}

// pageStarts has a new web view of a tab go on where the one before it had got to.
func (b *BrowserState) pageStarts(id string) {
	if !b.rest.ended[id] {
		return
	}
	delete(b.rest.ended, id)
	if t, ok := b.Tab(id); ok && !t.Away {
		if src, _ := b.source(id, t.URL); src != "" && src != t.SourceURL {
			b.updateTab(id, func(t *BrowserTab) { t.SourceURL = src })
		}
	}
}

package state

import (
	"net/url"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// recentPagesMax is how many pages the browser remembers, over all profiles.
	recentPagesMax = 300
	// recentPagesShown is how many of them the address bar offers at once.
	recentPagesShown = 8
)

// RecentPage is a web page the user was at. It stays on this device.
type RecentPage struct {
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	// Profile is the browser profile it was open in, "" for the default one. The others do not show it.
	Profile string `json:"profile,omitempty"`
}

// Name is what the page calls itself, else its address.
func (p RecentPage) Name() string {
	if p.Title != "" {
		return p.Title
	}
	return bareURL(p.URL)
}

// Address is where the page is, in short; "" when Name says it already.
func (p RecentPage) Address() string {
	if p.Title == "" {
		return ""
	}
	return bareURL(p.URL)
}

// bareURL is an address as people type it: without the scheme, www. and the slash at the end.
func bareURL(raw string) string {
	s := raw
	if _, rest, ok := strings.Cut(s, "://"); ok {
		s = rest
	}
	return strings.TrimSuffix(strings.TrimPrefix(s, "www."), "/")
}

// notePage puts the page a tab is at before the other recent ones. The pages of sessions are not where the user went.
func (b *BrowserState) notePage(id, title string) {
	t, ok := b.Tab(id)
	if !ok || t.Failed != "" || t.BySession || b.inUseBySession(id) {
		return
	}
	u, err := url.Parse(t.URL)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return
	}
	page := RecentPage{URL: t.URL, Title: strings.TrimSpace(title), Profile: t.Profile}
	if u.User != nil {
		u.User = nil
		page.URL = u.String()
	}
	list := b.recent.GetUntracked()
	next := append(make([]RecentPage, 0, len(list)+1), page)
	for _, p := range list {
		if p.URL != page.URL || p.Profile != page.Profile {
			next = append(next, p)
		} else if page.Title == "" {
			next[0].Title = p.Title
		}
	}
	if len(list) == 0 || list[0] != next[0] {
		b.setRecent(next[:min(len(next), recentPagesMax)])
	}
}

func (b *BrowserState) inUseBySession(tabID string) bool {
	for _, use := range b.uses.GetUntracked() {
		if use.tab == tabID {
			return true
		}
	}
	return false
}

// setRecent keeps list. When the device cannot store it, the address bar only goes on offering what it did.
func (b *BrowserState) setRecent(list []RecentPage) { _ = b.recent.Set(list) }

// ForgetPage takes a page off the recent ones.
func (b *BrowserState) ForgetPage(page RecentPage) {
	b.setRecent(slices.DeleteFunc(slices.Clone(b.recent.GetUntracked()), func(p RecentPage) bool { return p.URL == page.URL && p.Profile == page.Profile }))
}

func (b *BrowserState) forgetPagesOf(profile string) {
	b.setRecent(slices.DeleteFunc(slices.Clone(b.recent.GetUntracked()), func(p RecentPage) bool { return p.Profile == profile }))
}

// RecentPages are the pages to offer in a tab of a profile that is at current: the last ones for an empty query, else those whose address starts with it before those that have it anywhere in the address or the title (tracked).
func (b *BrowserState) RecentPages(profile, query, current string) []RecentPage {
	query = strings.ToLower(strings.TrimSpace(query))
	bare := bareURL(query)
	var first, later []RecentPage
	for _, p := range b.recent.Get() {
		address := strings.ToLower(bareURL(p.URL))
		switch {
		case p.Profile != profile || p.URL == current || query != "" && address == bare:
		case strings.HasPrefix(address, bare):
			first = append(first, p)
		case strings.Contains(address, bare) || strings.Contains(strings.ToLower(p.Title), query):
			later = append(later, p)
		}
	}
	first = append(first, later...)
	return first[:min(len(first), recentPagesShown)]
}

// newRecentPages reads what the last run remembered.
func newRecentPages(cx *core.Scope) *core.Persisted[[]RecentPage] {
	return core.NewPersisted(cx, "kaji.browserRecent", []RecentPage{}, core.PersistOptions{})
}

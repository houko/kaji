package state

import (
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// maxProfileName is how many characters the name of a browser profile keeps.
const maxProfileName = 40

// BrowserProfile is a set of sign-ins of the browser. The web view keeps its cookies and site data under ID on this device, apart from those of the other profiles and of the default one, whose ID is "".
type BrowserProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Leaving marks one the user deleted whose data may still be there. It shows nowhere, and the next start tries again.
	Leaving bool `json:"leaving,omitempty"`
}

// Profiles are the profiles the user made, the oldest first (tracked).
func (b *BrowserState) Profiles() []BrowserProfile { return staying(b.profiles.Get()) }

func staying(list []BrowserProfile) []BrowserProfile {
	return slices.DeleteFunc(slices.Clone(list), func(p BrowserProfile) bool { return p.Leaving })
}

// ProfileName is the name of a profile (tracked).
func (b *BrowserState) ProfileName(id string) string {
	for _, p := range b.profiles.Get() {
		if p.ID == id {
			return p.Name
		}
	}
	return locales.BrowserProfileDefault(b.app.Scope)
}

func profileName(raw string) string {
	name := strings.Join(strings.Fields(raw), " ")
	if r := []rune(name); len(r) > maxProfileName {
		name = strings.TrimSpace(string(r[:maxProfileName]))
	}
	return name
}

// ProfileNameFits reports whether raw can name the profile id, or a new one for "": it says something and no other profile has it (tracked).
func (b *BrowserState) ProfileNameFits(id, raw string) bool {
	name := profileName(raw)
	return name != "" && !strings.EqualFold(name, locales.BrowserProfileDefault(b.app.Scope)) && !slices.ContainsFunc(b.Profiles(), func(p BrowserProfile) bool { return p.ID != id && strings.EqualFold(p.Name, name) })
}

// AddProfile makes a profile, which is signed in nowhere, and returns its ID.
func (b *BrowserState) AddProfile(name string) string {
	p := BrowserProfile{ID: uuid.NewString(), Name: profileName(name)}
	b.setProfiles(append(slices.Clone(b.profiles.GetUntracked()), p))
	return p.ID
}

// RenameProfile gives a profile another name. What it holds stays.
func (b *BrowserState) RenameProfile(id, name string) {
	b.changeProfile(id, func(p *BrowserProfile) { p.Name = profileName(name) })
}

func (b *BrowserState) changeProfile(id string, change func(*BrowserProfile)) {
	list := slices.Clone(b.profiles.GetUntracked())
	for i := range list {
		if list[i].ID == id {
			change(&list[i])
		}
	}
	b.setProfiles(list)
}

func (b *BrowserState) setProfiles(list []BrowserProfile) {
	if err := b.profiles.Set(list); err != nil {
		b.app.NotifyError(err.Error())
	}
}

// UseProfile shows the page of a tab with the sign-ins of another profile. The web view takes them only when it is made, so the tab gets a new one and loses its way back.
func (b *BrowserState) UseProfile(tabID, profile string) {
	tab, ok := b.Tab(tabID)
	if !ok || tab.Profile == profile {
		return
	}
	b.refStore.Clear(tabID)
	b.updateTab(tabID, func(t *BrowserTab) { t.Profile, t.CanGoBack, t.CanGoForward = profile, false, false })
	if tab.SourceURL != "" && !tab.Away {
		b.load(tabID, tab.URL)
	}
}

// SignOut deletes the cookies and site data of one profile, "" for the default one, and loads its pages again.
func (b *BrowserState) SignOut(profile string) {
	cx := b.app.Scope
	name := core.Untracked(cx, func() string { return b.ProfileName(profile) })
	cx.ClearWebsiteDataIn(profile, func(err error) {
		if err != nil {
			b.app.NotifyError(locales.BrowserProfileSignOutFailed(cx, name, err.Error()))
			return
		}
		for _, t := range b.Tabs.GetUntracked() {
			if ref := b.refs[t.ID]; ref != nil && t.Profile == profile && t.SourceURL != "" {
				ref.Reload()
			}
		}
		b.app.NotifyInfo(locales.BrowserProfileSignedOut(cx, name))
	})
}

// DeleteProfile closes the tabs of a profile and deletes what it holds. If that fails, the profile is there again.
func (b *BrowserState) DeleteProfile(id string) {
	if id == "" {
		return
	}
	for _, t := range b.Tabs.GetUntracked() {
		if t.Profile == id {
			b.removeTab(t.ID)
		}
	}
	b.closed.Set(slices.DeleteFunc(slices.Clone(b.closed.GetUntracked()), func(c closedTab) bool { return c.tab.Profile == id }))
	b.forgetPagesOf(id)
	b.changeProfile(id, func(p *BrowserProfile) { p.Leaving = true })
	b.eraseProfile(id)
}

// eraseProfile deletes the data of a profile that is Leaving, once its web views are gone.
func (b *BrowserState) eraseProfile(id string) {
	cx := b.app.Scope
	name := core.Untracked(cx, func() string { return b.ProfileName(id) })
	cx.Post(func() {
		cx.DeleteWebsiteDataStore(id, func(err error) {
			if err != nil {
				b.changeProfile(id, func(p *BrowserProfile) { p.Leaving = false })
				b.app.NotifyError(locales.BrowserProfileDeleteFailed(cx, name, err.Error()))
				return
			}
			b.setProfiles(slices.DeleteFunc(slices.Clone(b.profiles.GetUntracked()), func(p BrowserProfile) bool { return p.ID == id }))
			b.app.NotifyInfo(locales.BrowserProfileDeleted(cx, name))
		})
	})
}

// eraseLeftProfiles deletes what a profile holds whose deletion the end of the app cut off.
func (b *BrowserState) eraseLeftProfiles() {
	for _, p := range b.profiles.GetUntracked() {
		if p.Leaving {
			b.eraseProfile(p.ID)
		}
	}
}

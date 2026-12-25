// Package pet is the desktop pet: one of the Studio's own characters in a small see-through window over the other apps, acting out what the sessions are doing.
package pet

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Characters are who the pet can be, by their names in the Studio's art.
var Characters = [...]string{"mira", "ken", "luna", "scout", "maker", "pilot", "ceo"}

// Character is a saved choice, or the first character for one there is no art of.
func Character(id string) string {
	switch id {
	case "mira", "ken", "luna", "scout", "maker", "pilot", "ceo":
		return id
	default:
		return Characters[0]
	}
}

// CharacterName is a character's name in the app's language.
func CharacterName(cx *core.Scope, id string) string {
	switch id {
	case "ken":
		return "Ken"
	case "luna":
		return "Luna"
	case "scout":
		return locales.PetScout(cx)
	case "maker":
		return locales.PetMaker(cx)
	case "pilot":
		return locales.PetPilot(cx)
	case "ceo":
		return locales.PetCeo(cx)
	}
	return "Mira"
}

// Available reports whether this computer can show the pet (tracked): its window has to be see-through and stand where the user puts it, above the other windows. Wayland gives an app no say in the last two, and focuses the window as it shows, so there the pet is not offered.
func Available(cx *core.Scope) bool {
	caps := desktop.Capabilities(cx)
	return Supported && desktop.IsAvailable(cx) && caps.Transparent && caps.Place && caps.Level
}

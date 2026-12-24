//go:build !js && !ios && !android

package pet

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/nsgo-dev/nsgo-pet/pet"
)

// art holds a pack for each character, which art/build.py renders. Phones and the web have no pet, so their builds leave them out.
//
//go:embed art/*/*.json art/*/sheets
var art embed.FS

// Supported reports whether this build carries the pet.
const Supported = true

// packs are the characters' packs by name.
var packs = sync.OnceValue(func() map[string]*pet.Pack {
	files, err := fs.Sub(art, "art")
	if err != nil {
		panic(err)
	}
	list, err := pet.Load(files, "")
	if err != nil {
		panic(err)
	}
	byName := make(map[string]*pet.Pack, len(list))
	for _, p := range list {
		byName[p.ID] = p
	}
	return byName
})

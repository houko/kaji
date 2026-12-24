//go:build !js && !ios && !android

package pet

import "embed"

// art holds the sprite sheets art/build.py renders. Phones and the web have no pet, so their builds leave them out.
//
//go:embed art/*.webp
var art embed.FS

// Supported reports whether this build carries the pet.
const Supported = true

// sheet returns the encoded sprite sheet of a character's clip.
func sheet(character, clip string) []byte {
	data, err := art.ReadFile("art/" + character + "-" + clip + ".webp")
	if err != nil {
		panic(err)
	}
	return data
}

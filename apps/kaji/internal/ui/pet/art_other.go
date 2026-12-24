//go:build js || ios || android

package pet

// Supported reports whether this build carries the pet.
const Supported = false

func sheet(string, string) []byte { return nil }

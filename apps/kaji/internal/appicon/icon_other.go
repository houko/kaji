//go:build !darwin || ios

package appicon

const Supported = false

func Apply(string) error { return nil }
func PNG(string) []byte  { return nil }

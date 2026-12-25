//go:build (!darwin && !linux) && !js

package autoreview

func resolvePathPlatform(p string) string {
	return resolvePathFallback(p)
}

func resolvePathWithinRoot(cleanP, cleanRoot string) (realP, realRoot string, ok bool) {
	return "", "", false
}

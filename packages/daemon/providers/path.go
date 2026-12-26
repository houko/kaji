//go:build !js

package providers

import "strings"

// addPathEntries returns path with the folders of stored that it lacks at its end, as Windows compares and separates them.
func addPathEntries(path, stored string) string {
	key := func(dir string) string { return strings.ToLower(strings.TrimRight(strings.Trim(dir, `"`), `\/`)) }
	have := make(map[string]bool)
	for dir := range strings.SplitSeq(path, ";") {
		have[key(dir)] = true
	}
	var b strings.Builder
	b.WriteString(path)
	for dir := range strings.SplitSeq(stored, ";") {
		k := key(strings.TrimSpace(dir))
		if k == "" || have[k] {
			continue
		}
		have[k] = true
		if b.Len() > 0 && !strings.HasSuffix(b.String(), ";") {
			b.WriteByte(';')
		}
		b.WriteString(strings.TrimSpace(dir))
	}
	return b.String()
}

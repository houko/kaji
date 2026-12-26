package state

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// SystemFonts lists the fonts of this computer; tests replace it.
var SystemFonts = core.SystemFonts

// CodeFamily is the font family code is shown in (tracked): the font chosen in the settings, before the system's monospaced one, which also draws what a chosen font lacks or shows everything when it is no longer installed.
func (s *AppState) CodeFamily() string {
	if name := s.CodeFont.Get(); name != "" {
		return `"` + strings.ReplaceAll(name, `"`, "") + `", ` + core.FontMonospace
	}
	return core.FontMonospace
}

// MonospacedFonts are the names of this computer's monospaced fonts that have the letters code is written in, sorted. Fonts of emoji and symbols are monospaced as well. It asks the system, so call it off the UI goroutine.
func MonospacedFonts() []string {
	var names []string
	for _, f := range SystemFonts() {
		if f.Monospace && f.Latin {
			names = append(names, f.Name)
		}
	}
	return names
}

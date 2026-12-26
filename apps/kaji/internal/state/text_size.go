package state

import "github.com/nsgo-dev/nsgo/core"

// DefaultInterfaceSize is the interface size at which texts show at the sizes they are written with.
const DefaultInterfaceSize = 14

// InterfaceScale is how much larger than at DefaultInterfaceSize the user wants texts (tracked). It counts on top of the system's text size.
func (s *AppState) InterfaceScale() float32 {
	return float32(s.InterfaceSize.Get()) / DefaultInterfaceSize
}

// CodeFontSize is the font size to give a text of code so that it shows at the code size (tracked): every text is scaled by InterfaceScale, which the code size replaces. A terminal takes the code size itself, since its cells are drawn on a canvas that no text scale reaches.
func (s *AppState) CodeFontSize() core.Points {
	return core.Points(float32(s.CodeSize.Get()) / s.InterfaceScale())
}

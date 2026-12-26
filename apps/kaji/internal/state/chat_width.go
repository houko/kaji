package state

import "github.com/nsgo-dev/nsgo/core"

// Widths of a conversation in the settings (ChatUXState.Width).
const (
	ChatWidthStandard = "standard"
	ChatWidthWide     = "wide"
	ChatWidthFull     = "full"
)

const chatWidePoints core.Points = 1040

// ColumnWidth is the greatest width of a conversation and its composer (tracked), standard where the setting is not changed; 0 lets them fill the pane.
func (u *ChatUXState) ColumnWidth(standard core.Points) core.Points {
	switch u.Width.Get() {
	case ChatWidthWide:
		return chatWidePoints
	case ChatWidthFull:
		return 0
	}
	return standard
}

// MaxWidth is ColumnWidth as a style's MaxWidth (tracked).
func (u *ChatUXState) MaxWidth(standard core.Points) core.Length {
	if w := u.ColumnWidth(standard); w > 0 {
		return core.Pt(w)
	}
	return core.Pct(100)
}

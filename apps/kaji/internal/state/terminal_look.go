package state

import (
	"os"

	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/base/terminal"
)

// TerminalLook is how this device draws terminals. The zero value is Kaji's own look.
type TerminalLook struct {
	// Font is a font family, the platform's fixed-pitch font when empty.
	Font string `json:"font,omitempty"`
	// Size is the font size in points, the code size when zero.
	Size float64 `json:"size,omitempty"`
	// DarkTheme and LightTheme name Ghostty themes for dark and light appearances, Kaji's colors when empty.
	DarkTheme  string `json:"darkTheme,omitempty"`
	LightTheme string `json:"lightTheme,omitempty"`
	// Cursor is a TerminalCursor constant, a block when empty.
	Cursor string `json:"cursor,omitempty"`
	// SteadyCursor stops the cursor from blinking.
	SteadyCursor bool `json:"steadyCursor,omitempty"`
	// Contrast is the least contrast ratio of text to what is behind it, up to 21. Zero keeps the colors that programs choose.
	Contrast float64 `json:"contrast,omitempty"`
}

// The cursor shapes, named as the configs of other terminals import them.
const (
	TerminalCursorBlock     = "block"
	TerminalCursorBar       = "bar"
	TerminalCursorUnderline = "underline"
)

// UpdateTerminalLook changes the terminals' look with fn.
func (s *AppState) UpdateTerminalLook(fn func(*TerminalLook)) {
	look := s.TerminalLook.GetUntracked()
	fn(&look)
	_ = s.TerminalLook.Set(look)
}

// apply writes the look over st, whose font and font size are those of code.
func (l TerminalLook) apply(st *workspace.Settings) {
	if l.Font != "" {
		st.FontFamily = l.Font
	}
	if l.Size > 0 {
		st.FontSize = l.Size
	}
	st.DarkColors, st.LightColors = terminalColors(l.DarkTheme, terminal.DarkTheme), terminalColors(l.LightTheme, terminal.LightTheme)
	switch l.Cursor {
	case TerminalCursorBar:
		st.Cursor = workspace.CursorBar
	case TerminalCursorUnderline:
		st.Cursor = workspace.CursorUnderline
	default:
		st.Cursor = workspace.CursorBlock
	}
	st.SteadyCursor = l.SteadyCursor
	st.MinimumContrast = l.Contrast
}

// terminalColors are those of the Ghostty theme name, or fallback's when it is empty or gone.
func terminalColors(name string, fallback func() *terminal.Theme) *terminal.Theme {
	if name != "" {
		if th, err := terminal.GhosttyTheme(name); err == nil {
			return th
		}
	}
	return fallback()
}

// TerminalApp is another terminal app whose look Kaji can take over.
type TerminalApp struct{ ID, Name string }

// TerminalApps are the terminal apps that have a config on this computer.
func TerminalApps() []TerminalApp {
	var found []TerminalApp
	for _, a := range []TerminalApp{{"ghostty", "Ghostty"}, {"kitty", "Kitty"}, {"alacritty", "Alacritty"}} {
		if info, err := os.Stat(config.DefaultExternalConfigPath(a.ID)); err == nil && info.Mode().IsRegular() {
			found = append(found, a)
		}
	}
	return found
}

// ImportTerminalLook takes over what the config of terminal app id says about the look, and keeps the rest.
func (s *AppState) ImportTerminalLook(id string) error {
	imp, err := config.ImportExternalConfig(id, "")
	if err != nil {
		return err
	}
	s.UpdateTerminalLook(func(l *TerminalLook) { l.take(imp.Settings) })
	return nil
}

// take writes imported settings over the look. A theme that this computer does not have is left out.
func (l *TerminalLook) take(settings map[string]any) {
	set := func(key string, to *string) {
		if v, ok := settings[key].(string); ok && v != "" {
			*to = v
		}
	}
	theme := func(key string, to *string) {
		if v, ok := settings[key].(string); ok {
			if _, err := terminal.GhosttyTheme(v); err == nil {
				*to = v
			}
		}
	}
	set("font_family", &l.Font)
	theme("dark_theme", &l.DarkTheme)
	theme("light_theme", &l.LightTheme)
	set("cursor_style", &l.Cursor)
	if v, ok := settings["font_size"].(float64); ok {
		l.Size = v
	}
	if v, ok := settings["cursor_blink"].(bool); ok {
		l.SteadyCursor = !v
	}
	// A ratio of 1 is that of a color with itself, which every text has.
	if v, ok := settings["minimum_contrast"].(float64); ok {
		if l.Contrast = v; v <= 1 {
			l.Contrast = 0
		}
	}
}

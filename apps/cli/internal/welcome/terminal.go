//go:build !js

package welcome

import (
	"image/color"
	"os"
	"runtime"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// palette is how many colors the terminal shows.
type palette int

const (
	noColor palette = iota
	color16
	color256
	trueColor
)

func (p palette) convert(c color.Color) ansi.Color {
	if c == muted {
		// The nearest colors are a violet and a blue.
		switch p {
		case color16:
			return ansi.BrightBlack
		case color256:
			return ansi.IndexedColor(245)
		}
	}
	if c == amber && p == color16 {
		// The nearest color is red, which is for failures.
		return ansi.Yellow
	}
	switch p {
	case color16:
		return ansi.Convert16(c)
	case color256:
		return ansi.Convert256(c)
	}
	return c
}

func (p palette) apply(s ansi.Style, text string) string {
	if p == noColor {
		return text
	}
	return s.Styled(text)
}

// terminal says how the welcome is drawn. Its zero value is for a file, a pipe and a terminal that can only print lines.
type terminal struct {
	rich   bool
	width  int
	height int
	colors palette
}

// detect reads only the environment and the size of the window. It never asks the terminal a question, which one that does not answer would turn into a wait.
func detect(out *os.File, getenv func(string) string) terminal {
	fd := int(out.Fd())
	if !term.IsTerminal(fd) || getenv("TERM") == "dumb" || !utf8Locale(getenv) {
		return terminal{}
	}
	// An older Windows console prints the control sequences as text.
	if runtime.GOOS == "windows" && getenv("WT_SESSION") == "" && getenv("TERM") == "" {
		return terminal{}
	}
	t := terminal{rich: true, width: 80, height: 24, colors: colorsOf(getenv)}
	if w, h, err := term.GetSize(fd); err == nil && w > 0 && h > 0 {
		t.width, t.height = w, h
	}
	return t
}

func colorsOf(getenv func(string) string) palette {
	if getenv("NO_COLOR") != "" {
		return noColor
	}
	switch strings.ToLower(getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return trueColor
	}
	if name := getenv("TERM"); getenv("WT_SESSION") != "" || strings.HasSuffix(name, "-direct") {
		return trueColor
	} else if strings.Contains(name, "256color") {
		return color256
	}
	return color16
}

// utf8Locale is false only when the environment names another character set. Over SSH it often names none.
func utf8Locale(getenv func(string) string) bool {
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := strings.ToLower(getenv(name)); v != "" {
			return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
		}
	}
	return true
}

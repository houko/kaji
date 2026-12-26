package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
)

func TestCodeFamily(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	s := &AppState{Scope: cx, CodeFont: core.NewPersisted(cx, "kaji.codeFont", "", core.PersistOptions{})}
	if got := s.CodeFamily(); got != core.FontMonospace {
		t.Errorf("without a chosen font code is shown in %q", got)
	}
	_ = s.CodeFont.Set("Fira Code")
	if got, want := s.CodeFamily(), `"Fira Code", monospace`; got != want {
		t.Errorf("CodeFamily() = %q, want %q", got, want)
	}
}

func TestMonospacedFonts(t *testing.T) {
	old := SystemFonts
	t.Cleanup(func() { SystemFonts = old })
	SystemFonts = func() []core.SystemFontFamily {
		return []core.SystemFontFamily{{Name: "Courier New", Monospace: true, Latin: true}, {Name: "Helvetica", Latin: true}, {Name: "Menlo", Monospace: true, Latin: true}, {Name: "Noto Color Emoji", Monospace: true}}
	}
	if got, want := MonospacedFonts(), []string{"Courier New", "Menlo"}; !slices.Equal(got, want) {
		t.Errorf("MonospacedFonts() = %q, want %q", got, want)
	}
}

// A terminal takes the code font until it has a font of its own.
func TestTerminalTakesTheCodeFont(t *testing.T) {
	st := workspace.Settings{FontFamily: `"Fira Code", monospace`}
	TerminalLook{}.apply(&st)
	if st.FontFamily != `"Fira Code", monospace` {
		t.Errorf("a terminal without a font of its own uses %q", st.FontFamily)
	}
	TerminalLook{Font: "Menlo"}.apply(&st)
	if st.FontFamily != "Menlo" {
		t.Errorf("a terminal with a font of its own uses %q", st.FontFamily)
	}
}

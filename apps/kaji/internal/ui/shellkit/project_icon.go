package shellkit

import (
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

// projectIconSide is the size of a project's mark in its section header.
const projectIconSide core.Points = 16

// ProjectMark is a project's own icon, found among its files by its host, or the first letter of its name on a tile while there is none, so each project's header lines up.
func ProjectMark(cx *core.Scope, app *state.AppState, prefix, projectID string, name func() string) core.Node {
	colors := ui.ColorsOf(cx)
	box := core.Style{Width: core.Pt(projectIconSide), Height: core.Pt(projectIconSide), FlexShrink: core.NoShrink}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		icon := app.ProjectIcon(projectID)
		switch {
		case icon.SVG != nil:
			return core.SVGView{TestID: prefix + "-project-icon-" + projectID, SVG: icon.SVG, Style: box}
		case len(icon.PNG) > 0:
			s := box
			s.CornerRadius = 3
			return core.Image{TestID: prefix + "-project-icon-" + projectID, Source: core.ImageSource{Data: icon.PNG}, ResizeMode: core.Contain, Style: s}
		}
		s := box
		s.CornerRadius = 4
		s.AlignItems, s.JustifyContent = core.AlignCenter, core.JustifyCenter
		return core.View{
			TestID:    prefix + "-project-initial-" + projectID,
			Style:     s,
			StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
			Children: []core.Node{core.Text{
				ContentFunc: func() string { return projectInitial(name()) },
				Style:       core.Style{FontSize: 9.5, FontWeight: core.FontWeightSemibold},
				StyleFunc:   theme.Colored(colors.Muted),
			}},
		}
	})
}

// projectInitial is the first letter of a project's name, in upper case.
func projectInitial(name string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if r == utf8.RuneError {
		return ""
	}
	return strings.ToUpper(string(r))
}

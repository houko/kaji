package review

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PhoneText is Markdown in the type of the conversation. Selectable text goes to selection as the user selects.
func PhoneText(cx *core.Scope, app *state.AppState, text func() string, streaming, selectable bool, selection func(core.TextSelection)) core.Node {
	colors := phone.ColorsOf(cx)
	return reading.Text(cx, app, ui.TextView{
		MarkdownFunc: text, Options: textview.Options{Streaming: streaming}, FadeIn: 140 * time.Millisecond, Selectable: selectable, OnTextSelection: selection,
		OnLinkPress:  func(e textview.LinkPressEvent) { reviewdata.OpenReplyLink(app, e.URL) },
		LinkMenu:     reviewdata.WebLinkMenu(cx, app),
		RenderImage:  func(cx *core.Scope, img textview.Image) core.Node { return reviewdata.ReplyImage(cx, app, img) },
		OnImagePress: func(img textview.Image) { reviewdata.OpenReplyImage(app, app.SelectedSessionID.GetUntracked(), img) },
		Extensions:   []textview.Extension{reviewdata.RedactedExtension}, RenderCustom: reviewdata.RedactedChip,
		StyleOf:              phoneTextStyle(colors),
		CodeBlockActions:     []textview.CodeAction{{ID: textview.CopyAction, Label: locales.ActionCopy(cx)}},
		NoCodeBlockScrollbar: true,
		RenderCodeBlockAction: func(cx *core.Scope, a textview.CodeBlockAction) core.Node {
			return core.View{Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.IconOf(func() *core.SVG {
				if a.Done() {
					return lucide.Check()
				}
				return lucide.Copy()
			}, 17, colors.Muted)}}
		},
	})
}

func phoneTextStyle(colors phone.Colors) func(textview.Part) core.Style {
	return func(p textview.Part) core.Style {
		switch p {
		case textview.PartRoot:
			return phone.TypeReading.Merge(core.Style{Color: colors.Text(), Gap: 8})
		case textview.PartHeading1:
			return core.Style{FontSize: 20, LineHeight: 28}
		case textview.PartHeading2:
			return core.Style{FontSize: 18, LineHeight: 26}
		case textview.PartHeading3, textview.PartHeading4, textview.PartHeading5, textview.PartHeading6:
			return core.Style{FontSize: 16, LineHeight: 25, Color: colors.Text()}
		case textview.PartList:
			return core.Style{Gap: 6}
		case textview.PartCode:
			return phone.TypeMonoName.Merge(core.Style{Background: colors.Surface2(), Color: colors.Text(), CornerRadius: 5})
		case textview.PartCodeBlock:
			// The copy button has a column of its own, so it never lies on the code.
			return phone.Rounded(phone.RadiusButton).Merge(core.Style{Direction: core.Row, Background: colors.CodeFill(), BorderWidth: 1, BorderColor: colors.Line()})
		case textview.PartCodeBlockHeader:
			return core.Style{Position: core.Relative, Padding: core.All(core.Zero), FlexShrink: core.NoShrink}
		case textview.PartCodeBlockAction:
			return core.Style{Padding: core.All(core.Zero), Background: core.Transparent, BorderWidth: core.Zero}
		case textview.PartCodeBlockScroll:
			return phone.Grow.Merge(core.Style{Padding: core.Edges{Top: 12, Bottom: 12, Left: 14}})
		case textview.PartCodeBlockCode:
			return phone.TypeMono.Merge(core.Style{Color: colors.Text()})
		case textview.PartTableCell:
			return core.Style{FontSize: 15, LineHeight: 22}
		case textview.PartLink:
			return core.Style{Color: colors.AccentText(), TextDecorationColor: colors.AccentText().Faded(.4)}
		}
		return core.Style{}
	}
}

// OneLine folds a command's lines into one.
func OneLine(s string) string {
	if s == "" {
		return ""
	}
	// Fast path: already clean ASCII single-spaced single line with no leading/trailing space.
	clean := true
	prevSpace := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x80 {
			return strings.Join(strings.Fields(s), " ")
		}
		if b == ' ' {
			if i == 0 || i == len(s)-1 || prevSpace {
				clean = false
			}
			prevSpace = true
		} else if b <= ' ' {
			clean = false
			prevSpace = true
		} else {
			prevSpace = false
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inField := false
	wrote := false
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' {
			if inField {
				if wrote {
					b.WriteByte(' ')
				}
				b.WriteString(s[start:i])
				wrote = true
				inField = false
			}
		} else if !inField {
			start = i
			inField = true
		}
	}
	if inField {
		if wrote {
			b.WriteByte(' ')
		}
		b.WriteString(s[start:])
	}
	return b.String()
}

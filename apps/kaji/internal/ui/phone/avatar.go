package phone

import (
	"embed"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Badge is a status, which an avatar shows as a dot. What the row says next to it says it in words too (Words).
type Badge uint8

const (
	NoBadge Badge = iota
	// Approve waits for a yes or no: a permission or a mission to accept.
	Approve
	// Question waits for an answer to a question or a plan.
	Question
	Failed
	Working
	Done
)

// Words says the status for assistive technology, "" for none.
func (b Badge) Words(cx *core.Scope) string {
	switch b {
	case Approve:
		return theme.AttentionLabel(cx, state.AttentionPermission)
	case Question:
		return theme.AttentionLabel(cx, state.AttentionQuestion)
	case Failed:
		return theme.AttentionLabel(cx, state.AttentionFailed)
	case Working:
		return theme.AttentionLabel(cx, state.AttentionWorking)
	}
	return ""
}

// faces are the portraits a look's last digit in base six picks from, in the order of protocol.DefaultStudioLeadLook.
var faces = [...]string{"mira", "ken", "luna", "scout", "pilot", "maker"}

// Owner is the user's own portrait.
const Owner = "ceo"

// Face is the portrait of an employee.
func Face(e protocol.StudioEmployee) string { return faceOf(e.Look) }

// LeadFace is the portrait of a department's lead without a saved profile.
func LeadFace(room, name string) string { return faceOf(protocol.DefaultStudioLeadLook(room, name)) }

//go:embed faces/*.png
var portraits embed.FS

var portraitData = sync.OnceValue(func() map[string][]byte {
	images := map[string][]byte{}
	for _, name := range append(faces[:], Owner) {
		data, err := portraits.ReadFile("faces/" + name + ".png")
		if err != nil {
			panic(err)
		}
		images[name] = data
	}
	return images
})

// portrait is the image of a face, rendered from the person's model in the 3D office (faces/render.sh).
func portrait(face string) core.ImageSource { return core.ImageSource{Data: portraitData()[face]} }

func faceOf(look int) string { return faces[max(look, 0)%len(faces)] }

// FaceAvatar is a person: a portrait in a circle.
type FaceAvatar struct {
	// Face is a portrait's name, from Face, LeadFace or Owner.
	Face  func() string
	Size  core.Points
	Badge func() Badge
	// Behind is the color under the avatar, which rings its status dot: the page's when nil.
	Behind func() core.Color
}

func (a FaceAvatar) Render(cx *core.Scope) core.Node {
	size := a.Size
	if size == 0 {
		size = AvatarRow
	}
	return avatar(cx, size, a.Badge, a.Behind, core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, Overflow: core.Hidden}, StyleFunc: ui.Filled(ColorsOf(cx).Raised), Children: []core.Node{
		core.Image{SourceFunc: func() core.ImageSource { return portrait(a.Face()) }, ResizeMode: core.Cover, Style: core.Style{Width: core.Pt(size), Height: core.Pt(size)}},
	}})
}

// TileAvatar is an agent: its provider's mark in white on the color of its project.
type TileAvatar struct {
	// Project is the project's name or id, which picks the color, "" for none.
	Project func() string
	// Provider and Extends name the agent's provider and the one it is built on.
	Provider, Extends func() string
	// Tint replaces the project's color, for a provider that stands for itself (theme.ProviderFill).
	Tint   func() core.Color
	Size   core.Points
	Badge  func() Badge
	Behind func() core.Color
}

func (a TileAvatar) Render(cx *core.Scope) core.Node {
	size := a.Size
	if size == 0 {
		size = AvatarRow
	}
	mark := func() *core.SVG {
		extends := ""
		if a.Extends != nil {
			extends = a.Extends()
		}
		return theme.ProviderMonoSVG(a.Provider(), extends)
	}
	return avatar(cx, size, a.Badge, a.Behind, core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}.Merge(Rounded(size * 28 / 100)), StyleFunc: func() core.Style {
		fill := theme.ProviderNeutral
		if a.Tint != nil {
			fill = a.Tint()
		} else if project := a.Project(); project != "" {
			fill = theme.IdentityFill(theme.DeriveIdentityName(project))
		}
		return core.Style{Background: fill}
	}, Children: []core.Node{ui.IconOf(mark, size*52/100, func() core.Color { return core.RGB(0xFFFFFF) })}})
}

// avatar puts a status dot on the corner of what draws a person or an agent.
func avatar(cx *core.Scope, size core.Points, of func() Badge, behind func() core.Color, face core.Node) core.Node {
	kids := []core.Node{face}
	if of != nil {
		kids = append(kids, core.Show{When: func() bool { b := of(); return b != NoBadge && b != Done }, Then: func(cx *core.Scope) core.Node { return statusDot(cx, of, behind) }})
	}
	return core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), FlexShrink: core.NoShrink}, AccessibilityElementsHidden: func() bool { return true }, Children: kids}
}

// statusDot is orange while something waits for the user, green at work and a rose cross once it failed, in a ring of the color behind it.
func statusDot(cx *core.Scope, of func() Badge, behind func() core.Color) core.Node {
	colors := ColorsOf(cx)
	if behind == nil {
		behind = colors.Background
	}
	const ring = 3
	return core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(-1 - ring), Bottom: core.Pt(-1 - ring), Padding: core.All(ring), CornerRadius: 12}, StyleFunc: ui.Filled(behind), Children: []core.Node{
		core.View{Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: func() core.Style {
			side, fill := core.Points(14), colors.Up()
			switch of() {
			case Approve, Question:
				fill = colors.WaitingFill()
			case Failed:
				side, fill = 17, colors.Danger()
			}
			return core.Style{Width: core.Pt(side), Height: core.Pt(side), CornerRadius: side / 2, Background: fill}
		}, Children: []core.Node{core.Show{When: func() bool { return of() == Failed }, Then: func(*core.Scope) core.Node {
			return core.Icon{SVG: lucide.X(), Style: core.Style{Width: core.Pt(11), Height: core.Pt(11), StrokeWidth: 4}, StyleFunc: ui.Colored(behind)}
		}}}},
	}}
}

package phone

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// StripItem is someone to write to: a person, a provider or a group.
type StripItem struct {
	ID, Name string
	// Face is a person's portrait (Face, LeadFace). Without one the item is a provider's tile, or Icon's.
	Face              string
	Provider, Extends string
	Icon              Icon
}

// Strip lines up who to write to, in columns that scroll sideways: large where a quiet Control page has room for it, small over a new conversation, where Selected rings the chosen ones.
type Strip struct {
	TestID   string
	Items    func() []StripItem
	Small    bool
	Selected func(id string) bool
	OnPress  func(id string)
}

func (s Strip) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	size, column, label := AvatarStrip, core.Points(70), TypeBody.Merge(core.Style{FontSize: 14, LineHeight: 18})
	if s.Small {
		size, column, label = AvatarTeam, 66, TypeMeta
	}
	return core.Scroll{TestID: s.TestID, Horizontal: true, HideIndicator: true, Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Gap: 4, Padding: core.Symmetric(6, 10)}, Children: []core.Node{
			core.Each(s.Items, func(i StripItem) string { return i.ID }, func(cx *core.Scope, item func() StripItem, _ func() int) core.Node {
				on := func() bool { return s.Selected != nil && s.Selected(item().ID) }
				var face core.Node
				switch i := item(); {
				case i.Face != "":
					face = FaceAvatar{Size: size, Face: func() string { return item().Face }}
				case i.Icon != nil:
					face = Avatar{Size: size, Name: func() string { return item().Name }, Logo: i.Icon}
				default:
					face = TileAvatar{Size: size, Tint: func() core.Color { return ProviderTint(item().Provider) }, Provider: func() string { return item().Provider }, Extends: func() string { return item().Extends }}
				}
				round := size/2 + 5
				if item().Face == "" {
					round = size*28/100 + 5
				}
				name := Label(func() string { return item().Name }, label.Merge(core.Style{TextAlign: core.TextAlignCenter, AlignSelf: core.AlignStretch}), func() core.Color {
					if on() {
						return colors.Text()
					}
					return colors.Muted()
				}, 1)
				return base.Button{TestID: s.TestID + "-" + item().ID, LabelFunc: func() string { return item().Name }, Selected: on, OnPress: func(core.PressEvent) { s.OnPress(item().ID) },
					Style: core.Style{Width: core.Pt(column), AlignItems: core.AlignCenter, Gap: 7}, StyleFunc: pressed(cx), Children: []core.Node{
						core.View{Style: core.Style{Padding: core.All(5)}, Children: []core.Node{
							core.Show{When: on, Then: func(*core.Scope) core.Node {
								return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), BorderWidth: 2.5}.Merge(Rounded(round)), StyleFunc: func() core.Style { return core.Style{BorderColor: colors.AccentFill()} }}
							}},
							face,
						}},
						name,
					}}
			}),
		}},
	}}
}

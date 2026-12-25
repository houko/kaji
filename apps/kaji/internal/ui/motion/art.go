package motion

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	motionassets "github.com/yldm-ai/kaji-assets/runtime/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
)

var miniatureData = sync.OnceValue(func() map[string][]byte {
	entries, err := motionassets.Art.ReadDir("art")
	if err != nil {
		panic(err)
	}
	images := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		data, err := motionassets.Art.ReadFile("art/" + entry.Name())
		if err != nil {
			panic(err)
		}
		name, _, _ := strings.Cut(entry.Name(), ".")
		images[name] = data
	}
	return images
})

var liveArt atomic.Pointer[map[string][]byte]

// SetLiveArt swaps a complete, immutable portrait set from a local Studio build.
func SetLiveArt(images map[string][]byte) { liveArt.Store(&images) }

func lowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 0x80 {
			return strings.ToLower(s)
		}
	}
	return s
}

// Artwork also supplies the software map with the same portraits as the 3D cast.
func Artwork(name string) core.ImageSource {
	key := lowerASCII(name)
	if set := liveArt.Load(); set != nil {
		if data := (*set)[key]; data != nil {
			return core.ImageSource{Data: data}
		}
	}
	return core.ImageSource{Data: miniatureData()[key]}
}

// glyphs stand in for the rendered models in the compact layout.
var glyphs = map[string]func() *core.SVG{
	"archive": lucide.FolderGit2, "atelier": lucide.Hammer, "guild": lucide.UsersRound, "mill": lucide.Timer, "observatory": lucide.Telescope, "plaza": lucide.House, "product": lucide.ClipboardList, "relay": lucide.Settings,
	"commission": lucide.Send, "star": lucide.ChartColumn, "spirit": lucide.CircleCheck, "lockbox": lucide.KeyRound, "astrolabe": lucide.Compass, "flask": lucide.FlaskConical,
	"pane-browser": lucide.Globe, "pane-chat": lucide.MessageCircle, "pane-design": lucide.Palette, "pane-diff": lucide.FileDiff, "pane-editor": lucide.FileCode, "pane-git": lucide.GitBranch, "pane-scripts": lucide.Play, "pane-terminal": lucide.Terminal,
	"ceo": lucide.UserRound,
}

// glyph is the plain icon of a model, a bot for one of the cast, in a box no larger than a row's icon.
func glyph(name string, width, height core.Points) func(*core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		icon := glyphs[lowerASCII(name)]
		if icon == nil {
			icon = lucide.Bot
		}
		side := min(width, height, 56)
		return core.View{Style: core.Style{Width: core.Pt(side), Height: core.Pt(side), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, PointerEvents: core.PointerEventsNone}, Children: []core.Node{
			theme.Icon(icon, min(28, max(16, side*.6)), ui.ColorsOf(cx).Accent),
		}}
	}
}

// Miniature shares the illustrated cast and Kiln renders, so showing an inventory or a radio transmission never allocates a second 3D scene. All names come from the built-in roster.
func Miniature(name string, width, height core.Points) core.Node {
	source := Artwork(name)
	if source.Data == nil {
		return core.View{}
	}
	return ornament{plain: glyph(name, width, height), art: core.Image{Source: source, ResizeMode: core.Contain, Style: core.Style{Width: core.Pt(width), Height: core.Pt(height), FlexShrink: core.NoShrink, PointerEvents: core.PointerEventsNone}}}
}

func Portrait(name string, size core.Points) core.Node {
	return ornament{plain: glyph(name, size, size), art: core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, FlexShrink: core.NoShrink, Overflow: core.Hidden, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGB(0x285472), BorderWidth: 1.5, BorderColor: Gilt()}, Children: []core.Node{Miniature(name, size, size)}}}
}

// Plaque combines a character or tool and its local action. The text wraps independently so the same component can label a wide room or phone sheet.
func Plaque(name string, heading, detail func() string) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, Gap: 12, CornerRadius: 16, AlignItems: core.AlignCenter, Padding: core.Symmetric(9, 14), Background: Deep(), BorderWidth: 1, BorderColor: core.RGB(0xb39969)}, Children: []core.Node{
		Trim(), Portrait(name, 52),
		core.View{Style: core.Style{Gap: 4, FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
			theme.Textf(heading, 15, ui.Semibold, Gilt),
			core.Text{ContentFunc: detail, Style: core.Style{FontSize: 13, Color: core.RGB(0xfff7e1)}},
		}},
	}}
}

// Backdrop fills its container without taking gestures away from the controls above it.
func Backdrop(name string, stops ...core.Color) core.Node {
	fill := core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Width: core.Pct(100), Height: core.Pct(100), PointerEvents: core.PointerEventsNone}
	return ornament{plain: func(*core.Scope) core.Node {
		return core.View{Style: fill.Merge(core.Style{Background: Deep()})}
	}, art: core.Group{
		core.Image{Source: Artwork(name), ResizeMode: core.Cover, Style: fill},
		core.View{Style: fill.Merge(core.Style{Gradients: []core.Gradient{core.LinearGradient(180, stops...)}})},
	}}
}

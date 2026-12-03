package theme

import (
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	ailogo "github.com/yldm-tech/ai-logo/nsgo"
)

// providerMarks maps a Kaji provider id (built-in or ACP catalog preset) to its AI Logo mark and variant. Color is used where the colored mark reads on both the light and dark themes; marks whose colored variant relies on a white glyph (Kimi) or only ship a mono variant follow the text color instead.
var providerMarks = map[string]struct {
	id      string
	variant ailogo.Variant
}{
	"claude":         {"claudecode", ailogo.Color},
	"codex":          {"codex", ailogo.Color},
	"opencode":       {"opencode", ailogo.Mono},
	"cursor":         {"cursor", ailogo.Mono},
	"kimi":           {"kimi", ailogo.Mono},
	"pi":             {"pi", ailogo.Mono},
	"omp":            {"pi", ailogo.Mono}, // Oh My Pi is built on Pi and has no mark of its own.
	"gemini":         {"geminicli", ailogo.Color},
	"amp-acp":        {"amp", ailogo.Color},
	"cline":          {"cline", ailogo.Mono},
	"codebuddy-code": {"codebuddy", ailogo.Color},
	"cortex-code":    {"snowflake", ailogo.Color},
	"deepagents":     {"langchain", ailogo.Color},
	"devin":          {"devin", ailogo.Color},
	"fx":             {"vercel", ailogo.Mono},
	"glm-acp-agent":  {"zhipu", ailogo.Color},
	"goose":          {"goose", ailogo.Mono},
	"grok":           {"grok", ailogo.Mono},
	"hermes":         {"hermesagent", ailogo.Mono},
	"junie":          {"junie", ailogo.Color},
	"kilo":           {"kilocode", ailogo.Mono},
	"kiro":           {"kiro", ailogo.Color},
	"minimax-code":   {"minimax", ailogo.Color},
	"mistral-vibe":   {"mistral", ailogo.Color},
	"nova":           {"nova", ailogo.Mono},
	"poolside":       {"poolside", ailogo.Mono},
	"qoder":          {"qoder", ailogo.Color},
	"qwen-code":      {"qwen", ailogo.Color},
	"traecli":        {"trae", ailogo.Color},
}

// demoProvider is the built-in demo agent, drawn with Kaji's own mark.
const demoProvider = "demo"

// kajiMarkSVG is Kaji's app mark (the indigo K tile of the welcome screen) as an icon.
const kajiMarkSVG = `<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><rect width="24" height="24" rx="6.5" fill="#6a70b8"/><path d="M8.6 6.6v10.8M15.8 6.6l-7.2 6.2M11.2 10.6l4.8 6.8" fill="none" stroke="#fff" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round"/></svg>`

var kajiMark = sync.OnceValue(func() *core.SVG { return core.MustParseSVG([]byte(kajiMarkSVG)) })

// ProviderIconSVG returns the brand mark for a provider: its own AI Logo mark, else the mark of a same-named AI Logo entry, else the mark of the provider it extends, else a neutral bot icon. Unknown ids never leave a gap.
func ProviderIconSVG(provider, extends string) *core.SVG {
	if svg := providerMark(provider); svg != nil {
		return svg
	}
	if svg := providerMark(extends); svg != nil {
		return svg
	}
	return lucide.Bot()
}

// ProviderIcon is ProviderIconSVG as the accessor that icon props such as ui.Option.Icon and ui.MenuItem.Icon take.
func ProviderIcon(provider, extends string) func() *core.SVG {
	return func() *core.SVG { return ProviderIconSVG(provider, extends) }
}

// ProviderMark draws a provider's brand mark at Size points. Mono marks take Tint, the theme's text color when nil; colored marks keep their own colors.
type ProviderMark struct {
	Provider, Extends string
	Size              core.Points
	Tint              func() core.Color
	TestID            string
}

// Render implements core.Node.
func (m ProviderMark) Render(cx *core.Scope) core.Node {
	tint := m.Tint
	if tint == nil {
		tint = ui.ColorsOf(cx).Text
	}
	return core.Icon{
		TestID:    m.TestID,
		SVG:       ProviderIconSVG(m.Provider, m.Extends),
		Style:     core.Style{Width: core.Pt(m.Size), Height: core.Pt(m.Size), FlexShrink: core.Shrink(0)},
		StyleFunc: func() core.Style { return core.Style{Color: tint()} },
	}
}

// resolvedMarks caches providerMark per id, including misses, so rendering a provider list does not rescan the mark archive.
var resolvedMarks sync.Map // map[string]*core.SVG

func providerMark(provider string) *core.SVG {
	id := strings.ToLower(strings.TrimSpace(provider))
	if id == "" {
		return nil
	}
	if svg, ok := resolvedMarks.Load(id); ok {
		return svg.(*core.SVG)
	}
	svg := resolveMark(id)
	resolvedMarks.Store(id, svg)
	return svg
}

func resolveMark(id string) *core.SVG {
	if id == demoProvider {
		return kajiMark()
	}
	if m, ok := providerMarks[id]; ok {
		if svg, err := ailogo.Parse(m.id, m.variant); err == nil {
			return svg
		}
	}
	// A custom or plugin provider named after a known brand gets that brand's mark, mono first so it reads on either theme.
	variants, err := ailogo.Variants(id)
	if err != nil {
		return nil
	}
	for _, v := range variants {
		if v != ailogo.Mono && v != ailogo.Color {
			continue
		}
		if svg, err := ailogo.Parse(id, v); err == nil {
			return svg
		}
	}
	return nil
}

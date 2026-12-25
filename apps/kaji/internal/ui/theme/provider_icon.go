package theme

import (
	"maps"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	ailogo "github.com/yldm-ai/ai-logo/nsgo"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	"nsgo-bot":       {"nsgobot", ailogo.Color},
	"poolside":       {"poolside", ailogo.Mono},
	"qoder":          {"qoder", ailogo.Color},
	"qwen-code":      {"qwen", ailogo.Color},
	"traecli":        {"trae", ailogo.Color},
}

// ProviderNeutral is the fill of a provider whose brand is black and white, and of Codex, whose mark stands on it in the design.
const ProviderNeutral = core.Color(0x4A4F57FF)

// providerFills are the brand colors of the marks, from their colored variants in AI Logo. The lightest of them (Snowflake, LangChain, Junie, NSGo Bot, Qoder, Trae) are darkened until a white mark reads on them.
var providerFills = map[string]core.Color{
	"claude":         core.RGB(0xC96A4A),
	"kimi":           core.RGB(0x1783FF),
	"gemini":         core.RGB(0x207CFE),
	"amp-acp":        core.RGB(0xF34E3F),
	"codebuddy-code": core.RGB(0x6C4DFF),
	"cortex-code":    core.RGB(0x2296D1),
	"deepagents":     core.RGB(0x5D92BA),
	"devin":          core.RGB(0x3969CA),
	"glm-acp-agent":  core.RGB(0x3859FF),
	"junie":          core.RGB(0x33A13C),
	"kiro":           core.RGB(0x9046FF),
	"minimax-code":   core.RGB(0xE2167E),
	"mistral-vibe":   core.RGB(0xFA500F),
	"nova":           core.RGB(0x6842FF),
	"nsgo-bot":       core.RGB(0x0E9F73),
	"poolside":       core.RGB(0x4137FF),
	"qoder":          core.RGB(0x1FA244),
	"qwen-code":      core.RGB(0x6336E7),
	"traecli":        core.RGB(0x21A15E),
}

// normalizeProviderID trims spaces and lowercases ASCII provider IDs without allocating when already normalized.
func normalizeProviderID(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	trimmed := s[start:end]
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c >= 'A' && c <= 'Z' || c >= 0x80 {
			return strings.ToLower(strings.TrimSpace(s))
		}
	}
	return trimmed
}

// ProviderFill is the color of a tile that stands for a provider and carries its ProviderMonoSVG in white: the brand's own, or that of the provider it extends.
func ProviderFill(provider, extends string) core.Color {
	if id := normalizeProviderID(provider); id != "" {
		if c, ok := providerFills[id]; ok {
			return c
		}
	}
	if id := normalizeProviderID(extends); id != "" {
		if c, ok := providerFills[id]; ok {
			return c
		}
	}
	return ProviderNeutral
}

// demoProvider is the built-in demo agent, drawn with Kaji's own mark like the Kaji session itself.
const demoProvider = "demo"

// ProviderIconSVG returns the brand mark for a provider: its own AI Logo mark, else the mark of a same-named AI Logo entry, else the mark of the provider it extends, else a neutral bot icon. Unknown ids never leave a gap. Dark picks the colors of Kaji's own mark, which the demo agent and the Kaji session wear, for a dark surface.
func ProviderIconSVG(provider, extends string, dark bool) *core.SVG {
	if id := normalizeProviderID(provider); id != "" {
		if id == demoProvider || id == protocol.KajiAgentProviderID {
			return KajiMarkSVG(dark)
		}
		if svg := providerMarkNormalized(id); svg != nil {
			return svg
		}
	}
	if id := normalizeProviderID(extends); id != "" {
		if id == demoProvider || id == protocol.KajiAgentProviderID {
			return KajiMarkSVG(dark)
		}
		if svg := providerMarkNormalized(id); svg != nil {
			return svg
		}
	}
	return lucide.Bot()
}

// ProviderMonoSVG is a provider's mark in one color, for a tile whose fill already tells sessions apart, or its ProviderIconSVG where it has no such mark.
func ProviderMonoSVG(provider, extends string) *core.SVG {
	if id := normalizeProviderID(provider); id != "" {
		if svg := providerMonoMark(id); svg != nil {
			return svg
		}
	}
	if id := normalizeProviderID(extends); id != "" {
		if svg := providerMonoMark(id); svg != nil {
			return svg
		}
	}
	return ProviderIconSVG(provider, extends, true)
}

// ProviderIcon is ProviderIconSVG as the accessor that icon props such as ui.Option.Icon and ui.MenuItem.Icon take, following cx's light or dark appearance.
func ProviderIcon(cx *core.Scope, provider, extends string) func() *core.SVG {
	return func() *core.SVG { return ProviderIconSVG(provider, extends, cx.Dark()) }
}

// isDemo reports whether a provider id is the built-in demo agent.
func isDemo(provider string) bool {
	return normalizeProviderID(provider) == demoProvider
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
		SVGFunc:   func() *core.SVG { return ProviderIconSVG(m.Provider, m.Extends, cx.Dark()) },
		Style:     core.Style{Width: core.Pt(m.Size), Height: core.Pt(m.Size), FlexShrink: core.Shrink(0)},
		StyleFunc: func() core.Style { return core.Style{Color: tint()} },
	}
}

// resolvedMarks and resolvedMonoMarks cache provider mark lookups per normalized id, including misses,
// using copy-on-write atomic maps so steady-state lookups are lock-free and allocation-free.
type svgCache struct {
	mu   sync.Mutex
	snap atomic.Pointer[map[string]*core.SVG]
}

func (c *svgCache) getOrLoad(id string, load func(string) *core.SVG) *core.SVG {
	if m := c.snap.Load(); m != nil {
		if svg, ok := (*m)[id]; ok {
			return svg
		}
	}
	svg := load(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	cur := c.snap.Load()
	if cur != nil {
		if existing, ok := (*cur)[id]; ok {
			return existing
		}
	}
	next := make(map[string]*core.SVG, 16)
	if cur != nil {
		next = make(map[string]*core.SVG, len(*cur)+1)
		maps.Copy(next, *cur)
	}
	next[id] = svg
	c.snap.Store(&next)
	return svg
}

var (
	resolvedMarks     svgCache
	resolvedMonoMarks svgCache
)

func providerMark(provider string) *core.SVG {
	id := normalizeProviderID(provider)
	if id == "" {
		return nil
	}
	return providerMarkNormalized(id)
}

func providerMarkNormalized(id string) *core.SVG {
	return resolvedMarks.getOrLoad(id, resolveMark)
}

func providerMonoMark(id string) *core.SVG {
	return resolvedMonoMarks.getOrLoad(id, resolveMonoMark)
}

func resolveMonoMark(id string) *core.SVG {
	lookup := id
	if m, ok := providerMarks[id]; ok && id != "claude" {
		lookup = m.id
	}
	if parsed, err := ailogo.Parse(lookup, ailogo.Mono); err == nil {
		return parsed
	}
	return nil
}

func resolveMark(id string) *core.SVG {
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

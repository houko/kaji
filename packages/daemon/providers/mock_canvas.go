//go:build !js

package providers

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The demo provider can paint with a swarm, so the shared canvas can be explored offline: told to paint a picture with a swarm, a demo agent starts one with a task for every part of a scene, and each demo worker paints its part with the tools a real agent has.

const (
	sceneWidth, sceneHeight, sceneHorizon = 1600, 900, 520
	demoPartPrompt                        = "Paint this part of the demo scene: "
)

type demoPart struct {
	name  string
	paint func(r *rand.Rand) []protocol.CanvasStroke
}

// runDemoCanvas leads or joins a painting swarm when the prompt says so. It returns "" when it does not.
func (m *MockProvider) runDemoCanvas(ctx context.Context, req TurnRequest, sink EventSink) (string, error) {
	cfg, ok := req.McpServers["kaji"]
	if !ok || cfg.URL == "" {
		return "", nil
	}
	parts := demoScene()
	if name, ok := strings.CutPrefix(req.Prompt, demoPartPrompt); ok {
		for i, p := range parts {
			if p.name == name {
				return "Painted " + name + ".", paintDemoPart(ctx, req, cfg, p, uint64(i), sink)
			}
		}
		return "", nil
	}
	low := strings.ToLower(req.Prompt)
	if !strings.Contains(low, "swarm") || !strings.Contains(low, "paint") {
		return "", nil
	}
	if strings.Contains(low, "small") {
		parts = slices.DeleteFunc(parts, func(p demoPart) bool {
			return !slices.Contains([]string{"Sun", "Lighthouse", "Sailboat 1", "Sailboat 2", "Birds"}, p.name)
		})
	}
	tasks := make([]map[string]any, len(parts))
	for i, p := range parts {
		tasks[i] = map[string]any{"title": p.name, "prompt": demoPartPrompt + p.name}
	}
	err := demoTool(ctx, req, cfg, sink, "swarm", map[string]any{"tasks": tasks, "canvas": map[string]any{"width": sceneWidth, "height": sceneHeight, "clear": true}})
	return fmt.Sprintf("A swarm paints a seaside sunset in %d parts. Open the canvas to watch it.", len(parts)), err
}

func paintDemoPart(ctx context.Context, req TurnRequest, cfg protocol.McpServerConfig, p demoPart, seed uint64, sink EventSink) error {
	r := rand.New(rand.NewPCG(7, seed))
	for strokes := p.paint(r); len(strokes) > 0; {
		// Where a model would think about its next strokes.
		select {
		case <-time.After(time.Duration(200+r.IntN(900)) * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
		n := min(4+r.IntN(5), len(strokes))
		if err := demoTool(ctx, req, cfg, sink, "canvas_draw", map[string]any{"strokes": strokes[:n]}); err != nil {
			return err
		}
		strokes = strokes[n:]
	}
	return nil
}

// demoTool calls one of the daemon's tools and shows the call in the chat.
func demoTool(ctx context.Context, req TurnRequest, cfg protocol.McpServerConfig, sink EventSink, name string, args map[string]any) error {
	callID := "call-" + uuid.NewString()[:8]
	sink.OnToolCallStart(callID, "mcp__kaji__"+name, &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"tool": name}})
	output, err := callDemoTool(ctx, req.Cwd, cfg, name, args)
	status := protocol.ToolCallCompleted
	if err != nil {
		status, output = protocol.ToolCallFailed, err.Error()
	}
	sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: output})
	return err
}

// demoScene splits a seaside sunset into 30 parts. Layers: 0 sky and sea, 1 sun and far hills, 2 clouds, near hills and glitter, 3 shore, 4 and up what stands on it.
func demoScene() []demoPart {
	var out []demoPart
	add := func(name string, fn func(r *rand.Rand) []protocol.CanvasStroke) {
		out = append(out, demoPart{name, fn})
	}

	for i := range 6 {
		top, bottom := float64(i)*sceneHorizon/6, float64(i+1)*sceneHorizon/6
		add(fmt.Sprintf("Sky %d", i+1), func(r *rand.Rand) []protocol.CanvasStroke {
			return demoWash(r, 0, sceneWidth, top, bottom, 22, 0, func(y float64) string {
				return demoBlend(y/sceneHorizon, "#2b2f6b", "#7a4b94", "#e0708a", "#ffb36b", "#ffe0a0")
			})
		})
	}
	for i := range 4 {
		top, bottom := sceneHorizon+float64(i)*(sceneHeight-sceneHorizon)/4, sceneHorizon+float64(i+1)*(sceneHeight-sceneHorizon)/4
		add(fmt.Sprintf("Sea %d", i+1), func(r *rand.Rand) []protocol.CanvasStroke {
			return demoWash(r, 0, sceneWidth, top+6, bottom, 22, 0, func(y float64) string {
				return demoBlend((y-sceneHorizon)/(sceneHeight-sceneHorizon), "#f2a07a", "#a8688f", "#4a4a86", "#24305f")
			})
		})
	}
	add("Sun", func(r *rand.Rand) []protocol.CanvasStroke {
		var s []protocol.CanvasStroke
		for _, c := range []struct {
			radius float64
			color  string
		}{{92, "#ffd98a"}, {74, "#ffeab0"}, {56, "#fff8df"}} {
			s = append(s, demoSpiral(1050, 430, c.radius, 16, 1, c.color))
		}
		return s
	})
	for i, at := range []struct{ x, y, w float64 }{{260, 150, 210}, {720, 95, 170}, {1330, 190, 230}} {
		add(fmt.Sprintf("Cloud %d", i+1), func(r *rand.Rand) []protocol.CanvasStroke {
			var s []protocol.CanvasStroke
			for row, color := range []string{"#c9799c", "#eb9da3", "#ffc9b4"} {
				for range 5 {
					x, half := at.x+(r.Float64()-.5)*at.w*.7, at.w*(.18+.16*r.Float64())
					y := at.y - float64(row)*17 + r.Float64()*8
					s = append(s, protocol.CanvasStroke{Color: color, Width: 24 - float64(row)*5, Layer: 2, Points: []protocol.CanvasPoint{{x - half, y}, {x, y - 7}, {x + half, y}}})
				}
			}
			return s
		})
	}
	hill := func(name string, x0, x1, base, tall, phase float64, layer int, color string) {
		add(name, func(r *rand.Rand) []protocol.CanvasStroke {
			ridge := func(x float64) float64 {
				return base - tall*(.62+.24*math.Sin(x/97+phase)+.14*math.Sin(x/38+phase*2))*math.Min(1, math.Min(x-x0+30, x1-x+30)/170)
			}
			return demoHatch(x0, x1, 14, layer, color, ridge, func(float64) float64 { return base })
		})
	}
	hill("Far hills 1", 0, 360, sceneHorizon, 150, 1, 1, "#a8628f")
	hill("Far hills 2", 330, 690, sceneHorizon, 120, 2.2, 1, "#b06a90")
	hill("Far hills 3", 1190, 1600, sceneHorizon, 140, 4, 1, "#a8628f")
	hill("Near hills 1", 0, 270, sceneHorizon+6, 92, 3, 2, "#5e3f78")
	hill("Near hills 2", 240, 520, sceneHorizon+6, 70, 5, 2, "#66447c")
	hill("Near hills 3", 1320, 1600, sceneHorizon+6, 88, 1.5, 2, "#5e3f78")
	for i := range 2 {
		add(fmt.Sprintf("Glitter %d", i+1), func(r *rand.Rand) []protocol.CanvasStroke {
			var s []protocol.CanvasStroke
			for range 34 {
				d := r.Float64()
				y := sceneHorizon + 14 + (float64(i)+d)*140
				x, half := 1050+(r.Float64()-.5)*(90+(y-sceneHorizon)*.7), 8+r.Float64()*26
				s = append(s, protocol.CanvasStroke{Color: demoBlend(r.Float64(), "#ffe7ae", "#ffc58a"), Width: 3 + r.Float64()*3, Layer: 2, Points: []protocol.CanvasPoint{{x - half, y}, {x + half, y}}})
			}
			return s
		})
	}
	shore := func(x float64) float64 { return 735 + 150*math.Pow(x/900, 1.7) + 9*math.Sin(x/46) }
	for i := range 2 {
		x0 := float64(i) * 440
		add(fmt.Sprintf("Shore %d", i+1), func(r *rand.Rand) []protocol.CanvasStroke {
			s := demoHatch(x0, x0+446, 20, 3, "#2c2a4a", shore, func(float64) float64 { return sceneHeight })
			for range 26 { // grass
				x := x0 + r.Float64()*430
				y := shore(x)
				s = append(s, protocol.CanvasStroke{Color: "#4a4470", Width: 3, Layer: 3, Points: []protocol.CanvasPoint{{x, y + 6}, {x + 3 + r.Float64()*8, y - 14 - r.Float64()*14}}})
			}
			return s
		})
	}
	add("Lighthouse", func(*rand.Rand) []protocol.CanvasStroke {
		s := []protocol.CanvasStroke{{Color: "#fff0a8", Width: 26, Layer: 1, Points: []protocol.CanvasPoint{{340, 508}, {620, 470}}}, {Color: "#fff0a8", Width: 12, Layer: 1, Points: []protocol.CanvasPoint{{300, 512}, {620, 470}}}}
		for i := range 8 {
			y, half := 740-float64(i)*25, 27-float64(i)*1.7
			color := "#f6efe6"
			if i%2 == 1 {
				color = "#d9433f"
			}
			s = append(s, protocol.CanvasStroke{Color: color, Width: 26, Layer: 5, Points: []protocol.CanvasPoint{{300 - half, y}, {300 + half, y}}})
		}
		return append(s,
			protocol.CanvasStroke{Color: "#2a2340", Width: 8, Layer: 6, Points: []protocol.CanvasPoint{{274, 546}, {326, 546}}},
			protocol.CanvasStroke{Color: "#ffe98a", Width: 26, Layer: 5, Points: []protocol.CanvasPoint{{292, 524}, {308, 524}}},
			protocol.CanvasStroke{Color: "#2a2340", Width: 10, Layer: 6, Points: []protocol.CanvasPoint{{276, 504}, {300, 488}, {324, 504}, {276, 504}}})
	})
	for i, at := range []struct{ x, y, k float64 }{{790, 610, 1}, {1290, 660, 1.5}} {
		add(fmt.Sprintf("Sailboat %d", i+1), func(*rand.Rand) []protocol.CanvasStroke {
			pt := func(x, y float64) protocol.CanvasPoint { return protocol.CanvasPoint{at.x + x*at.k, at.y + y*at.k} }
			var s []protocol.CanvasStroke
			for y := -8.0; y > -78; y -= 5 { // sails narrow towards the top
				f := 1 - (-y-8)/72
				s = append(s, protocol.CanvasStroke{Color: "#fff6e8", Width: 6 * at.k, Layer: 4, Points: []protocol.CanvasPoint{pt(4, y), pt(4+38*f, y)}},
					protocol.CanvasStroke{Color: "#f6c7b0", Width: 6 * at.k, Layer: 4, Points: []protocol.CanvasPoint{pt(-5, y), pt(-5-24*f, y)}})
			}
			return append(s, protocol.CanvasStroke{Color: "#3a2436", Width: 3 * at.k, Layer: 5, Points: []protocol.CanvasPoint{pt(0, 6), pt(0, -86)}},
				protocol.CanvasStroke{Color: "#5a2f3a", Width: 9 * at.k, Layer: 5, Points: []protocol.CanvasPoint{pt(-38, 4), pt(-28, 12), pt(30, 12), pt(42, 3), pt(-38, 4)}})
		})
	}
	for i, at := range []struct{ x, tall float64 }{{92, 190}, {560, 165}} {
		add(fmt.Sprintf("Palm %d", i+1), func(r *rand.Rand) []protocol.CanvasStroke {
			base := shore(at.x) + 8
			top := protocol.CanvasPoint{at.x + 34, base - at.tall}
			s := []protocol.CanvasStroke{{Color: "#1c1a33", Width: 12, Layer: 6, Points: []protocol.CanvasPoint{{at.x, base}, {at.x + 7, base - at.tall*.5}, top}}}
			for leaf := range 9 {
				a := math.Pi + float64(leaf)*math.Pi/8
				dx, dy := math.Cos(a)*88, math.Sin(a)*46
				tip := protocol.CanvasPoint{top[0] + dx, top[1] + dy + 44}
				mid := protocol.CanvasPoint{top[0] + dx*.55, top[1] + dy*1.1 + 4}
				s = append(s, protocol.CanvasStroke{Color: "#1c1a33", Width: 8, Layer: 6, Points: []protocol.CanvasPoint{top, mid, tip}})
				for k := 1.0; k < 6; k++ {
					x, y := mid[0]+(tip[0]-mid[0])*k/6, mid[1]+(tip[1]-mid[1])*k/6
					s = append(s, protocol.CanvasStroke{Color: "#26234a", Width: 4, Layer: 6, Points: []protocol.CanvasPoint{{x, y}, {x - 3, y + 17}}})
				}
			}
			return s
		})
	}
	add("Birds", func(r *rand.Rand) []protocol.CanvasStroke {
		var s []protocol.CanvasStroke
		for i := range 11 {
			x, y, k := 520+float64(i%6)*62+r.Float64()*20, 215+math.Abs(float64(i)-5)*17, .7+r.Float64()*.5
			s = append(s, protocol.CanvasStroke{Color: "#2f2347", Width: 3.5, Layer: 7, Points: []protocol.CanvasPoint{{x - 17*k, y - 5*k}, {x - 8*k, y - 10*k}, {x, y}, {x + 8*k, y - 10*k}, {x + 17*k, y - 5*k}}})
		}
		return s
	})
	return out
}

// demoWash fills an area with overlapping horizontal strokes, back and forth.
func demoWash(r *rand.Rand, x0, x1, top, bottom, pen float64, layer int, color func(y float64) string) []protocol.CanvasStroke {
	var s []protocol.CanvasStroke
	for y, n := top+pen/3, 0; y < bottom+pen/3; y, n = y+pen*.55, n+1 {
		a, b := protocol.CanvasPoint{x0, y}, protocol.CanvasPoint{x1, y}
		if n%2 == 1 {
			a, b = b, a
		}
		mid := protocol.CanvasPoint{(x0 + x1) / 2, y + (r.Float64()-.5)*5}
		s = append(s, protocol.CanvasStroke{Color: color(y), Width: pen, Layer: layer, Points: []protocol.CanvasPoint{a, mid, b}})
	}
	return s
}

// demoHatch fills the area between two curves with one zigzag per few columns.
func demoHatch(x0, x1, pen float64, layer int, color string, top, bottom func(x float64) float64) []protocol.CanvasStroke {
	var s []protocol.CanvasStroke
	var pts []protocol.CanvasPoint
	down := true
	for x := x0; x <= x1; x += pen * .6 {
		a, b := protocol.CanvasPoint{x, top(x) + pen/2}, protocol.CanvasPoint{x, bottom(x)}
		if !down {
			a, b = b, a
		}
		down = !down
		if pts = append(pts, a, b); len(pts) >= 12 {
			s = append(s, protocol.CanvasStroke{Color: color, Width: pen, Layer: layer, Points: pts})
			pts = []protocol.CanvasPoint{b}
		}
	}
	if len(pts) > 1 {
		s = append(s, protocol.CanvasStroke{Color: color, Width: pen, Layer: layer, Points: pts})
	}
	return s
}

func demoSpiral(cx, cy, radius, pen float64, layer int, color string) protocol.CanvasStroke {
	s := protocol.CanvasStroke{Color: color, Width: pen, Layer: layer}
	outer := radius - pen/2
	for a := 0.0; ; a += .3 {
		d := min(a/(2*math.Pi)*pen*.7, outer)
		s.Points = append(s.Points, protocol.CanvasPoint{cx + d*math.Cos(a), cy + d*math.Sin(a)})
		if a > outer/(pen*.7)*2*math.Pi+2*math.Pi {
			return s
		}
	}
}

// demoBlend is the color at t (0 to 1) of a gradient through the given colors.
func demoBlend(t float64, colors ...string) string {
	at := min(max(t, 0), 1) * float64(len(colors)-1)
	i := min(int(at), len(colors)-2)
	var a, b [3]int
	_, _ = fmt.Sscanf(colors[i], "#%02x%02x%02x", &a[0], &a[1], &a[2])
	_, _ = fmt.Sscanf(colors[i+1], "#%02x%02x%02x", &b[0], &b[1], &b[2])
	mix := func(k int) int { return a[k] + int(math.Round(float64(b[k]-a[k])*(at-float64(i)))) }
	return fmt.Sprintf("#%02x%02x%02x", mix(0), mix(1), mix(2))
}

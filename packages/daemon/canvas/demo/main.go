//go:build !js

// Command demo has 30 scripted workers paint one picture together on a canvas board. No model is involved: every worker is a goroutine with its own part, using the same calls agents would.
//
//	go run ./packages/daemon/canvas/demo                       # live at http://127.0.0.1:7788
//	go run ./packages/daemon/canvas/demo -record replay.html   # a file that plays anywhere
package main

import (
	"context"
	"flag"
	"fmt"
	"image/png"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/canvas"
)

const width, height, horizon = 1600, 900, 520

func main() {
	listen := flag.String("listen", "127.0.0.1:7788", "address of the live view")
	record := flag.String("record", "", "paint at full speed and write a self-contained replay page to this file")
	pic := flag.String("png", "", "also write the finished picture to this file")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	b := canvas.NewBoard(width, height)
	if *record != "" {
		must(recordTo(ctx, b, *record))
	} else {
		go b.Run(ctx)
		go func() { must(http.ListenAndServe(*listen, b.Handler())) }()
		fmt.Printf("live view: http://%s\n", *listen)
		time.Sleep(2 * time.Second) // time to open the page
		paint(ctx, b)
		fmt.Println("finished; ctrl+c ends the view")
	}
	if *pic != "" {
		f, err := os.Create(*pic)
		must(err)
		must(png.Encode(f, b.Image()))
		must(f.Close())
	}
	if *record == "" {
		<-ctx.Done()
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// recordTo runs the board's clock as fast as the workers keep up.
func recordTo(ctx context.Context, b *canvas.Board, file string) error {
	first, unwatch := b.Watch()
	frames := []canvas.Frame{<-first}
	unwatch()
	done := make(chan struct{})
	go func() { paint(ctx, b); close(done) }()
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
			// Time stands still while a worker decides what to do next.
			if idle, here := b.Waiting(); idle > 0 || here == 0 {
				time.Sleep(20 * time.Microsecond)
				continue
			}
		}
		frames = append(frames, b.Step(canvas.Tick))
	}
	page, err := canvas.ReplayPage(frames)
	if err != nil {
		return err
	}
	fmt.Printf("%d frames, %.0f s, %d KB\n", len(frames), float64(frames[len(frames)-1].T)/1000, len(page)/1024)
	return os.WriteFile(file, page, 0o644)
}

type part struct {
	name  string
	paint func(r *rand.Rand) []canvas.Stroke
}

func paint(ctx context.Context, b *canvas.Board) {
	parts := scene()
	workers := make([]*canvas.Worker, len(parts))
	for i, p := range parts {
		w, err := b.Join(p.name, hsl(float64(i)*137.5, .75, .5))
		must(err)
		workers[i] = w
	}
	var wg sync.WaitGroup
	for i, p := range parts {
		wg.Go(func() {
			w, r := workers[i], rand.New(rand.NewPCG(7, uint64(i)))
			defer w.Leave()
			_ = w.Pause(ctx, time.Duration(200+r.IntN(1200))*time.Millisecond)
			strokes := p.paint(r)
			for len(strokes) > 0 && ctx.Err() == nil {
				n := min(4+r.IntN(5), len(strokes))
				if err := w.Draw(ctx, strokes[:n]...); err != nil {
					return
				}
				strokes = strokes[n:]
				// Where a model would think about its next strokes.
				_ = w.Pause(ctx, time.Duration(150+r.IntN(500))*time.Millisecond)
			}
			// Everybody signs with a dot of their own color.
			_ = w.Draw(ctx, canvas.Stroke{Color: hsl(float64(i)*137.5, .75, .5), Width: 11, Layer: 9, Points: []canvas.Point{{width/2 + (float64(i)-14.5)*18, height - 16}}})
			_ = w.Pause(ctx, 1500*time.Millisecond)
		})
	}
	wg.Wait()
}

// scene splits a seaside sunset into 30 parts. Layers: 0 sky and sea, 1 sun and far hills, 2 clouds, near hills and glitter, 3 shore, 4 and up what stands on it.
func scene() []part {
	var out []part
	add := func(name string, fn func(r *rand.Rand) []canvas.Stroke) { out = append(out, part{name, fn}) }

	for i := range 6 {
		top, bottom := float64(i)*horizon/6, float64(i+1)*horizon/6
		add(fmt.Sprintf("Sky %d", i+1), func(r *rand.Rand) []canvas.Stroke {
			return wash(r, 0, width, top, bottom, 22, 0, func(y float64) string {
				return blend(y/horizon, "#2b2f6b", "#7a4b94", "#e0708a", "#ffb36b", "#ffe0a0")
			})
		})
	}
	for i := range 4 {
		top, bottom := horizon+float64(i)*(height-horizon)/4, horizon+float64(i+1)*(height-horizon)/4
		add(fmt.Sprintf("Sea %d", i+1), func(r *rand.Rand) []canvas.Stroke {
			return wash(r, 0, width, top+6, bottom, 22, 0, func(y float64) string {
				return blend((y-horizon)/(height-horizon), "#f2a07a", "#a8688f", "#4a4a86", "#24305f")
			})
		})
	}
	add("Sun", func(r *rand.Rand) []canvas.Stroke {
		var s []canvas.Stroke
		for _, c := range []struct {
			radius float64
			color  string
		}{{92, "#ffd98a"}, {74, "#ffeab0"}, {56, "#fff8df"}} {
			s = append(s, spiral(1050, 430, c.radius, 16, 1, c.color))
		}
		return s
	})
	for i, at := range []struct{ x, y, w float64 }{{260, 150, 210}, {720, 95, 170}, {1330, 190, 230}} {
		add(fmt.Sprintf("Cloud %d", i+1), func(r *rand.Rand) []canvas.Stroke {
			var s []canvas.Stroke
			for row, color := range []string{"#c9799c", "#eb9da3", "#ffc9b4"} {
				for range 5 {
					x, half := at.x+(r.Float64()-.5)*at.w*.7, at.w*(.18+.16*r.Float64())
					y := at.y - float64(row)*17 + r.Float64()*8
					s = append(s, canvas.Stroke{Color: color, Width: 24 - float64(row)*5, Layer: 2, Points: []canvas.Point{{x - half, y}, {x, y - 7}, {x + half, y}}})
				}
			}
			return s
		})
	}
	hill := func(name string, x0, x1, base, tall, phase float64, layer int, color string) {
		add(name, func(r *rand.Rand) []canvas.Stroke {
			ridge := func(x float64) float64 {
				return base - tall*(.62+.24*math.Sin(x/97+phase)+.14*math.Sin(x/38+phase*2))*math.Min(1, math.Min(x-x0+30, x1-x+30)/170)
			}
			return hatch(x0, x1, 14, layer, color, ridge, func(float64) float64 { return base })
		})
	}
	hill("Far hills 1", 0, 360, horizon, 150, 1, 1, "#a8628f")
	hill("Far hills 2", 330, 690, horizon, 120, 2.2, 1, "#b06a90")
	hill("Far hills 3", 1190, 1600, horizon, 140, 4, 1, "#a8628f")
	hill("Near hills 1", 0, 270, horizon+6, 92, 3, 2, "#5e3f78")
	hill("Near hills 2", 240, 520, horizon+6, 70, 5, 2, "#66447c")
	hill("Near hills 3", 1320, 1600, horizon+6, 88, 1.5, 2, "#5e3f78")
	for i := range 2 {
		add(fmt.Sprintf("Glitter %d", i+1), func(r *rand.Rand) []canvas.Stroke {
			var s []canvas.Stroke
			for range 34 {
				d := r.Float64()
				y := horizon + 14 + (float64(i)+d)*140
				x, half := 1050+(r.Float64()-.5)*(90+(y-horizon)*.7), 8+r.Float64()*26
				s = append(s, canvas.Stroke{Color: blend(r.Float64(), "#ffe7ae", "#ffc58a"), Width: 3 + r.Float64()*3, Layer: 2, Points: []canvas.Point{{x - half, y}, {x + half, y}}})
			}
			return s
		})
	}
	shore := func(x float64) float64 { return 735 + 150*math.Pow(x/900, 1.7) + 9*math.Sin(x/46) }
	for i := range 2 {
		x0 := float64(i) * 440
		add(fmt.Sprintf("Shore %d", i+1), func(r *rand.Rand) []canvas.Stroke {
			s := hatch(x0, x0+446, 20, 3, "#2c2a4a", shore, func(float64) float64 { return height })
			for range 26 { // grass
				x := x0 + r.Float64()*430
				y := shore(x)
				s = append(s, canvas.Stroke{Color: "#4a4470", Width: 3, Layer: 3, Points: []canvas.Point{{x, y + 6}, {x + 3 + r.Float64()*8, y - 14 - r.Float64()*14}}})
			}
			return s
		})
	}
	add("Lighthouse", func(*rand.Rand) []canvas.Stroke {
		s := []canvas.Stroke{{Color: "#fff0a8", Width: 26, Layer: 1, Points: []canvas.Point{{340, 508}, {620, 470}}}, {Color: "#fff0a8", Width: 12, Layer: 1, Points: []canvas.Point{{300, 512}, {620, 470}}}}
		for i := range 8 {
			y, half := 740-float64(i)*25, 27-float64(i)*1.7
			color := "#f6efe6"
			if i%2 == 1 {
				color = "#d9433f"
			}
			s = append(s, canvas.Stroke{Color: color, Width: 26, Layer: 5, Points: []canvas.Point{{300 - half, y}, {300 + half, y}}})
		}
		return append(s,
			canvas.Stroke{Color: "#2a2340", Width: 8, Layer: 6, Points: []canvas.Point{{274, 546}, {326, 546}}},
			canvas.Stroke{Color: "#ffe98a", Width: 26, Layer: 5, Points: []canvas.Point{{292, 524}, {308, 524}}},
			canvas.Stroke{Color: "#2a2340", Width: 10, Layer: 6, Points: []canvas.Point{{276, 504}, {300, 488}, {324, 504}, {276, 504}}})
	})
	for i, at := range []struct{ x, y, k float64 }{{790, 610, 1}, {1290, 660, 1.5}} {
		add(fmt.Sprintf("Sailboat %d", i+1), func(*rand.Rand) []canvas.Stroke {
			pt := func(x, y float64) canvas.Point { return canvas.Point{at.x + x*at.k, at.y + y*at.k} }
			var s []canvas.Stroke
			for y := -8.0; y > -78; y -= 5 { // sails narrow towards the top
				f := 1 - (-y-8)/72
				s = append(s, canvas.Stroke{Color: "#fff6e8", Width: 6 * at.k, Layer: 4, Points: []canvas.Point{pt(4, y), pt(4+38*f, y)}},
					canvas.Stroke{Color: "#f6c7b0", Width: 6 * at.k, Layer: 4, Points: []canvas.Point{pt(-5, y), pt(-5-24*f, y)}})
			}
			return append(s, canvas.Stroke{Color: "#3a2436", Width: 3 * at.k, Layer: 5, Points: []canvas.Point{pt(0, 6), pt(0, -86)}},
				canvas.Stroke{Color: "#5a2f3a", Width: 9 * at.k, Layer: 5, Points: []canvas.Point{pt(-38, 4), pt(-28, 12), pt(30, 12), pt(42, 3), pt(-38, 4)}})
		})
	}
	for i, at := range []struct{ x, tall float64 }{{92, 190}, {560, 165}} {
		add(fmt.Sprintf("Palm %d", i+1), func(r *rand.Rand) []canvas.Stroke {
			base := shore(at.x) + 8
			top := canvas.Point{at.x + 34, base - at.tall}
			s := []canvas.Stroke{{Color: "#1c1a33", Width: 12, Layer: 6, Points: []canvas.Point{{at.x, base}, {at.x + 7, base - at.tall*.5}, top}}}
			for leaf := range 9 {
				a := math.Pi + float64(leaf)*math.Pi/8
				dx, dy := math.Cos(a)*88, math.Sin(a)*46
				tip := canvas.Point{top[0] + dx, top[1] + dy + 44}
				mid := canvas.Point{top[0] + dx*.55, top[1] + dy*1.1 + 4}
				s = append(s, canvas.Stroke{Color: "#1c1a33", Width: 8, Layer: 6, Points: []canvas.Point{top, mid, tip}})
				for k := 1.0; k < 6; k++ {
					x, y := mid[0]+(tip[0]-mid[0])*k/6, mid[1]+(tip[1]-mid[1])*k/6
					s = append(s, canvas.Stroke{Color: "#26234a", Width: 4, Layer: 6, Points: []canvas.Point{{x, y}, {x - 3, y + 17}}})
				}
			}
			return s
		})
	}
	add("Birds", func(r *rand.Rand) []canvas.Stroke {
		var s []canvas.Stroke
		for i := range 11 {
			x, y, k := 520+float64(i%6)*62+r.Float64()*20, 215+math.Abs(float64(i)-5)*17, .7+r.Float64()*.5
			s = append(s, canvas.Stroke{Color: "#2f2347", Width: 3.5, Layer: 7, Points: []canvas.Point{{x - 17*k, y - 5*k}, {x - 8*k, y - 10*k}, {x, y}, {x + 8*k, y - 10*k}, {x + 17*k, y - 5*k}}})
		}
		return s
	})
	return out
}

// wash fills an area with overlapping horizontal strokes, back and forth.
func wash(r *rand.Rand, x0, x1, top, bottom, pen float64, layer int, color func(y float64) string) []canvas.Stroke {
	var s []canvas.Stroke
	for y, n := top+pen/3, 0; y < bottom+pen/3; y, n = y+pen*.55, n+1 {
		a, b := canvas.Point{x0, y}, canvas.Point{x1, y}
		if n%2 == 1 {
			a, b = b, a
		}
		mid := canvas.Point{(x0 + x1) / 2, y + (r.Float64()-.5)*5}
		s = append(s, canvas.Stroke{Color: color(y), Width: pen, Layer: layer, Points: []canvas.Point{a, mid, b}})
	}
	return s
}

// hatch fills the area between two curves with one zigzag per few columns.
func hatch(x0, x1, pen float64, layer int, color string, top, bottom func(x float64) float64) []canvas.Stroke {
	var s []canvas.Stroke
	var pts []canvas.Point
	down := true
	for x := x0; x <= x1; x += pen * .6 {
		a, b := canvas.Point{x, top(x) + pen/2}, canvas.Point{x, bottom(x)}
		if !down {
			a, b = b, a
		}
		down = !down
		if pts = append(pts, a, b); len(pts) >= 12 {
			s = append(s, canvas.Stroke{Color: color, Width: pen, Layer: layer, Points: pts})
			pts = []canvas.Point{b}
		}
	}
	if len(pts) > 1 {
		s = append(s, canvas.Stroke{Color: color, Width: pen, Layer: layer, Points: pts})
	}
	return s
}

func spiral(cx, cy, radius, pen float64, layer int, color string) canvas.Stroke {
	s := canvas.Stroke{Color: color, Width: pen, Layer: layer}
	outer := radius - pen/2
	for a := 0.0; ; a += .3 {
		d := min(a/(2*math.Pi)*pen*.7, outer)
		s.Points = append(s.Points, canvas.Point{cx + d*math.Cos(a), cy + d*math.Sin(a)})
		if a > outer/(pen*.7)*2*math.Pi+2*math.Pi {
			return s
		}
	}
}

// blend is the color at t (0 to 1) of a gradient through the given colors.
func blend(t float64, colors ...string) string {
	at := min(max(t, 0), 1) * float64(len(colors)-1)
	i := min(int(at), len(colors)-2)
	var a, b [3]int
	_, _ = fmt.Sscanf(colors[i], "#%02x%02x%02x", &a[0], &a[1], &a[2])
	_, _ = fmt.Sscanf(colors[i+1], "#%02x%02x%02x", &b[0], &b[1], &b[2])
	mix := func(k int) int { return a[k] + int(math.Round(float64(b[k]-a[k])*(at-float64(i)))) }
	return fmt.Sprintf("#%02x%02x%02x", mix(0), mix(1), mix(2))
}

func hsl(h, s, l float64) string {
	f := func(n float64) int {
		k := math.Mod(n+h/30, 12)
		return int(math.Round(255 * (l - s*min(l, 1-l)*max(-1, min(k-3, 9-k, 1)))))
	}
	return fmt.Sprintf("#%02x%02x%02x", f(0), f(8), f(4))
}

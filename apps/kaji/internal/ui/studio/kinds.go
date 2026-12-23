package studio

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/yldm-ai/kaji/packages/protocol"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// companyLook is the company type the office is furnished and painted for: a known type other than a game studio as it is, and protocol.StudioKindGame for a game studio and for an empty or unknown type, as gameKind reads them.
func companyLook(kind string) string {
	if gameKind(kind) {
		return protocol.StudioKindGame
	}
	return kind
}

// companyProps are the kiln CAD props (their sources and build_props.sh live in the Studio asset library pinned by assets/studio/rebuild.py, which exports them to models/exhibit_<name>.glb, apart from the models/prop_*.glb furniture the layout places) a company type other than a game studio stands on the upper lobbies' two pedestals in place of the hero statues, and in the lounge in place of the arcade cabinet.
type companyProps struct {
	exhibits [2]string
	lounge   string
}

var kindProps = map[string]companyProps{
	protocol.StudioKindSoftware: {exhibits: [2]string{"award", "kiosk"}, lounge: "kiosk"},
	protocol.StudioKindAgency:   {exhibits: [2]string{"award", "easel"}, lounge: "easel"},
	protocol.StudioKindContent:  {exhibits: [2]string{"award", "camera"}, lounge: "camera"},
}

// atriumExhibits names the left and right lobby exhibits of a company type; each is the object prop_lobby_<name>.
func atriumExhibits(company string) [2]string {
	if p, ok := kindProps[companyLook(company)]; ok {
		return p.exhibits
	}
	return [2]string{"ken", "luna"}
}

// exhibitModel is the model of a lobby exhibit and the scale that fits it on the 1 m pedestal under the 1.2 m the statues reach: the skinned heroes at .79, the award as built and the 1.5-1.6 m lounge props cut down to about 1.1 m.
func exhibitModel(name string) (string, float32) {
	switch name {
	case "ken", "luna":
		return "models/" + name + ".glb", .79
	case "award":
		return "models/exhibit_award.glb", 1
	}
	return "models/exhibit_" + name + ".glb", .72
}

// atriumExhibit reports what a click on a lobby exhibit object opens: "figure" for a game studio's statue, "plinth" for another company's prop, "" for any other object.
func atriumExhibit(object string) string {
	name, ok := strings.CutPrefix(object, "prop_lobby_")
	if !ok {
		return ""
	}
	if name == "ken" || name == "luna" {
		return "figure"
	}
	for _, p := range kindProps {
		if name == p.exhibits[0] || name == p.exhibits[1] {
			return "plinth"
		}
	}
	return ""
}

// exhibitPick is what the pedestal under a lobby exhibit opens for a company type.
func exhibitPick(company string) string {
	if gameKind(company) {
		return "figure"
	}
	return "plinth"
}

// furnishLounge swaps the lounge's arcade cabinet for the company type's own prop on the same spot. The props fit inside the cabinet's 0.7 m collision square and under its 1.6 m, so the layout, the walkable floor and the break spot facing it are unchanged.
func furnishLounge(doc *sceneformat.SceneDoc, company string) {
	p, ok := kindProps[companyLook(company)]
	if !ok {
		return
	}
	for _, layer := range doc.Layers {
		for i := range layer.Objects {
			room := &layer.Objects[i]
			if room.ID != "room_lounge" {
				continue
			}
			for j := range room.Children {
				if room.Children[j].Model == "models/prop_arcade.glb" {
					room.Children[j].Model = "models/exhibit_" + p.lounge + ".glb"
				}
			}
		}
	}
}

// characterArt reports whether a room model's framed print is the game studio's character art or key art (party-*, guide-* and the harbor landscape), which another company type replaces with its own posters.
func characterArt(node string) bool {
	return strings.HasPrefix(node, "guide-") || strings.HasPrefix(node, "party-") || node == "harbor"
}

// companyFiles are the code editor's open tabs (0 and 1), source files (2 and 3) and folders (4 and 5) for a company type other than a game studio.
func companyFiles(company string) [6]string {
	switch company {
	case protocol.StudioKindAgency:
		return [6]string{"brief.md", "layout.go", "brand.go", "assets.go", "fonts", "exports"}
	case protocol.StudioKindContent:
		return [6]string{"edit.go", "render.go", "episode.go", "captions.go", "footage", "audio"}
	}
	return [6]string{"api.go", "handler.go", "service.go", "store.go", "migrations", "web"}
}

// coffeeTable lays the lounge coffee table for a company type other than a game studio, in place of the gamepads: laptops and a sticky-note pad, sketchbooks with a marker cup and a swatch fan, or a clapperboard and headphones.
func (b *fittings) coffeeTable() {
	const top = .456
	switch b.company {
	case protocol.StudioKindAgency:
		for i, c := range []int{0xd95f76, 0x3d6fa8} {
			x := float32(i)*.3 - .27
			b.place(&b.cube, c, x, top+.012+.016*float32(i), -.62, .24, .016, .3, 0, .18-.36*float32(i), 0)
			b.place(&b.cube, shell, x, top+.021+.016*float32(i), -.62, .225, .004, .285, 0, .18-.36*float32(i), 0)
		}
		b.cylinder(graphite, .27, top+.06, -.5, .08, .12)
		for k, c := range []int{0xffb347, 0x55ddd7, 0xf86256} {
			b.cylinder(c, .25+.02*float32(k), top+.15, -.51+.012*float32(k), .014, .1)
		}
		for k, c := range []int{0xf86256, 0xffb347, 0x55ddd7, 0x3975b6, 0xeae6db} {
			b.place(&b.cube, c, .2, top+.006+.003*float32(k), -.72, .04, .003, .22, 0, -.5+.22*float32(k), 0)
		}
	case protocol.StudioKindContent:
		b.box(graphite, -.18, top+.012, -.6, .28, .024, .2)
		for k := range 4 {
			b.box(shell, -.29+.07*float32(k), top+.026, -.53, .035, .004, .05)
		}
		b.place(&b.cube, graphite, -.18, top+.05, -.69, .28, .035, .03, -.35, 0, 0)
		for _, s := range []float32{-1, 1} {
			b.place(&b.disc, 0x2c3a52, .24+s*.08, top+.03, -.6, .09, .06, .09, 0, 0, math.Pi/2)
		}
		b.box(0x2c3a52, .24, top+.075, -.6, .16, .018, .035)
	default:
		for i, s := range []float32{-1, 1} {
			x, z := s*.215, float32(-.6)
			b.trim(graphite, x, top+.009, z, .30, .018, .2)
			b.place(&b.cube, ice, x, top+.018+.093, z-s*.119, .29, .19, .01, -s*.2, 0, 0)
			if i == 0 {
				b.box(0xffb347, 0, top+.005, -.45, .08, .01, .08)
			}
		}
	}
}

// Screen palette, as displayFrame's.
const (
	scrNavy   = 0x101626
	scrSlate  = 0x202b43
	scrPanel  = 0x161f32
	scrWhite  = 0xf2f4fc
	scrMuted  = 0x96aec8
	scrCyan   = 0x65c9ff
	scrGreen  = 0x62e5c1
	scrGold   = 0xffca79
	scrCoral  = 0xff8392
	scrViolet = 0xc3aeff
	scrPaper  = 0xfff4e2
	scrRed    = 0xff5d6c
	scrBlue   = 0x355c91
)

// sketch draws flat colour blocks, pixel labels and a company type's procedural skyline onto a canvas, the way displayFrame paints the game studio's screens. It never reads the game studio's character or key art.
type sketch struct {
	img     *image.RGBA
	company string
}

func newSketch(img *image.RGBA, company string) sketch {
	return sketch{img: img, company: company}
}

func rgb(c int) color.RGBA {
	return color.RGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 255}
}

func (s sketch) rect(x, y, w, h, c int) {
	draw.Draw(s.img, image.Rect(x, y, x+w, y+h), image.NewUniform(rgb(c)), image.Point{}, draw.Src)
}

func (s sketch) label(x, y, scale, c int, str string) {
	glyphs := image.NewRGBA(image.Rect(0, 0, 7*len(str), 14))
	pen := font.Drawer{Dst: glyphs, Src: image.NewUniform(rgb(c)), Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}
	pen.DrawString(str)
	xdraw.NearestNeighbor.Scale(s.img, image.Rect(x, y, x+scale*glyphs.Bounds().Dx(), y+14*scale), glyphs, glyphs.Bounds(), draw.Over, nil)
}

// fit draws a label centred in a box width, at the largest scale up to most that fits.
func (s sketch) fit(x, y, width, most, c int, str string) int {
	scale := max(1, min(most, width/(7*max(1, len(str)))))
	s.label(x+(width-7*scale*len(str))/2, y, scale, c, str)
	return scale
}

// skyline is the palette of a company type's backdrop: the sky from top to horizon, the sun or moon, the far and near towers, their lit windows and the water.
type skyline struct {
	top, horizon, sun, far, near, window, water int
}

var skylines = map[string]skyline{
	protocol.StudioKindSoftware: {top: 0x0b1120, horizon: scrBlue, sun: 0xe9eef7, far: 0x23324f, near: scrPanel, window: scrCyan, water: 0x0e1729},
	protocol.StudioKindAgency:   {top: scrCoral, horizon: scrGold, sun: scrPaper, far: 0xd0697d, near: scrBlue, window: scrPaper, water: 0x2a4f80},
	protocol.StudioKindContent:  {top: 0x2c2350, horizon: scrCoral, sun: scrGold, far: 0x45366e, near: 0x1a1730, window: scrGold, water: 0x1c1838},
}

// mix hashes two integers into a non-negative pseudo-random number, so the procedural skyline is the same on every build.
func mix(a, b int) int {
	v := uint32(a)*0x9e3779b1 ^ uint32(b)*0x85ebca77
	v ^= v >> 15
	v *= 0x2c1b3c6d
	v ^= v >> 12
	return int(v & 0x7fffffff)
}

// backdrop fills a box with the company type's own skyline, drawn procedurally where the game studio crops its harbor key art: a graded sky, a low sun, two rows of towers with lit windows and their reflection on the water. The skyline is a panorama three box heights wide, panned across the spare width by pan in [0, 1] like a crop of a wide picture.
func (s sketch) backdrop(x, y, w, h int, pan float64) {
	if w <= 0 || h <= 0 {
		return
	}
	look, ok := skylines[s.company]
	if !ok {
		look = skylines[protocol.StudioKindSoftware]
	}
	box := sketch{img: image.NewRGBA(image.Rect(0, 0, w, h)), company: s.company}
	wide := max(w, 3*h)
	off := int(float64(wide-w) * max(0, min(1, pan)))
	horizon := h * 64 / 100
	const bands = 24
	for k := range bands {
		a, b := rgb(look.top), rgb(look.horizon)
		t := func(p, q uint8) int { return int(p) + (int(q)-int(p))*k/(bands-1) }
		box.rect(0, horizon*k/bands, w, horizon/bands+2, t(a.R, b.R)<<16|t(a.G, b.G)<<8|t(a.B, b.B))
	}
	box.disc(float32(wide*7/10-off), float32(horizon-h*20/100), float32(h)*.09, look.sun)
	far := max(4, h/9)
	for i := range wide/far + 1 {
		tall := h * (10 + mix(i, 1)%20) / 100
		box.rect(i*far-off, horizon-tall, far*9/10, tall, look.far)
	}
	near := max(6, h/6)
	cell := max(2, h/48)
	for i := range wide/near + 1 {
		bx, tall := i*near-off, h*(8+mix(i, 2)%26)/100
		if bx+near < 0 || bx > w {
			continue
		}
		bw := near * 8 / 10
		box.rect(bx, horizon-tall, bw, tall, look.near)
		for r := 1; r*cell*2 < tall-cell; r++ {
			for c := 1; c*cell*2 < bw-cell; c++ {
				if mix(i*31+r, c)%3 == 0 {
					box.rect(bx+c*cell*2-cell, horizon-tall+r*cell*2-cell, cell, cell, look.window)
				}
			}
		}
	}
	box.rect(0, horizon, w, h-horizon, look.water)
	gap := max(3, h/30)
	for k := 1; horizon+k*gap < h; k++ {
		for j := off / (2 * near); j*2*near < off+w; j++ {
			if mix(k, j)%2 == 0 {
				box.rect(j*2*near+mix(j, k)%near-off, horizon+k*gap, near/2, max(1, gap/3), look.window)
			}
		}
		sun := wide*7/10 - off
		half := h * 9 / 100 * (h - horizon - k*gap) / max(1, h-horizon)
		box.rect(sun-half, horizon+k*gap, 2*half, max(1, gap/3), look.sun)
	}
	draw.Draw(s.img, image.Rect(x, y, x+w, y+h), box.img, image.Point{}, draw.Src)
}

func (s sketch) poly(c int, pts ...[2]float32) {
	// The rasterizer covers only the shape's bounds: a movie sheet is thousands of pixels wide, and rasterizing all of it for every small disc made a non-game office take about twice as long to build.
	minX, minY, maxX, maxY := pts[0][0], pts[0][1], pts[0][0], pts[0][1]
	for _, p := range pts[1:] {
		minX, minY, maxX, maxY = min(minX, p[0]), min(minY, p[1]), max(maxX, p[0]), max(maxY, p[1])
	}
	b := image.Rect(int(math.Floor(float64(minX))), int(math.Floor(float64(minY))), int(math.Ceil(float64(maxX))), int(math.Ceil(float64(maxY)))).Intersect(s.img.Bounds())
	if b.Empty() {
		return
	}
	ox, oy := float32(b.Min.X), float32(b.Min.Y)
	r := vector.NewRasterizer(b.Dx(), b.Dy())
	r.MoveTo(pts[0][0]-ox, pts[0][1]-oy)
	for _, p := range pts[1:] {
		r.LineTo(p[0]-ox, p[1]-oy)
	}
	r.ClosePath()
	r.Draw(s.img, b, image.NewUniform(rgb(c)), image.Point{})
}

func (s sketch) disc(cx, cy, r float32, c int) {
	var pts [20][2]float32
	for i := range pts {
		a := 2 * math.Pi * float64(i) / float64(len(pts))
		pts[i] = [2]float32{cx + r*float32(math.Cos(a)), cy + r*float32(math.Sin(a))}
	}
	s.poly(c, pts[:]...)
}

// lines draws n placeholder text lines of varying length.
func (s sketch) lines(x, y, w, n, gap, c, seed int) {
	for i := range n {
		s.rect(x, y+i*gap, w*(55+(i*37+seed*23)%45)/100, max(2, gap/3), c)
	}
}

// bars draws a column chart of n bars, the first shown of them lit.
func (s sketch) bars(x, y, w, h, n, shown, c, seed int) {
	step := w / n
	for j := range min(n, shown) {
		v := h * (30 + (j*37+seed*13+11)%70) / 100
		s.rect(x+j*step, y+h-v, step*2/3, v, c)
	}
}

func (s sketch) header(title string) {
	s.rect(0, 0, 768, 432, scrNavy)
	s.rect(0, 0, 768, 38, scrSlate)
	s.label(17, 6, 2, scrWhite, "YLDM")
	s.label(651, 7, 2, scrCyan, "STUDIO")
	s.label(150, 6, 2, scrWhite, title)
}

// tool draws a design tool's chrome around the canvas x 74..540: a tool column on the left and the palette and layers on the right.
func (s sketch) tool(title string, layers [4]string, frame int) {
	s.header(title)
	s.rect(0, 38, 66, 394, scrSlate)
	for i, t := range []string{"+", "T", "/", "O", "#", "A"} {
		s.label(23, 66+i*53, 2, scrMuted, t)
	}
	s.rect(544, 258+frame%4*37, 4, 31, scrGreen)
	s.label(550, 55, 2, scrWhite, "PALETTE")
	for i, c := range []int{scrGold, scrCoral, scrCyan, scrGreen, scrViolet, scrBlue} {
		s.rect(552+i%3*63, 104+i/3*40, 55, 34, c)
	}
	s.label(550, 221, 2, scrWhite, "LAYERS")
	for i, t := range layers {
		s.label(550, 263+i*37, 2, scrMuted, "+ "+t)
	}
}

// movie reports whether a slot's texture is a 12 x 10 movie sheet, whose frames companyFrame draws one by one.
func movie(kind string) bool {
	switch kind {
	case "audio", "marketing", "lobby", "play", "wall4":
		return true
	}
	return false
}

// companyFrame draws a frame of one screen program for a company type other than a game studio onto a 768 x 432 canvas and reports whether it covers the slot; the slots it leaves keep the game studio's program (mixing desk, code editor) or, for the status rows, its layout with the company's skyline in place of the guide. Every slot keeps the game studio's layout: movie sheets animate by frame, panned images keep their content inside the pan margins and the device screen stays in its left 284 columns.
func companyFrame(company, kind string, s sketch, frame int) bool {
	switch kind {
	case "play", "lineup", "design", "gallery", "launch", "meeting", "marketing", "device", "wall3", "wall4", "wall5", "lobby":
	default:
		if !strings.HasPrefix(kind, "print-") {
			return false
		}
		s.rect(0, 0, 768, 432, scrPaper)
		variant := map[string]int{"print-mira": 2, "print-ken": 0, "print-luna": 1}[kind]
		// The print panels are portrait; the slot's landscape image is stretched onto them, so the poster is drawn upright and squeezed in.
		print := image.NewRGBA(image.Rect(0, 0, 320, 560))
		drawPoster(company, newSketch(print, s.company), variant, variant+1)
		xdraw.ApproxBiLinear.Scale(s.img, s.img.Bounds(), print, print.Bounds(), draw.Src, nil)
		return true
	}
	switch company {
	case protocol.StudioKindAgency:
		agencyFrame(kind, s, frame)
	case protocol.StudioKindContent:
		contentFrame(kind, s, frame)
	default:
		softwareFrame(kind, s, frame)
	}
	return true
}

func softwareFrame(kind string, s sketch, frame int) {
	switch kind {
	case "play":
		s.header("APP   /   DASHBOARD")
		s.rect(0, 38, 150, 394, scrPanel)
		for i, item := range []string{"OVERVIEW", "USERS", "EVENTS", "RELEASES", "SETTINGS"} {
			if i == frame/24%5 {
				s.rect(0, 54+i*44, 150, 32, 0x304367)
			}
			s.label(16, 58+i*44, 2, scrMuted, item)
		}
		for i, key := range []string{"ACTIVE USERS", "REQUESTS / S", "ERROR RATE"} {
			x := 168 + i*198
			s.rect(x, 52, 184, 90, scrSlate)
			s.label(x+12, 60, 1, scrMuted, key)
			value := []string{fmt.Sprintf("%d.%dk", 12+frame/40, frame%10), fmt.Sprint(840 + frame*3), fmt.Sprintf("0.%02d%%", 12-frame%7)}[i]
			s.label(x+12, 84, 3, []int{scrWhite, scrCyan, scrGreen}[i], value)
		}
		s.rect(168, 156, 580, 240, scrSlate)
		s.bars(184, 172, 552, 208, 24, 1+frame*24/movieFrames, scrCyan, 3)
		cx, cy := float32(200+frame*4%520), float32(330-frame*3%140)
		s.poly(scrWhite, [2]float32{cx, cy}, [2]float32{cx, cy + 26}, [2]float32{cx + 7, cy + 19}, [2]float32{cx + 18, cy + 19})
	case "lineup":
		s.header("DESIGN SYSTEM   /   COMPONENTS")
		s.rect(40, 66, 180, 50, scrCyan)
		s.label(70, 77, 2, scrNavy, "PRIMARY")
		s.rect(40, 134, 180, 50, scrSlate)
		s.label(60, 145, 2, scrWhite, "SECONDARY")
		s.rect(250, 66, 300, 50, scrPanel)
		s.rect(250, 114, 300, 2, scrCyan)
		s.label(266, 77, 2, scrMuted, "Search...")
		s.rect(250, 134, 90, 50, scrGreen)
		s.disc(318, 159, 19, scrWhite)
		for i, c := range []int{scrCyan, scrGreen, scrGold, scrCoral, scrViolet, scrBlue} {
			x := 40 + i*84
			s.rect(x, 214, 72, 72, c)
			s.label(x+4, 292, 1, scrMuted, fmt.Sprintf("#%06x", c))
		}
		for i, t := range []string{"H1", "H2", "BODY", "CAPTION"} {
			scale := 5 - i
			s.label(580, 60+[]int{0, 80, 140, 186}[i], scale, scrWhite, "Aa")
			s.label(660, 70+[]int{0, 80, 140, 186}[i], 1, scrMuted, t)
		}
		s.lines(40, 330, 520, 4, 18, scrSlate, 1)
	case "design", "gallery":
		s.tool("UI DESIGN   /   SCREENS", [4]string{"Header", "Cards", "Tab bar", "Background"}, frame)
		if kind == "gallery" {
			s.rect(84, 60, 446, 340, 0xe9eef7)
			s.rect(84, 60, 446, 30, scrSlate)
			for k := range 3 {
				s.disc(float32(100+k*18), 75, 5, []int{scrCoral, scrGold, scrGreen}[k])
			}
			s.rect(84, 90, 110, 310, 0xd3dcea)
			for k := range 4 {
				s.rect(214+k%2*156, 110+k/2*140, 140, 120, 0xffffff)
				s.rect(226+k%2*156, 122+k/2*140, 70, 10, scrBlue)
				s.lines(226+k%2*156, 146+k/2*140, 110, 3, 18, 0xb9c6da, k)
			}
			return
		}
		for k := range 2 {
			x := 90 + k*220
			s.rect(x, 52, 190, 368, 0x2a3550)
			s.rect(x+10, 64, 170, 344, 0xe9eef7)
			s.rect(x+10, 64, 170, 46, []int{scrCyan, scrViolet}[k])
			for j := range 4 {
				s.rect(x+22, 124+j*70, 146, 58, 0xffffff)
				s.disc(float32(x+44), float32(153+j*70), 13, []int{scrGold, scrCoral, scrGreen, scrBlue}[(j+k)%4])
				s.lines(x+66, 140+j*70, 90, 2, 16, 0xb9c6da, j+k)
			}
		}
	case "launch":
		s.header("RELEASES   /   CHANGELOG")
		s.rect(40, 92, 688, 4, scrSlate)
		for i, v := range []string{"V1.0", "V1.4", "V1.8", "V2.0", "V2.4"} {
			x := 60 + i*160
			c := scrCyan
			if i == 3 {
				c = scrGold
			}
			s.disc(float32(x), 94, 12, c)
			s.label(x-28, 52, 2, c, v)
		}
		for i := range 6 {
			y := 136 + i*46
			tag := []string{"NEW", "FIX", "PERF"}[i%3]
			s.rect(40, y, 78, 30, []int{scrGreen, scrCoral, scrCyan}[i%3])
			s.label(50, y+2, 2, scrNavy, tag)
			s.rect(136, y+10, 260+(i*97)%300, 10, scrMuted)
		}
	case "meeting":
		s.header("ROADMAP   /   2027")
		for q := range 4 {
			x := 24 + q*184
			s.rect(x, 52, 172, 360, scrSlate)
			s.label(x+60, 62, 3, scrGold, fmt.Sprintf("Q%d", q+1))
			for j := range 3 {
				s.rect(x+14, 130+j*90, 144, 72, scrPanel)
				s.rect(x+14, 130+j*90, 8, 72, []int{scrCyan, scrGreen, scrViolet}[(q+j)%3])
				s.lines(x+32, 146+j*90, 110, 3, 16, scrMuted, q+j)
			}
		}
	case "marketing":
		s.header("LANDING PAGE   /   BUILDER")
		s.rect(24, 52, 520, 360, 0xe9eef7)
		s.rect(24, 52, 520, 150, scrBlue)
		s.rect(48, 84, 280, 22, scrWhite)
		s.rect(48, 118, 210, 12, 0xb9c6da)
		s.rect(48, 150, 120, 34, scrGold)
		for k := range 3 {
			s.rect(48+k*166, 224, 150, 160, 0xffffff)
			s.disc(float32(78+k*166), 256, 16, []int{scrCyan, scrGreen, scrCoral}[k])
			s.lines(62+k*166, 290, 120, 4, 20, 0xb9c6da, k)
		}
		turn(s, frame, func(w int, front bool) {
			s.rect(660-w/2, 210, w, 150, 0x2a3550)
			if front {
				s.rect(660-w/2+6, 218, max(0, w-12), 134, scrCyan)
			}
		})
	case "device":
		s.rect(0, 0, 284, 432, 0xf4f6fb)
		s.rect(0, 0, 284, 40, scrNavy)
		s.label(16, 6, 2, scrWhite, "9:41")
		s.label(14, 54, 3, scrNavy, "INBOX")
		for j := range 5 {
			y := 104 + j*54
			s.disc(36, float32(y+20), 16, []int{scrCyan, scrCoral, scrGold, scrGreen, scrViolet}[j])
			s.lines(62, y+8, 200, 2, 18, 0x8a9bb5, j)
		}
		s.rect(0, 378, 284, 54, scrNavy)
		for k := range 4 {
			s.disc(float32(36+k*70), 405, 9, []int{scrCyan, scrMuted, scrMuted, scrMuted}[k])
		}
	case "wall3":
		s.header("LATENCY   /   P95")
		s.rect(120, 80, 528, 280, scrSlate)
		prev := [2]float32{130, 300}
		for j := 1; j <= 24; j++ {
			p := [2]float32{130 + float32(j)*21, 300 - float32((j*41)%120) - 40*float32(math.Sin(float64(j)/3))}
			s.poly(scrCyan, prev, p, [2]float32{p[0], p[1] + 4}, [2]float32{prev[0], prev[1] + 4})
			prev = p
		}
		s.label(130, 370, 3, scrGreen, "42 ms")
	case "wall5":
		s.header("UPTIME   /   90 DAYS")
		for j := range 30 {
			c := scrGreen
			if j == 17 {
				c = scrGold
			}
			s.rect(120+j*18, 110, 13, 180, c)
		}
		s.label(120, 320, 4, scrWhite, "99.98%")
	case "wall4", "lobby":
		brandFilm(kind, s, frame, "PLATFORM", "V2.0", func(x, y int) {
			s.rect(x, y, 84, 84, scrCyan)
			s.rect(x+18, y+20, 48, 8, scrNavy)
			s.rect(x+18, y+38, 34, 8, scrNavy)
			s.rect(x+18, y+56, 42, 8, scrNavy)
		})
	}
}

func agencyFrame(kind string, s sketch, frame int) {
	switch kind {
	case "play":
		s.header("CLIENT   /   DECK")
		n, p := frame/20, frame%20
		w := 640
		if p >= 16 {
			// The slide turns edge-on before the next one.
			w = 640 * (20 - p) / 4
		}
		x := 64 + (640-w)/2
		s.rect(x, 56, w, 340, scrPaper)
		if w > 200 {
			field := []int{scrCoral, scrBlue, scrGold}[n%3]
			s.rect(x, 56, w*2/5, 340, field)
			s.backdrop(x+w*2/5+24, 80, w*3/5-48, 150, float64(n)/5)
			s.rect(x+w*2/5+24, 254, w*3/5-120, 22, scrNavy)
			s.lines(x+w*2/5+24, 296, w*3/5-60, 3, 22, 0x9aa3b5, n)
			s.disc(float32(x+60), 110, 26, scrPaper)
			s.label(x+30, 340, 2, scrPaper, fmt.Sprintf("%02d / 06", n+1))
		}
	case "lineup":
		s.header("MOOD   /   BOARD")
		s.rect(0, 38, 768, 394, 0xc9a77c)
		for i := range 4 {
			x, y := 30+i*180, 60+(i%2)*30
			s.rect(x-6, y-6, 172, 142, 0xfffbee)
			s.backdrop(x, y, 160, 120, float64(i)/3)
			s.disc(float32(x+80), float32(y-2), 6, scrRed)
		}
		for i, c := range []int{scrCoral, scrGold, scrCyan, scrGreen, scrViolet, scrBlue} {
			s.rect(30+i*70, 250, 60, 60, c)
		}
		for i := range 2 {
			x := 470 + i*140
			s.rect(x, 240, 124, 124, []int{0xfff07a, 0xffb4c3}[i])
			s.lines(x+12, 262, 100, 4, 22, 0x6b5a3e, i)
		}
		s.lines(30, 340, 400, 3, 22, 0x6b5a3e, 2)
	case "design", "gallery":
		s.tool("LAYOUT   /   ARTBOARDS", [4]string{"Headline", "Photo", "Logo", "Grid"}, frame)
		if kind == "gallery" {
			s.rect(84, 96, 446, 250, scrPaper)
			s.backdrop(84, 96, 260, 250, .6)
			s.rect(360, 120, 150, 28, scrNavy)
			s.rect(360, 160, 120, 14, scrCoral)
			s.disc(470, 300, 28, scrCoral)
			return
		}
		for k := range 2 {
			x := 92 + k*222
			s.rect(x, 52, 200, 368, []int{scrCoral, scrBlue}[k])
			for g := 1; g < 4; g++ {
				s.rect(x+g*50, 52, 1, 368, 0xffffff)
			}
			s.rect(x+18, 80, 150, 24, scrPaper)
			s.rect(x+18, 116, 110, 24, scrPaper)
			s.backdrop(x+18, 170, 164, 150, float64(k)*.7)
			s.disc(float32(x+160), 380, 18, scrPaper)
		}
	case "launch":
		s.header("DELIVERY   /   SCHEDULE")
		for i, task := range []string{"BRIEF", "CONCEPT", "DESIGN", "REVIEW", "PRINT", "LAUNCH"} {
			y := 64 + i*56
			s.label(20, y+8, 2, scrMuted, task)
			s.rect(150, y+20, 600, 1, scrSlate)
			s.rect(150+i*76, y+4, 120+(i%3)*30, 32, []int{scrCyan, scrGold, scrCoral, scrGreen, scrViolet, scrGold}[i])
		}
		s.rect(470, 52, 3, 344, scrRed)
	case "meeting":
		s.header("PITCH   /   CLIENT")
		s.rect(0, 38, 384, 394, scrCoral)
		s.label(40, 120, 7, scrPaper, "PITCH")
		s.rect(44, 240, 260, 16, scrPaper)
		s.rect(44, 270, 180, 16, scrPaper)
		s.disc(560, 170, 80, scrGold)
		s.disc(560, 170, 44, scrNavy)
		s.lines(420, 300, 320, 3, 26, scrMuted, 4)
	case "marketing":
		s.header("SOCIAL   /   CAMPAIGN")
		for k := range 9 {
			x, y := 24+k%3*172, 50+k/3*124
			if k%2 == 0 {
				s.backdrop(x, y, 160, 114, float64(k)/8)
			} else {
				s.rect(x, y, 160, 114, []int{scrCoral, scrGold, scrBlue, scrGreen}[k/2%4])
				s.rect(x+16, y+40, 110, 14, scrPaper)
			}
		}
		turn(s, frame, func(w int, front bool) {
			c := scrCoral
			if !front {
				c = scrGold
			}
			s.rect(660-w/2, 200, w, 160, c)
			s.rect(660-w/2, 190, w, 10, scrPaper)
		})
	case "device":
		s.rect(0, 0, 284, 432, scrPaper)
		s.rect(0, 0, 284, 40, scrNavy)
		s.label(16, 6, 2, scrWhite, "STUDIO")
		s.backdrop(0, 40, 284, 170, .5)
		s.rect(16, 226, 220, 20, scrNavy)
		s.rect(16, 258, 160, 12, 0x9aa3b5)
		s.rect(16, 288, 110, 34, scrCoral)
		for k := range 2 {
			s.rect(16+k*134, 340, 118, 80, []int{scrGold, scrBlue}[k])
		}
	case "wall3", "wall5":
		title, keys := "CAMPAIGN   /   REACH", []string{"REACH", "CLICKS", "CTR", "SHARES"}
		if kind == "wall5" {
			title, keys = "CAMPAIGN   /   CLIENTS", []string{"BRIEFS", "PITCHES", "WON", "LIVE"}
		}
		s.header(title)
		for i, key := range keys {
			x, y := 120+i%2*270, 70+i/2*150
			s.rect(x, y, 250, 132, scrSlate)
			s.label(x+14, y+10, 2, scrMuted, key)
			s.label(x+14, y+44, 4, []int{scrCoral, scrGold, scrCyan, scrGreen}[i], fmt.Sprint([]int{128, 46, 7, 312}[i]+i*3))
			s.bars(x+150, y+60, 90, 60, 6, 6, scrMuted, i)
		}
	case "wall4", "lobby":
		brandFilm(kind, s, frame, "AGENCY", "CAMPAIGN 01", func(x, y int) {
			s.disc(float32(x+42), float32(y+42), 42, scrCoral)
			s.disc(float32(x+42), float32(y+42), 22, scrPaper)
		})
	}
}

func contentFrame(kind string, s sketch, frame int) {
	switch kind {
	case "play":
		s.backdrop(0, 0, 768, 432, float64(frame)/movieFrames)
		s.rect(0, 0, 768, 38, scrNavy)
		s.label(17, 6, 2, scrWhite, "YLDM")
		s.label(150, 6, 2, scrWhite, "EP 05   /   HARBOR LIGHTS")
		s.rect(0, 380, 768, 52, scrNavy)
		s.poly(scrWhite, [2]float32{20, 392}, [2]float32{20, 420}, [2]float32{44, 406})
		s.rect(64, 402, 520, 6, scrSlate)
		s.rect(64, 402, 520*frame/movieFrames, 6, scrRed)
		t := 754 + frame*6
		s.label(604, 394, 2, scrWhite, fmt.Sprintf("%02d:%02d", t/60, t%60))
	case "lineup":
		s.header("WEEKLY   /   SCHEDULE")
		for i, day := range []string{"MON", "TUE", "WED", "THU", "FRI", "SAT", "SUN"} {
			x := 12 + i*108
			s.label(x+24, 52, 2, scrGold, day)
			s.backdrop(x, 86, 98, 74, float64(i)/6)
			s.label(x+4, 168, 1, scrWhite, fmt.Sprintf("EP %02d", i+1))
			s.lines(x+4, 190, 90, 3, 16, scrMuted, i)
			s.rect(x, 250, 98, 120, scrSlate)
			s.label(x+10, 262, 2, scrCyan, fmt.Sprintf("%d:00", 17+i%3))
		}
	case "design", "gallery":
		s.header("EDIT   /   TIMELINE")
		pan := .2
		if kind == "gallery" {
			pan = .8
		}
		s.backdrop(120, 48, 528, 220, pan)
		for t := range 4 {
			y := 284 + t*34
			s.label(10, y+6, 1, scrMuted, []string{"V2", "V1", "A1", "A2"}[t])
			s.rect(40, y, 720, 28, scrPanel)
			for k := range 4 {
				x := 44 + k*180 + (t*47)%60
				s.rect(x, y+3, 150-(t*29+k*17)%60, 22, []int{scrViolet, scrCyan, scrGreen, scrGold}[t])
			}
		}
		s.rect(300+frame%4*20, 276, 3, 150, scrRed)
	case "launch":
		s.header("PUBLISHING   /   CALENDAR")
		for d := range 28 {
			x, y := 24+d%7*104, 52+d/7*92
			s.rect(x, y, 96, 84, scrSlate)
			s.label(x+6, y+4, 1, scrMuted, fmt.Sprint(d+1))
			if d%3 != 1 {
				s.rect(x+8, y+30, 80, 18, []int{scrRed, scrCyan, scrGold}[d%3])
			}
			if d%5 == 0 {
				s.rect(x+8, y+54, 60, 18, scrGreen)
			}
		}
	case "meeting":
		s.header("WRITERS ROOM   /   SCRIPT")
		for a := range 3 {
			x := 24 + a*250
			s.label(x+70, 54, 3, scrGold, fmt.Sprintf("ACT %d", a+1))
			for j := range 3 {
				s.rect(x, 110+j*100, 230, 86, 0xfffbee)
				s.rect(x, 110+j*100, 230, 8, []int{scrRed, scrCyan, scrGreen}[a])
				s.lines(x+12, 130+j*100, 200, 3, 18, 0x6b5a3e, a+j)
			}
		}
	case "marketing":
		s.header("THUMBNAIL   /   EDITOR")
		zoom := int(12 * math.Sin(float64(frame)*2*math.Pi/movieFrames))
		s.backdrop(24-zoom, 60-zoom/2, 500+2*zoom, 300+zoom, .4)
		s.rect(24, 300, 500, 70, scrNavy)
		s.label(44, 160, 9, scrGold, "EP 5")
		s.label(40, 312, 3, scrWhite, "HARBOR LIGHTS")
		s.label(592, 98, 2, scrCyan, "PREVIEW")
		s.label(592, 177, 2, scrWhite, fmt.Sprintf("CTR %d.%d%%", 4+frame/40, frame%10))
	case "device":
		s.backdrop(0, 0, 284, 432, .55)
		s.rect(0, 0, 284, 40, scrNavy)
		s.label(16, 6, 2, scrWhite, "SHORTS")
		for k := range 3 {
			s.disc(250, float32(220+k*48), 15, scrPaper)
		}
		s.rect(0, 360, 284, 72, scrNavy)
		s.lines(16, 374, 220, 2, 22, scrMuted, 3)
	case "wall3", "wall5":
		title, first := "EPISODES   /   THIS WEEK", 4
		if kind == "wall5" {
			title, first = "EPISODES   /   TOP VIEWED", 1
		}
		s.header(title)
		for k := range 3 {
			x := 120 + k*180
			s.rect(x, 70, 164, 250, scrSlate)
			s.backdrop(x+8, 78, 148, 100, float64(k+first)/7)
			s.label(x+12, 190, 2, scrGold, fmt.Sprintf("EP %02d", first+k))
			s.lines(x+12, 230, 130, 2, 20, scrMuted, k)
			s.label(x+12, 286, 2, scrWhite, fmt.Sprintf("%d.%dk", 9+k*7, k+2))
		}
	case "wall4", "lobby":
		brandFilm(kind, s, frame, "ON AIR", "SEASON 2", func(x, y int) {
			if frame/15%2 == 0 {
				s.disc(float32(x+42), float32(y+42), 18, scrRed)
			}
			s.label(x+66, y+28, 2, scrWhite, "LIVE")
		})
	}
}

// turn spins a flat object about its vertical axis once over the movie, drawing it at the width its edge-on turn gives and telling whether its front faces the camera, beside the turntable's angle readout.
func turn(s sketch, frame int, shape func(width int, front bool)) {
	angle := 2 * math.Pi * float64(frame) / movieFrames
	c := math.Cos(angle)
	shape(8+int(110*math.Abs(c)), c >= 0)
	s.label(604, 98, 2, scrCyan, "PREVIEW")
	s.label(606, 177, 2, scrWhite, fmt.Sprintf("%03d DEG", frame*360/movieFrames))
}

// brandFilm is the reception and wall film: the company's skyline under the YLDM name and the company's line, with the company's mark drifting across. The lobby panel shows only the top 216 rows.
func brandFilm(kind string, s sketch, frame int, line, tag string, mark func(x, y int)) {
	if kind == "lobby" {
		s.backdrop(0, 0, 768, 216, float64(frame)/movieFrames)
		s.rect(0, 0, 326, 216, scrNavy)
		s.label(29, 23, 5, scrCyan, "YLDM")
		s.fit(0, 96, 326, 4, scrWhite, line)
		s.label(30, 165, 2, scrGold, tag)
		mark(470+int(40*math.Sin(2*math.Pi*float64(frame)/movieFrames)), 66)
		return
	}
	s.backdrop(0, 0, 768, 432, float64(frame)/movieFrames)
	s.rect(0, 374, 768, 58, scrNavy)
	s.label(32, 383, 3, scrGold, "YLDM    /    "+line)
	s.label(555, 385, 2, scrWhite, tag)
	mark(420+int(140*math.Sin(2*math.Pi*float64(frame)/movieFrames)), 150+int(30*math.Cos(4*math.Pi*float64(frame)/movieFrames)))
}

// companyFilm is a movie sheet (movieColumns x movieFrames/movieColumns frames) of a lobby, play or wall4 program for a company type other than a game studio, at flightFilm's frame size so the panels keep their texture budget.
func companyFilm(company, kind string) image.Image {
	w, h := 320, 180
	crop := image.Rect(0, 0, 768, 432)
	if kind == "lobby" {
		h, crop.Max.Y = 90, 216
	}
	sheet := image.NewRGBA(image.Rect(0, 0, w*movieColumns, h*(movieFrames/movieColumns)))
	canvas := image.NewRGBA(crop.Union(image.Rect(0, 0, 768, 432)))
	s := newSketch(canvas, company)
	for i := range movieFrames {
		companyFrame(company, kind, s, i)
		x, y := i%movieColumns*w, i/movieColumns*h
		xdraw.ApproxBiLinear.Scale(sheet, image.Rect(x, y, x+w, y+h), canvas, crop, draw.Src, nil)
	}
	return sheet
}

// posterSize is a framed print's image size at its frame's aspect: the harbor landscape 3:2, the party portraits 5:7 and the guide banners 1:2.
func posterSize(node string) (int, int) {
	switch {
	case node == "harbor":
		return 480, 320
	case strings.HasPrefix(node, "party-"):
		return 320, 448
	}
	return 256, 512
}

// companyPoster is the poster a company type hangs in a room model's character art frame, one design per frame so a wall of them varies.
func companyPoster(company, room, node string) *scenemodel.Texture {
	w, h := posterSize(node)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	heroes := []string{"guide-ken", "guide-luna", "guide-mira", "party-mira", "party-ken", "party-luna", "party-pilot", "party-scout", "party-maker"}
	n := 0
	for i, id := range heroes {
		if id == node {
			n = i
		}
	}
	variant := n % 4
	switch {
	case node == "harbor":
		variant = 3
	case room == "marketing" && strings.HasPrefix(node, "guide-"):
		// The marketing trio is one series.
		variant = 0
	}
	drawPoster(company, newSketch(img, company), variant, n+1)
	return &scenemodel.Texture{Name: "poster-" + company + "-" + room + "-" + node, Image: img, Mipmaps: true}
}

// drawPoster paints one of a company type's four poster designs onto the whole canvas, numbered n. Layouts are in fractions of the canvas, so the same design fills a banner, a portrait or a landscape frame.
func drawPoster(company string, s sketch, variant, n int) {
	b := s.img.Bounds()
	w, h := b.Dx(), b.Dy()
	px := func(f float64) int { return int(f * float64(w)) }
	py := func(f float64) int { return int(f * float64(h)) }
	accent := []int{scrCoral, scrCyan, scrGold, scrGreen, scrViolet}[n%5]
	switch company {
	case protocol.StudioKindAgency:
		switch variant {
		case 0:
			s.rect(0, 0, w, h, accent)
			s.rect(px(.08), py(.1), px(.7), py(.06), scrPaper)
			s.rect(px(.08), py(.19), px(.5), py(.06), scrPaper)
			s.disc(float32(px(.62)), float32(py(.55)), float32(min(w, h))*.22, scrNavy)
			s.disc(float32(px(.62)), float32(py(.55)), float32(min(w, h))*.1, scrPaper)
			s.fit(0, py(.84), w, 4, scrNavy, fmt.Sprintf("CAMPAIGN %02d", n))
		case 1:
			s.rect(0, 0, w, h, scrPaper)
			for k := range 4 {
				x, y := px(.1+float64(k%2)*.42), py(.08+float64(k/2)*.2)
				if k%2 == 0 {
					s.disc(float32(x+px(.17)), float32(y+py(.08)), float32(px(.14)), scrNavy)
				} else {
					s.rect(x, y, px(.34), py(.16), scrNavy)
				}
			}
			for k, c := range []int{scrCoral, scrGold, scrCyan, scrGreen} {
				s.rect(px(.1+float64(k)*.2), py(.52), px(.17), py(.1), c)
			}
			s.fit(0, py(.68), w, 8, scrNavy, "Aa")
		case 2:
			s.rect(0, 0, w, h, scrNavy)
			s.fit(0, py(.08), w, 12, scrPaper, "Aa")
			s.fit(px(.08), py(.5), px(.84), 3, scrGold, "ABCDEFG")
			s.fit(px(.08), py(.6), px(.84), 3, scrGold, "HIJKLMN")
			for k := range 4 {
				s.rect(px(.08), py(.74+float64(k)*.05), px(.3+float64(k)*.15), py(.02+float64(k)*.006), scrPaper)
			}
		default:
			s.backdrop(0, 0, w, py(.62), float64(n%4)/3)
			s.rect(0, py(.62), w, h-py(.62), accent)
			s.rect(px(.08), py(.68), px(.6), py(.06), scrNavy)
			s.rect(px(.08), py(.78), px(.42), py(.04), scrPaper)
			s.fit(0, py(.88), w, 3, scrNavy, "CAMPAIGN")
		}
	case protocol.StudioKindContent:
		switch variant {
		case 0:
			s.rect(0, 0, w, h, scrNavy)
			s.backdrop(0, py(.3), w, py(.45), .3)
			s.fit(0, py(.06), w, 10, scrGold, fmt.Sprintf("S%d", 1+n%3))
			cx, cy, r := float32(w)/2, float32(py(.525)), float32(min(w, h))*.12
			s.disc(cx, cy, r, scrRed)
			s.poly(scrWhite, [2]float32{cx - r*.35, cy - r*.5}, [2]float32{cx - r*.35, cy + r*.5}, [2]float32{cx + r*.55, cy})
			s.rect(px(.12), py(.82), px(.76), py(.04), scrPaper)
			s.rect(px(.24), py(.9), px(.52), py(.025), scrMuted)
		case 1:
			s.backdrop(0, 0, w, h, float64(n%4)/3)
			s.fit(0, py(.03), w, 8, scrPaper, "YLDM")
			for k := range 3 {
				s.rect(px(.08), py(.6+float64(k)*.08), px(.5-float64(k)*.1), py(.05), []int{scrGold, scrPaper, scrPaper}[k])
			}
			s.rect(px(.68), py(.86), px(.24), py(.1), scrPaper)
			for k := range 12 {
				s.rect(px(.7)+k*px(.24)/14, py(.87), max(1, px(.24)/28*(1+k%3)), py(.07), scrNavy)
			}
		case 2:
			s.rect(0, 0, w, h, scrSlate)
			for k := range 6 {
				x, y := px(.06+float64(k%2)*.47), py(.06+float64(k/2)*.31)
				s.backdrop(x, y, px(.41), py(.2), float64(k)/5)
				s.label(x, y+py(.21), max(1, w/220), scrGold, fmt.Sprintf("EP %d", k+1))
			}
		default:
			s.rect(0, 0, w, h, scrRed)
			s.rect(0, py(.5), w, py(.5), scrNavy)
			cx, cy, r := float32(w)/2, float32(py(.5)), float32(min(w, h))*.18
			s.disc(cx, cy, r, scrPaper)
			s.poly(scrRed, [2]float32{cx - r*.35, cy - r*.5}, [2]float32{cx - r*.35, cy + r*.5}, [2]float32{cx + r*.55, cy})
			s.fit(0, py(.8), w, 3, scrPaper, "NEW EPISODES")
		}
	default:
		switch variant {
		case 0:
			s.rect(0, 0, w, h, scrNavy)
			s.fit(0, py(.06), w, 10, accent, fmt.Sprintf("V%d.0", 1+n%3))
			x, y, ww, hh := px(.1), py(.34), px(.8), py(.44)
			s.rect(x, y, ww, hh, scrSlate)
			s.rect(x, y, ww, hh/9, 0x304367)
			for k := range 3 {
				s.disc(float32(x+hh/18+k*hh/9), float32(y+hh/18), float32(hh/40), []int{scrCoral, scrGold, scrGreen}[k])
			}
			s.rect(x, y+hh/9, ww/4, hh-hh/9, scrPanel)
			for k := range 4 {
				s.rect(x+ww/4+ww/16+k%2*ww*3/8, y+hh/6+k/2*hh*2/5, ww*5/16, hh/3, []int{scrCyan, scrViolet, scrGreen, scrGold}[k])
			}
			s.fit(0, py(.86), w, 3, scrWhite, "RELEASE")
		case 1:
			s.rect(0, 0, w, h, 0x13203a)
			for k, name := range []string{"CLIENT", "API", "SERVICES"} {
				y := py(.08 + float64(k)*.22)
				s.rect(px(.15), y, px(.7), py(.12), []int{scrCyan, scrViolet, scrGreen}[k])
				s.fit(px(.15), y+py(.03), px(.7), 3, scrNavy, name)
				s.rect(w/2-2, y+py(.12), 4, py(.1), scrMuted)
			}
			s.rect(px(.3), py(.8), px(.4), py(.12), scrGold)
			s.disc(float32(w)/2, float32(py(.8)), float32(px(.2)), scrGold)
			s.disc(float32(w)/2, float32(py(.8)), float32(px(.17)), 0xe0a84f)
		case 2:
			s.rect(0, 0, w, h, 0xe7eefb)
			x, y, ww, hh := px(.22), py(.08), px(.56), py(.84)
			s.rect(x, y, ww, hh, scrNavy)
			s.rect(x+ww/14, y+hh/24, ww-ww/7, hh-hh/12, 0xffffff)
			s.rect(x+ww/14, y+hh/24, ww-ww/7, hh/7, accent)
			for k := range 4 {
				s.rect(x+ww/7, y+hh/4+k*hh/6, ww-ww*2/7, hh/9, 0xdde4f0)
			}
		default:
			s.rect(0, 0, w, h, scrPaper)
			for k, c := range []int{scrNavy, scrBlue, scrCyan, scrGreen, scrGold, scrCoral} {
				s.rect(px(.08+float64(k%3)*.29), py(.06+float64(k/3)*.17), px(.25), py(.14), c)
			}
			s.fit(0, py(.42), w, 8, scrNavy, "Aa")
			for k := range 5 {
				s.rect(px(.08), py(.72+float64(k)*.05), px(.1+float64(k)*.16), py(.025), scrBlue)
			}
		}
	}
}

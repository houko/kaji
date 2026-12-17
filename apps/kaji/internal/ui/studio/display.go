package studio

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Atlas rows keep status changes on the existing per-draw UV path without rebuilding GPU textures.
var displayPhases = [...]string{"STANDBY", "PLANNING", "BUILDING", "REVIEWING", "REVIEW", "ACTION"}

func displayRow(kind string, c Crew, accepted int) int {
	switch kind {
	case "studio-wall1", "studio-support":
		return c.Headcount()
	case "studio-wall2", "studio-product", "studio-milestones":
		return accepted
	}
	if c.NeedsYou {
		return 5
	}
	switch c.Phase {
	case "planning":
		return 1
	case "building":
		return 2
	case "reviewing":
		return 3
	case "review":
		return 4
	}
	return 0
}

func displayFrame(kind string, art map[string]image.Image, frame int) *image.RGBA {
	heroes := [...]string{"ken", "luna", "mira", "pilot", "scout", "maker"}
	hero := heroes[frame/4%len(heroes)]
	img := image.NewRGBA(image.Rect(0, 0, 768, 432))
	const navy, slate, white, muted, cyan, green, gold, coral = 0x101626, 0x202b43, 0xf2f4fc, 0x96aec8, 0x65c9ff, 0x62e5c1, 0xffca79, 0xff8392
	ink := func(c int) *image.Uniform {
		return image.NewUniform(color.RGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 255})
	}
	rect := func(x, y, w, h, c int) { draw.Draw(img, image.Rect(x, y, x+w, y+h), ink(c), image.Point{}, draw.Src) }
	label := func(x, y, s, c int, str string) {
		glyphs := image.NewRGBA(image.Rect(0, 0, 7*len(str), 14))
		pen := font.Drawer{Dst: glyphs, Src: ink(c), Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}
		pen.DrawString(str)
		xdraw.NearestNeighbor.Scale(img, image.Rect(x, y, x+s*glyphs.Bounds().Dx(), y+14*s), glyphs, glyphs.Bounds(), draw.Over, nil)
	}
	portrait := func(id string, x, y, w, h int) {
		src := art[id]
		if src == nil {
			return
		}
		crop := src.Bounds()
		if crop.Dx()*h > crop.Dy()*w {
			dx := (crop.Dx() - crop.Dy()*w/h) / 2
			crop.Min.X += dx
			crop.Max.X -= dx
		} else {
			crop.Max.Y = crop.Min.Y + crop.Dx()*h/w
		}
		xdraw.BiLinear.Scale(img, image.Rect(x, y, x+w, y+h), src, crop, draw.Over, nil)
	}
	rect(0, 0, 768, 432, navy)
	rect(0, 0, 768, 38, slate)
	label(17, 6, 2, white, "YLDM")
	label(651, 7, 2, cyan, "STUDIO")
	switch kind {
	case "audio":
		label(132, 7, 2, white, "MIX   /   DEMO   48 kHz")
		for i, track := range []string{"DIALOG", "FOLEY", "AMBIENCE", "SCORE"} {
			y := 60 + i*84
			c := []int{cyan, gold, green, coral}[i]
			label(16, y+18, 2, c, track)
			rect(154, y, 584, 74, slate)
			for j := range 190 {
				h := 2 + ((j*43+i*21)%31)*((j+37*i)%29)/29
				rect(162+j*3, y+37-h, 2, h*2, c)
			}
		}
		for track := range 4 {
			level := int(16 + 12*math.Sin(float64(frame)*math.Pi/6+float64(track)*2))
			for j := range level {
				tone := green
				if j > 21 {
					tone = gold
				}
				rect(18+4*j, 120+track*84, 3, 6, tone)
			}
		}
		rect(162+frame*23, 47, 4, 353, white)
		rect(157+frame*23, 43, 14, 9, white)
	case "play":
		portrait("harbor", 0, 0, 768, 432)
		portrait("party-"+hero, 410+frame%4*7, 13, 236, 413)
		rect(16, 250, 405, 116, navy)
		label(33, 258, 6, white, "STARPORT")
		label(35, 333, 2, gold, "PLAYTEST   /   START")
	case "print-mira", "print-ken", "print-luna":
		id := strings.TrimPrefix(kind, "print-")
		rect(0, 0, 768, 432, 0xffe8c9)
		if src := art["party-"+id]; src != nil {
			xdraw.BiLinear.Scale(img, image.Rect(0, 0, 768, 432), src, src.Bounds(), draw.Over, nil)
		}
	case "lineup":
		label(143, 6, 2, white, "STARPORT    /    CHARACTER LINEUP")
		for i, id := range []string{"mira", "pilot", "ken", "luna", "scout", "maker"} {
			x := 10 + i*126
			if frame/4 == i {
				rect(x, 365, 117, 5, cyan)
			}
			rect(x, 51, 117, 314, 0xe7ded5)
			portrait("party-"+id, x, 51, 117, 314)
			label(x+16, 380, 2, gold, strings.ToUpper(id))
		}
	case "engineering", "security", "ops":
		label(180, 7, 2, white, "camera.go        walk.go       +")
		rect(176, 35, 134, 3, cyan)
		rect(0, 38, 157, 362, 0x161f32)
		for i, name := range []string{"EXPLORER", "v studio", "  camera.go", "  office.go", "  player.go", "  walk.go", "> models", "> sound"} {
			if i == 2 {
				rect(0, 53+29*i, 157, 28, 0x304367)
			}
			label(12, 60+29*i, 1, muted, name)
		}
		for i, line := range []string{"package studio", "", "func (w *world) turn(dx float32) {", "    w.orbit = wrap(w.orbit + dx)", "}", "", "func wrap(a float32) float32 {", "    for a > math.Pi {", "        a -= 2 * math.Pi", "    }", "    return a", "}"} {
			label(172, 56+28*i, 1, muted, fmt.Sprintf("%2d", i+1))
			x := 201
			for _, word := range strings.Split(line, " ") {
				c := white
				switch word {
				case "package", "func", "for", "return":
					c = 0xd99ffa
				case "float32", "wrap(a", "turn(dx":
					c = green
				case "math.Pi", "2":
					c = gold
				}
				if word != "" {
					label(x, 49+28*i, 2, c, word)
				}
				x += (len(word) + 1) * 14
			}
		}
		line := frame % 12
		if frame < 12 {
			rect(165, 75+line*28, 600, max(0, 321-line*28), navy)
		}
		rect(541, 51+line*28, 8, 20, white)
		rect(164, 47+28*line, 3, 26, cyan)
		rect(201, 74+line*28, 90+line*9, 2, green)
		rect(0, 398, 768, 34, 0x245b86)
		label(14, 402, 2, white, fmt.Sprintf("DEMO       Go     UTF-8           Ln %02d", line+1))
	case "marketing":
		label(155, 6, 2, white, "STARPORT  /  GEM TURNTABLE")
		for i := range 16 {
			rect(10+i*36, 46, 1, 338, slate)
		}
		for i := range 10 {
			rect(0, 54+i*36, 564, 1, slate)
		}
		label(604, 98, 2, cyan, "PREVIEW")
		label(606, 177, 2, white, fmt.Sprintf("%03d DEG", frame*15))
		drawGem(img, frame)
	case "design", "gallery", "launch", "meeting":
		label(160, 6, 2, white, "STARPORT    /    CHARACTER ART")
		if kind == "meeting" {
			portrait("party-"+hero, 0, 38, 246, 394)
			portrait("party-"+heroes[(frame/4+1)%6], 522, 38, 246, 394)
			label(288, 126, 4, gold, "STARPORT")
			label(306, 204, 2, white, "ART PREVIEW")
			label(320, 287, 2, cyan, fmt.Sprintf("%02d  /  06", frame/4+1))
			break
		}
		rect(0, 38, 66, 394, slate)
		for i, t := range []string{"+", "T", "/", "O", "#", "A"} {
			label(23, 66+i*53, 2, muted, t)
		}
		id := "guide-luna"
		if kind == "gallery" {
			id = "guide-ken"
		}
		zoom := frame % 4 * 6
		portrait(id, 74, 47, 242, 374)
		portrait("party-"+hero, 324-zoom/2, 47, 206+zoom, 374)
		rect(544, 258+frame%4*37, 4, 31, green)
		label(550, 55, 2, white, "PALETTE")
		for i, c := range []int{gold, coral, cyan, green, 0xc3aeff, 0x355c91} {
			rect(552+i%3*63, 104+i/3*40, 55, 34, c)
		}
		label(550, 221, 2, white, "LAYERS")
		for i, t := range []string{"Highlights", "Linework", "Uniform", "Background"} {
			label(550, 263+i*37, 2, muted, "+ "+t)
		}
	case "wall3", "wall5":
		team := []string{"party-ken", "party-mira", "party-scout"}
		if kind == "wall5" {
			team = []string{"party-luna", "party-pilot", "party-maker"}
		}
		portrait("harbor", 0, 0, 768, 432)
		for i := range team {
			portrait(team[(i+frame/8)%3], i*247+33, 10, 204, 420)
		}
	case "lobby":
		portrait("harbor", 0, 0, 768, 216)
		rect(0, 0, 326, 216, navy)
		label(29, 23, 5, cyan, "YLDM")
		label(29, 96, 4, white, "STARPORT")
		label(30, 165, 2, gold, strings.ToUpper(hero))
		portrait("party-"+hero, 480+frame%4*6, 0, 119, 216)
	case "device":
		portrait("harbor", 0, 0, 284, 432)
		portrait("party-"+hero, 30, 40, 224, 339)
		rect(0, 0, 284, 40, navy)
		label(18, 6, 2, cyan, "DEVICE PREVIEW")
		rect(0, 378, 284, 54, navy)
		label(20, 385, 3, white, strings.ToUpper(hero))
	case "wall4":
		portrait("harbor", 0, 0, 768, 432)
		portrait("party-"+hero, 385+frame%4*11, 12, 300, 407)
		rect(0, 374, 768, 58, navy)
		label(32, 383, 3, gold, "YLDM    /    STARPORT")
		label(555, 385, 2, white, strings.ToUpper(hero))
	default:
		title := "DEPARTMENT"
		id := "guide-ken"
		if kind == "wall1" || kind == "support" {
			title = "ON DUTY"
			id = "guide-mira"
		}
		if kind == "wall2" || kind == "product" || kind == "milestones" {
			title = "APPROVED"
			id = "guide-luna"
		}
		if kind == "data" {
			id = "harbor"
			title = "WORKFLOW"
		}
		if kind == "build" {
			title = "BUILD TEAM"
			rect(0, 0, 768, 432, navy)
			label(28, 24, 3, cyan, "YLDM   /   R&D")
			if version := core.App().Version; version != "" {
				label(28, 350, 3, muted, "KAJI  "+version)
			}
		} else {
			portrait(id, 405, 0, 363, 432)
		}
		label(28, 96, 4, muted, title)
		rect(30, 168, 330, 3, slate)
		pages := image.NewRGBA(image.Rect(0, 0, 512, 288*len(displayPhases)))
		original := img
		source := original.Bounds()
		if kind == "build" {
			source.Max.X = 432
		}
		for n, status := range displayPhases {
			img = image.NewRGBA(original.Bounds())
			draw.Draw(img, img.Bounds(), original, image.Point{}, draw.Src)
			tone := []int{cyan, gold, green, cyan, gold, coral}[n]
			if title == "ON DUTY" || title == "APPROVED" {
				label(32, 194, 8, white, fmt.Sprintf("%d / 4", min(4, n)))
				for k := range 4 {
					c := slate
					if k < n {
						c = green
					}
					rect(32+83*k, 343, 73, 12, c)
				}
			} else {
				if kind == "build" {
					label(28, 194, 6, tone, status)
				} else {
					label(28, 204, 5, tone, status)
					label(32, 335, 2, muted, "YLDM  /  PROJECT")
				}
			}
			xdraw.BiLinear.Scale(pages, image.Rect(0, 288*n, 512, 288*(n+1)), img, source, draw.Src, nil)
		}
		img = pages
	}
	return img
}

// One uploaded sheet per program. Status panels reserve a row per state, while reels play through all rows.
const displayColumns = 4

func reel(kind string) bool {
	switch kind {
	case "device", "audio", "play", "engineering", "security", "ops", "lineup", "design", "gallery", "marketing", "launch", "meeting", "wall3", "wall4", "wall5", "lobby":
		return true
	}
	return false
}

func workstationDisplay(kind string, art map[string]image.Image) *scenemodel.Texture {
	tex := &scenemodel.Texture{Name: "studio-" + kind, Mipmaps: true}
	first := displayFrame(kind, art, 0)
	if strings.HasPrefix(kind, "print-") {
		tex.Image = first
		return tex
	}
	const width, height = 384, 216
	sheet := image.NewRGBA(image.Rect(0, 0, displayColumns*width, len(displayPhases)*height))
	movie := reel(kind)
	var previews [displayColumns]*image.RGBA
	if !movie && kind != "build" {
		for i, id := range []string{"guide-luna", "guide-ken", "harbor", "guide-mira"} {
			if kind == "data" {
				id = []string{"harbor", "party-pilot", "party-maker", "party-scout"}[i]
			}
			if src := art[id]; src != nil {
				dst := image.NewRGBA(image.Rect(0, 0, 182, height))
				draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{24, 42, 71, 255}), image.Point{}, draw.Src)
				bounds := src.Bounds()
				if bounds.Dx()*height > bounds.Dy()*182 {
					pad := (bounds.Dx() - bounds.Dy()*182/height) / 2
					bounds.Min.X += pad
					bounds.Max.X -= pad
				} else {
					bounds.Max.Y = bounds.Min.Y + bounds.Dx()*height/182
				}
				xdraw.BiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)
				previews[i] = dst
			}
		}
	}
	stride := 1
	switch kind {
	case "device", "meeting", "lineup":
		stride = 4
	case "wall3", "wall5":
		stride = 8
	}
	src := first
	for row := range displayPhases {
		for col := range displayColumns {
			frame := row*displayColumns + col
			x, y := col*width, row*height
			area := image.Rect(0, row*288, 512, (row+1)*288)
			if movie {
				if frame != 0 && frame%stride == 0 {
					src = displayFrame(kind, art, frame)
				}
				area = src.Bounds()
				if kind == "lobby" {
					area.Max.Y = 216
				}
				if kind == "device" {
					area.Max.X = 284
				}
			}
			xdraw.NearestNeighbor.Scale(sheet, image.Rect(x, y, x+width, y+height), src, area, draw.Src, nil)
			if preview := previews[col]; preview != nil {
				draw.Draw(sheet, image.Rect(x+202, y, x+width, y+height), preview, image.Point{}, draw.Src)
			}
			if kind == "build" {
				for i := range 4 {
					tone := color.RGBA{44, 67, 98, 255}
					if i == col {
						tone = color.RGBA{93, 215, 220, 255}
					}
					draw.Draw(sheet, image.Rect(x+25+36*i, y+149, x+53+36*i, y+155), image.NewUniform(tone), image.Point{}, draw.Src)
				}
			}
			// Keep the scan line inside the display bezel.
			line := x + col*width/displayColumns
			if movie {
				line = x + frame*width/24
			}
			draw.Draw(sheet, image.Rect(line, y+height-6, line+width/24, y+height-2), image.NewUniform(color.RGBA{100, 224, 245, 255}), image.Point{}, draw.Src)
		}
	}
	tex.Image = sheet
	return tex
}

func setDisplayFrame(m *scenemodel.Material, row int, elapsed, distance float32) {
	kind := strings.TrimPrefix(m.BaseColorTexture.Name, "studio-")
	hz := float32(5)
	if kind == "marketing" || kind == "audio" || kind == "engineering" || kind == "security" || kind == "ops" {
		hz = 9
	}
	// Sample the same timeline at lower rates so a camera move never starts a reel over.
	if distance > 22 {
		elapsed = float32(math.Floor(float64(elapsed)))
	} else if distance > 13 {
		elapsed = float32(math.Floor(float64(elapsed*2))) * .5
	}
	frame := int(elapsed * hz)
	if !reel(kind) && kind != "build" {
		frame = int(elapsed * .75)
	}
	if reel(kind) {
		row = frame / displayColumns % len(displayPhases)
	}
	m.UVTransform.Scale = [2]float32{1.0 / displayColumns, 1.0 / float32(len(displayPhases))}
	m.UVTransform.Offset = [2]float32{float32(frame%displayColumns) / displayColumns, float32(row) / float32(len(displayPhases))}
}

// Project a faceted crystal around its vertical axis. The two tips and the equator form a convex hull, so only front-facing triangles need painting.
func drawGem(dst *image.RGBA, frame int) {
	var ring [7][2]float32
	for i := range 6 {
		angle := math.Pi * float64(frame+4*i) / 12
		ring[i] = [2]float32{284 + 136*float32(math.Sin(angle)), 191 + 39*float32(math.Cos(angle))}
	}
	ring[6] = ring[0]
	raster := vector.NewRasterizer(0, 0)
	for i := range 6 {
		a, b := ring[i], ring[i+1]
		for j, y := range []float32{62, 387} {
			if ((b[0]-a[0])*(y-a[1])-(b[1]-a[1])*(284-a[0]) > 0) != (j == 1) {
				continue
			}
			raster.Reset(300, 350)
			raster.MoveTo(a[0]-134, a[1]-45)
			raster.LineTo(b[0]-134, b[1]-45)
			raster.LineTo(150, y-45)
			raster.ClosePath()
			v := uint8(45 + int(b[0]-a[0]+136)/2)
			c := color.RGBA{v / 2, v, 239, 255}
			if j == 0 {
				c = color.RGBA{v, 215, 255, 255}
			}
			if i == 2 {
				c = color.RGBA{255, v, 90, 255}
			}
			raster.Draw(dst, image.Rect(134, 45, 434, 395), image.NewUniform(c), image.Point{})
		}
	}
}

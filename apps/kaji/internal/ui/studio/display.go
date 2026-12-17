package studio

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"

	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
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

func workstationDisplay(kind string, art map[string]image.Image) *scenemodel.Texture {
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
		label(132, 7, 2, white, "AUDIO    /    MIX    48 kHz")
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
		rect(421, 47, 3, 353, white)
	case "play":
		portrait("harbor", 0, 0, 768, 432)
		portrait("party-pilot", 423, 13, 236, 413)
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
		rect(0, 398, 768, 34, 0x245b86)
		label(14, 402, 2, white, "main       Go     UTF-8           Ln 11   Col 8")
	case "design", "gallery", "marketing", "launch", "meeting":
		label(160, 6, 2, white, "STARPORT    /    CHARACTER ART")
		if kind == "meeting" {
			portrait("guide-ken", 0, 38, 246, 394)
			portrait("guide-luna", 522, 38, 246, 394)
			label(288, 126, 4, gold, "STARPORT")
			label(306, 204, 2, white, "ART PREVIEW")
			label(320, 287, 2, cyan, "01  /  06")
			break
		}
		rect(0, 38, 66, 394, slate)
		for i, t := range []string{"+", "T", "/", "O", "#", "A"} {
			label(23, 66+i*53, 2, muted, t)
		}
		id := "guide-luna"
		if kind == "gallery" || kind == "marketing" {
			id = "guide-ken"
		}
		portrait(id, 74, 47, 242, 374)
		portrait("party-pilot", 324, 47, 206, 374)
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
		for i, id := range team {
			portrait(id, i*247+33, 10, 204, 420)
		}
	case "wall4", "lobby":
		portrait("harbor", 0, 0, 768, 432)
		rect(0, 374, 768, 58, navy)
		label(32, 383, 3, gold, "STARPORT    /    HARBOR")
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
	return &scenemodel.Texture{Name: "studio-" + kind, Image: img, Mipmaps: true}
}

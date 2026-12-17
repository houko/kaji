package studio

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"github.com/nsgo-dev/game/pkg/scenemodel"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Studio set dressing only. Live project information belongs to the panels opened by these objects.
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
	graph := func(x, y, w, h, index, c int) {
		for i := 0; i <= 4; i++ {
			rect(x, y+i*h/4, w, 2, 0x30425e)
		}
		for i := 0; i <= 8; i++ {
			rect(x+i*w/8, y, 1, h, 0x30425e)
		}
		for i := 0; i < w; i++ {
			t := float64(i) / float64(w)
			a := float64(index + 1)
			v := .25 + .28*t + .14*math.Sin(t*16+a) + .11*math.Sin(t*29*a) + .05*math.Cos(t*82+a)
			j := int(v * float64(h))
			if index%2 == 0 {
				rect(x+i, y+h-j, 1, j, 0x1a394e)
				rect(x+i, y+h-j, 2, 6, c)
			} else if i%(w/24) == 0 {
				rect(x+i, y+h-j, w/30, j, c)
			}
		}
	}
	rect(0, 0, 768, 432, navy)
	rect(0, 0, 768, 38, slate)
	label(17, 6, 2, white, "YLDM")
	label(651, 7, 2, cyan, "STUDIO")
	switch kind {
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
	case "product", "support", "lobby":
		label(155, 6, 2, white, "STARPORT    /    BOARD")
		for k, col := range []string{"Backlog", "In progress", "Review"} {
			x := 12 + k*251
			c := []int{gold, cyan, green}[k]
			label(x+9, 62, 2, c, col)
			for j := range 2 {
				rect(x, 108+j*151, 234, 135, slate)
				label(x+10, 119+j*151, 2, c, fmt.Sprintf("# %02d", k*2+j+1))
				label(x+10, 163+j*151, 2, white, []string{"Camera rig", "Map lighting", "Walk cycle", "UI motion", "Sound mix", "Color grade"}[k*2+j])
				label(x+10, 211+j*151, 1, muted, []string{"WORLD", "ANIMATION", "ART"}[k])
			}
		}
	default:
		panel := 0
		if strings.HasPrefix(kind, "wall") {
			panel = int(kind[4] - '0')
		}
		c := []int{green, gold, cyan, coral, 0xb8a4ff, 0x5bd6e5}[panel]
		label(144, 6, 2, white, "RENDER    /    FRAME PROFILE")
		label(28, 60, 3, c, []string{"GPU TIME", "DRAW CALLS", "MEMORY", "LIGHTS", "VERTICES", "FRAMES"}[panel])
		label(474, 55, 4, white, []string{"8.4 ms", "1,284", "2.6 GB", "128", "1.8 M", "60 fps"}[panel])
		graph(38, 144, 682, 210, panel, c)
		for j := range 5 {
			label(30+j*163, 380, 2, muted, fmt.Sprintf("%02d s", 15*j))
		}
	}
	return &scenemodel.Texture{Name: "studio-" + kind, Image: img, Mipmaps: true}
}

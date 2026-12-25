package studio

import (
	"fmt"
	"github.com/yldm-ai/kaji/packages/protocol"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

func fillRGBARect(img *image.RGBA, x, y, w, h, rgb int) {
	b := img.Bounds()
	x0, y0 := max(b.Min.X, x), max(b.Min.Y, y)
	x1, y1 := min(b.Max.X, x+w), min(b.Max.Y, y+h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	r, g, bl := uint8(rgb>>16), uint8(rgb>>8), uint8(rgb)
	stride := img.Stride
	pix := img.Pix
	// Fill first row, then copy it across subsequent rows.
	firstRow := pix[(y0-b.Min.Y)*stride+(x0-b.Min.X)*4 : (y0-b.Min.Y)*stride+(x1-b.Min.X)*4]
	for i := 0; i < len(firstRow); i += 4 {
		firstRow[i], firstRow[i+1], firstRow[i+2], firstRow[i+3] = r, g, bl, 255
	}
	for yy := y0 + 1; yy < y1; yy++ {
		dstRow := pix[(yy-b.Min.Y)*stride+(x0-b.Min.X)*4 : (yy-b.Min.Y)*stride+(x1-b.Min.X)*4]
		copy(dstRow, firstRow)
	}
}

// Atlas rows keep status changes on the existing per-draw UV path without rebuilding GPU textures.
var displayPhases = [...]string{"STANDBY", "PLANNING", "BUILDING", "REVIEWING", "REVIEW", "ACTION"}

func displayRow(kind string, c Crew, accepted int) int {
	return displayRowKind(strings.TrimPrefix(kind, "studio-"), c, accepted)
}

func displayRowKind(kind string, c Crew, accepted int) int {
	switch kind {
	case "wall1", "support":
		return c.Headcount()
	case "wall2", "product", "milestones":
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

// displayFrame draws one frame of a screen program for a company type. A game studio shows its character art and playtests; another type draws its own program for the slots companyFrame covers, its own skyline beside the status rows, and shares the rest (mixing desk, code editor). Only the game studio reads art.
func displayFrame(company, kind string, art map[string]image.Image, frame int) *image.RGBA {
	heroes := [...]string{"ken", "luna", "mira", "pilot", "scout", "maker"}
	hero := heroes[frame/4%len(heroes)]
	img := image.NewRGBA(image.Rect(0, 0, 768, 432))
	if !gameKind(company) && companyFrame(company, kind, newSketch(img, company), frame) {
		return img
	}
	const navy, slate, white, muted, cyan, green, gold, coral = 0x101626, 0x202b43, 0xf2f4fc, 0x96aec8, 0x65c9ff, 0x62e5c1, 0xffca79, 0xff8392
	var inkBuf image.Uniform
	var glyphBuf *image.RGBA
	rect := func(x, y, w, h, c int) { fillRGBARect(img, x, y, w, h, c) }
	label := func(x, y, s, c int, str string) {
		gw := 7 * len(str)
		if gw == 0 {
			return
		}
		if glyphBuf == nil || glyphBuf.Bounds().Dx() < gw {
			glyphBuf = image.NewRGBA(image.Rect(0, 0, max(gw, 256), 14))
		} else {
			for yy := range 14 {
				clear(glyphBuf.Pix[yy*glyphBuf.Stride : yy*glyphBuf.Stride+gw*4])
			}
		}
		sub := glyphBuf.SubImage(image.Rect(0, 0, gw, 14)).(*image.RGBA)
		inkBuf.C = color.RGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 255}
		pen := font.Drawer{Dst: sub, Src: &inkBuf, Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}
		pen.DrawString(str)
		xdraw.NearestNeighbor.Scale(img, image.Rect(x, y, x+s*gw, y+14*s), sub, sub.Bounds(), draw.Over, nil)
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
		xdraw.ApproxBiLinear.Scale(img, image.Rect(x, y, x+w, y+h), src, crop, draw.Over, nil)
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
			level := int(16 + 12*math.Sin(float64(frame)*math.Pi*8/movieFrames+float64(track)*2))
			for j := range level {
				tone := green
				if j > 21 {
					tone = gold
				}
				rect(18+4*j, 120+track*84, 3, 6, tone)
			}
		}
		rect(162+frame*568/movieFrames, 47, 4, 353, white)
		rect(157+frame*568/movieFrames, 43, 14, 9, white)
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
			xdraw.ApproxBiLinear.Scale(img, image.Rect(0, 0, 768, 432), src, src.Bounds(), draw.Over, nil)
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
		files := [...]string{"camera.go", "walk.go", "office.go", "player.go", "models", "sound"}
		if !gameKind(company) {
			files = companyFiles(company)
		}
		label(180, 7, 2, white, fmt.Sprintf("%-17s%-14s+", files[0], files[1]))
		rect(176, 35, 134, 3, cyan)
		rect(0, 38, 157, 362, 0x161f32)
		for i, name := range []string{"EXPLORER", "v studio", "  " + files[0], "  " + files[2], "  " + files[3], "  " + files[1], "> " + files[4], "> " + files[5]} {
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
		label(606, 177, 2, white, fmt.Sprintf("%03d DEG", frame*360/movieFrames))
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
		id, pan := "guide-ken", .3
		if kind == "wall1" || kind == "support" {
			title = "ON DUTY"
			id, pan = "guide-mira", .05
		}
		if kind == "wall2" || kind == "product" || kind == "milestones" {
			title = "APPROVED"
			id, pan = "guide-luna", .95
		}
		if kind == "data" {
			id, pan = "harbor", .6
			title = "WORKFLOW"
		}
		if kind == "build" {
			title = "BUILD TEAM"
			rect(0, 0, 768, 432, navy)
			label(28, 24, 3, cyan, "YLDM   /   R&D")
			if version := core.App().Version; version != "" {
				label(28, 350, 3, muted, "KAJI  "+version)
			}
		} else if gameKind(company) {
			portrait(id, 405, 0, 363, 432)
		} else {
			// Another company type shows its own skyline where the game studio shows a guide, each panel a different stretch of it.
			newSketch(img, company).backdrop(405, 0, 363, 432, pan)
		}
		label(28, 96, 4, muted, title)
		rect(30, 168, 330, 3, slate)
		rows := atlasRows(kind)
		cell := min(288, 4096/rows)
		pages := image.NewRGBA(image.Rect(0, 0, 512, cell*rows))
		original := img
		source := original.Bounds()
		if kind == "build" {
			source.Max.X = 432
		}
		buf := image.NewRGBA(original.Bounds())
		for n := range rows {
			status := displayPhases[n%len(displayPhases)]
			copy(buf.Pix, original.Pix)
			img = buf
			tone := []int{cyan, gold, green, cyan, gold, coral}[n%len(displayPhases)]
			if title == "ON DUTY" || title == "APPROVED" {
				count, total := n, 4
				if title == "APPROVED" && n > 4 {
					count, total = n-5, len(protocol.StudioCycle)
				}
				label(32, 194, 6, white, fmt.Sprintf("%d / %d", min(total, count), total))
				for k := range total {
					c := slate
					if k < count {
						c = green
					}
					rect(32+330*k/total, 343, 330/total-6, 12, c)
				}
			} else {
				if kind == "build" {
					label(28, 194, 6, tone, status)
				} else {
					label(28, 204, 5, tone, status)
					label(32, 335, 2, muted, "YLDM  /  PROJECT")
				}
			}
			xdraw.ApproxBiLinear.Scale(pages, image.Rect(0, cell*n, 512, cell*(n+1)), img, source, draw.Src, nil)
		}
		img = pages
	}
	return img
}

const movieFrames = 120
const movieColumns = 12

func reel(kind string) bool {
	switch kind {
	case "device", "audio", "play", "engineering", "security", "ops", "lineup", "design", "gallery", "marketing", "launch", "meeting", "wall3", "wall4", "wall5", "lobby":
		return true
	}
	return false
}

// Keep the studio overlays stationary while the flight path loops through the harbor.
func flightFilm(kind string, art map[string]image.Image) image.Image {
	const width = 320
	height := 180
	base := displayFrame(protocol.StudioKindGame, kind, art, 0)
	crop := base.Bounds()
	left := 0
	if kind == "lobby" {
		crop.Max.Y = 216
		height = 90
		left = 138
	}
	bg := image.NewRGBA(image.Rect(0, 0, width, height))
	xdraw.ApproxBiLinear.Scale(bg, bg.Bounds(), base, crop, draw.Src, nil)
	sheet := image.NewRGBA(image.Rect(0, 0, width*movieColumns, height*(movieFrames/movieColumns)))
	trailColor := color.RGBA{49, 95, 98, 130}
	for i := range movieFrames {
		o := image.Pt(i%movieColumns*width, i/movieColumns*height)
		area := bg.Bounds().Add(o)
		draw.Draw(sheet, area, bg, image.Point{}, draw.Src)
		// Parallax trails move at two depths behind the shuttle.
		for j := range 16 {
			x := left + (j*53+i*(1+j%2)*(width-left)/movieFrames)%(width-left)
			y := 5 + (j*31)%(height/2)
			x1 := min(width, x+3+j%5)
			if y < height && x < x1 {
				blendRGBARect(sheet, o.X+x, o.Y+y, x1-x, 1, trailColor)
			}
		}
		x := left - 15 + i*(width-left+60)/movieFrames
		y := height/3 + int(float32(height)*.17*sin(2*math.Pi*float32(i)/movieFrames))
		for j, line := range [8]string{"           ##", "          ###", "        ######", "    +++####@@###", " +++++############", "    +++########", "          ###", "           ##"} {
			py := y + j
			if py < 0 || py >= height {
				continue
			}
			for k := 0; k < len(line); k++ {
				c := line[k]
				px := x + k
				if c == ' ' || px < left || px >= width {
					continue
				}
				tint := color.RGBA{255, 248, 220, 255}
				switch c {
				case '+':
					tint = color.RGBA{72, 216, 255, 255}
				case '@':
					tint = color.RGBA{15, 62, 92, 255}
				case '#':
					if j > 4 {
						tint = color.RGBA{235, 145, 49, 255}
					}
				}
				sheet.SetRGBA(o.X+px, o.Y+py, tint)
			}
		}
	}
	return sheet
}

func blendRGBARect(img *image.RGBA, x, y, w, h int, c color.RGBA) {
	b := img.Bounds()
	x0, y0 := max(b.Min.X, x), max(b.Min.Y, y)
	x1, y1 := min(b.Max.X, x+w), min(b.Max.Y, y+h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sr, sg, sb, sa := uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	invA := 255 - sa
	stride := img.Stride
	pix := img.Pix
	for yy := y0; yy < y1; yy++ {
		off := (yy-b.Min.Y)*stride + (x0-b.Min.X)*4
		for xx := x0; xx < x1; xx++ {
			dr, dg, db, da := uint32(pix[off]), uint32(pix[off+1]), uint32(pix[off+2]), uint32(pix[off+3])
			pix[off] = uint8((sr*255 + dr*invA + 127) / 255)
			pix[off+1] = uint8((sg*255 + dg*invA + 127) / 255)
			pix[off+2] = uint8((sb*255 + db*invA + 127) / 255)
			pix[off+3] = uint8((sa*255 + da*invA + 127) / 255)
			off += 4
		}
	}
}

type displayCacheKey struct {
	company string
	kind    string
	version string
	hasArt  bool
}

var displayTexCache sync.Map // map[displayCacheKey]*scenemodel.Texture

// buildAudioSheet builds the 120-frame audio mixing sheet by rendering static waveforms once and reusing a single frame buffer.
func buildAudioSheet() *image.RGBA {
	const width, height = 224, 126
	const navy, slate, white, cyan, green, gold, coral = 0x101626, 0x202b43, 0xf2f4fc, 0x65c9ff, 0x62e5c1, 0xffca79, 0xff8392
	base := image.NewRGBA(image.Rect(0, 0, 768, 432))
	var inkBuf image.Uniform
	glyphBuf := image.NewRGBA(image.Rect(0, 0, 256, 14))
	label := func(dst *image.RGBA, x, y, s, c int, str string) {
		gw := 7 * len(str)
		if gw == 0 {
			return
		}
		for yy := range 14 {
			clear(glyphBuf.Pix[yy*glyphBuf.Stride : yy*glyphBuf.Stride+gw*4])
		}
		sub := glyphBuf.SubImage(image.Rect(0, 0, gw, 14)).(*image.RGBA)
		inkBuf.C = color.RGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 255}
		pen := font.Drawer{Dst: sub, Src: &inkBuf, Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}
		pen.DrawString(str)
		xdraw.NearestNeighbor.Scale(dst, image.Rect(x, y, x+s*gw, y+14*s), sub, sub.Bounds(), draw.Over, nil)
	}
	fillRGBARect(base, 0, 0, 768, 432, navy)
	fillRGBARect(base, 0, 0, 768, 38, slate)
	label(base, 17, 6, 2, white, "YLDM")
	label(base, 651, 7, 2, cyan, "STUDIO")
	label(base, 132, 7, 2, white, "MIX   /   DEMO   48 kHz")
	trackColors := [4]int{cyan, gold, green, coral}
	for i, track := range [4]string{"DIALOG", "FOLEY", "AMBIENCE", "SCORE"} {
		y := 60 + i*84
		c := trackColors[i]
		label(base, 16, y+18, 2, c, track)
		fillRGBARect(base, 154, y, 584, 74, slate)
		for j := range 190 {
			h := 2 + ((j*43+i*21)%31)*((j+37*i)%29)/29
			fillRGBARect(base, 162+j*3, y+37-h, 2, h*2, c)
		}
	}
	buf := image.NewRGBA(base.Bounds())
	sheet := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
	for i := range movieFrames {
		copy(buf.Pix, base.Pix)
		for track := range 4 {
			level := int(16 + 12*math.Sin(float64(i)*math.Pi*8/movieFrames+float64(track)*2))
			for j := range level {
				tone := green
				if j > 21 {
					tone = gold
				}
				fillRGBARect(buf, 18+4*j, 120+track*84, 3, 6, tone)
			}
		}
		fillRGBARect(buf, 162+i*568/movieFrames, 47, 4, 353, white)
		fillRGBARect(buf, 157+i*568/movieFrames, 43, 14, 9, white)
		x, y := i%movieColumns*width, i/movieColumns*height
		xdraw.NearestNeighbor.Scale(sheet, image.Rect(x, y, x+width, y+height), buf, buf.Bounds(), draw.Src, nil)
	}
	return sheet
}

// buildMarketingSheet builds the 120-frame game-studio gem turntable sheet by reusing static grid & rasterizer across frames.
func buildMarketingSheet() *image.RGBA {
	const width, height = 224, 126
	const navy, slate, white, cyan = 0x101626, 0x202b43, 0xf2f4fc, 0x65c9ff
	base := image.NewRGBA(image.Rect(0, 0, 768, 432))
	var inkBuf image.Uniform
	glyphBuf := image.NewRGBA(image.Rect(0, 0, 256, 14))
	label := func(dst *image.RGBA, x, y, s, c int, str string) {
		gw := 7 * len(str)
		if gw == 0 {
			return
		}
		for yy := range 14 {
			clear(glyphBuf.Pix[yy*glyphBuf.Stride : yy*glyphBuf.Stride+gw*4])
		}
		sub := glyphBuf.SubImage(image.Rect(0, 0, gw, 14)).(*image.RGBA)
		inkBuf.C = color.RGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 255}
		pen := font.Drawer{Dst: sub, Src: &inkBuf, Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}
		pen.DrawString(str)
		xdraw.NearestNeighbor.Scale(dst, image.Rect(x, y, x+s*gw, y+14*s), sub, sub.Bounds(), draw.Over, nil)
	}
	fillRGBARect(base, 0, 0, 768, 432, navy)
	fillRGBARect(base, 0, 0, 768, 38, slate)
	label(base, 17, 6, 2, white, "YLDM")
	label(base, 651, 7, 2, cyan, "STUDIO")
	label(base, 155, 6, 2, white, "STARPORT  /  GEM TURNTABLE")
	for i := range 16 {
		fillRGBARect(base, 10+i*36, 46, 1, 338, slate)
	}
	for i := range 10 {
		fillRGBARect(base, 0, 54+i*36, 564, 1, slate)
	}
	label(base, 604, 98, 2, cyan, "PREVIEW")
	buf := image.NewRGBA(base.Bounds())
	raster := vector.NewRasterizer(0, 0)
	sheet := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
	for i := range movieFrames {
		copy(buf.Pix, base.Pix)
		label(buf, 606, 177, 2, white, fmt.Sprintf("%03d DEG", i*360/movieFrames))
		drawGemWith(buf, i, raster)
		x, y := i%movieColumns*width, i/movieColumns*height
		xdraw.NearestNeighbor.Scale(sheet, image.Rect(x, y, x+width, y+height), buf, buf.Bounds(), draw.Src, nil)
	}
	return sheet
}

// workstationDisplay is the texture of one screen program for a company type. The texture keeps the slot's name and layout (movie sheet, panned image or status rows) for every type, so setDisplayFrame and the live feeds animate it the same way.
func workstationDisplay(company, kind string, art map[string]image.Image) *scenemodel.Texture {
	cacheable := activeAssets.Load() == nil
	var version string
	if kind == "build" {
		version = core.App().Version
	}
	key := displayCacheKey{company: company, kind: kind, version: version, hasArt: len(art) > 0}
	if cacheable {
		if cached, ok := displayTexCache.Load(key); ok {
			return cached.(*scenemodel.Texture)
		}
	}
	tex := &scenemodel.Texture{Name: "studio-" + kind, Mipmaps: true}
	switch kind {
	case "lobby", "play", "wall4":
		if !gameKind(company) {
			tex.Image = companyFilm(company, kind)
			break
		}
		tex.Image = flightFilm(kind, art)
	case "audio":
		tex.Image = buildAudioSheet()
	case "marketing":
		if gameKind(company) {
			tex.Image = buildMarketingSheet()
			break
		}
		const width, height = 224, 126
		sheet := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
		for i := range movieFrames {
			x, y := i%movieColumns*width, i/movieColumns*height
			src := displayFrame(company, kind, art, i)
			xdraw.NearestNeighbor.Scale(sheet, image.Rect(x, y, x+width, y+height), src, src.Bounds(), draw.Src, nil)
		}
		tex.Image = sheet
	case "engineering", "ops", "security":
		tex.Image = displayFrame(company, kind, art, 12)
	default:
		img := displayFrame(company, kind, art, 0)
		switch kind {
		case "device":
			img = img.SubImage(image.Rect(0, 0, 284, 432)).(*image.RGBA)
		}
		tex.Image = img
	}
	if cacheable {
		actual, _ := displayTexCache.LoadOrStore(key, tex)
		return actual.(*scenemodel.Texture)
	}
	return tex
}

func atlasRows(kind string) int {
	switch kind {
	case "wall2", "product", "milestones":
		return 5 + len(protocol.StudioCycle) + 1
	}
	return len(displayPhases)
}

func setDisplayFrame(m *scenemodel.Material, row int, elapsed float32) {
	setDisplayFrameKind(m, strings.TrimPrefix(m.BaseColorTexture.Name, "studio-"), row, elapsed)
}

func setDisplayFrameKind(m *scenemodel.Material, kind string, row int, elapsed float32) {
	uv := &m.UVTransform
	switch {
	case kind == "audio" || kind == "marketing" || kind == "lobby" || kind == "play" || kind == "wall4":
		const rows = movieFrames / movieColumns
		i := int(elapsed*60) % movieFrames
		uv.Scale = [2]float32{1.0 / movieColumns, 1.0 / rows}
		uv.Offset = [2]float32{float32(i%movieColumns) / movieColumns, float32(i/movieColumns) / rows}
	case reel(kind):
		x, y := float32(.045), float32(.045)
		switch kind {
		case "engineering", "security", "ops":
			x, y = 0, .08
		case "wall3", "wall5":
			x, y = .25, .12
		}
		uv.Scale = [2]float32{1 - x, 1 - y}
		uv.Offset = [2]float32{x * (.5 + .5*sin(elapsed*.71)), y * (.5 - .5*cos(elapsed*.91))}
	default:
		uv.Scale = [2]float32{1, 1.0 / float32(atlasRows(kind))}
		uv.Offset = [2]float32{0, float32(row) / float32(atlasRows(kind))}
	}
}

func drawGem(dst *image.RGBA, frame int) {
	drawGemWith(dst, frame, vector.NewRasterizer(0, 0))
}

func drawGemWith(dst *image.RGBA, frame int, raster *vector.Rasterizer) {
	var ring [7][2]float32
	for i := range 6 {
		angle := 2 * math.Pi * (float64(frame)/movieFrames + float64(i)/6)
		ring[i] = [2]float32{284 + 136*float32(math.Sin(angle)), 191 + 39*float32(math.Cos(angle))}
	}
	ring[6] = ring[0]
	var src image.Uniform
	for i := range 6 {
		a, b := ring[i], ring[i+1]
		for j, y := range [2]float32{62, 387} {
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
			src.C = c
			raster.Draw(dst, image.Rect(134, 45, 434, 395), &src, image.Point{})
		}
	}
}

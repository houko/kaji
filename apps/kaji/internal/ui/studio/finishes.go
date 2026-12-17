package studio

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/rand"
	"strconv"
	"strings"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// Small, shared tileable surfaces. Keep the room palette and the evening tint in the material multiplier.
func surfaceMap(kind string) *scenemodel.Texture {
	const size = 512
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	rng := rand.New(rand.NewSource(97))
	for y := range size {
		for x := range size {
			value := 245 + rng.Intn(10)
			switch kind {
			case "woven":
				value = 209 + rng.Intn(39)
				if (x/64+y/64)%2 == 0 {
					value += 5 * (y % 3)
				} else {
					value += 5 * (x % 3)
				}
				if x%64 == 0 || y%64 == 0 {
					value -= 16
				}
			case "oak":
				grain := float64(y)*.64 + 2*math.Sin(float64(x)*math.Pi/128) + math.Sin(float64(x+y)*math.Pi/32)
				value = 225 + int(12*math.Sin(grain)+6*math.Sin(3*grain)) + rng.Intn(12)
			case "stone":
				value = 240 + rng.Intn(11) + int(4*math.Sin(float64(y)*.11+math.Sin(float64(x)*.1)))
				if x%64 == 0 || y%64 == 0 {
					value = 210
				}
				if x%64 == 1 || y%64 == 1 {
					value = 255
				}
			}
			c := uint8(min(255, value))
			img.SetRGBA(x, y, color.RGBA{R: c, G: c, B: c, A: 255})
		}
	}
	return &scenemodel.Texture{Image: img, Mipmaps: true}
}

// Compose screen artwork at texture resolution rather than adding hundreds of tiny scene objects.
func workstationDisplay(room string) *scenemodel.Texture {
	img := image.NewRGBA(image.Rect(0, 0, 640, 384))
	fill := func(x, y, w, h, c int) {
		draw.Draw(img, image.Rect(x, y, x+w, y+h), image.NewUniform(color.RGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 255}), image.Point{}, draw.Src)
	}
	const bg = 0x11233b
	const dock = 0x233e59
	const mint = 0x5ce0ce
	const sky = 0x8fcdfd
	const gold = 0xffc574
	fill(0, 0, 640, 384, bg)
	fill(0, 0, 640, 30, dock)
	for i, c := range []int{0xf68c81, gold, mint} {
		fill(14+i*15, 11, 8, 8, c)
	}
	fill(502, 12, 114, 6, sky)
	fill(0, 30, 105, 354, 0x192f49)
	for i := range 12 {
		fill(12, 51+i*25, 9, 8, []int{sky, mint, gold}[i%3])
		fill(29, 53+i*25, 42+(i*19)%32, 5, 0x7698b9)
	}
	switch room {
	case "wall0", "wall1", "wall2", "wall3", "wall4", "wall5":
		panel := int(room[4] - '0')
		ink := []int{sky, mint, gold, 0xc799ff, 0xff9883, mint}[panel]
		fill(0, 0, 640, 384, bg)
		fill(32, 28, 28, 24, ink)
		fill(77, 34, 112+panel*25, 12, 0x93bad6)
		for row := range 5 {
			fill(32, 98+row*61, 576, 2, dock)
		}
		if panel%2 == 0 {
			for x := range 576 {
				t := float64(x + panel*41)
				h := int(117 + 49*math.Sin(t*.026) + 25*math.Cos(t*.06) + 37*math.Sin(t*.013))
				fill(x+32, 342-h, 1, h, 0x22445e)
				fill(x+32, 335-h, 1, 8, ink)
			}
		} else {
			for j := range 24 {
				h := 36 + (j*j*11+panel*j*37)%210
				fill(32+j*24, 342-h, 16, h, ink)
			}
		}
	case "engineering", "ops", "security":
		for i := range 20 {
			x := 128 + ((i/2)%4)*20
			for j := range 2 + (i*13)%4 {
				w := 15 + (19*i+29*j)%51
				fill(x, 48+i*16, w, 6, []int{0xb3c6e2, mint, 0xd397fd, gold, sky}[(i+j)%5])
				x += w + 9
			}
			fill(551, 45+i*6, 15+i*19%51, 3, 0x617fa3)
		}
	case "design", "marketing", "launch":
		for y := range 260 {
			fill(124, 47+y, 416, 1, 0x426bc2+(y/5)*0x010100)
		}
		for i := range 92 {
			dx := int(math.Sqrt(float64(46*46 - (i-46)*(i-46))))
			fill(394-dx, 78+i, 2*dx, 1, 0xffdfaf)
		}
		for x := range 416 {
			h := int(86 + 40*math.Sin(float64(x)*.02) + 23*math.Cos(float64(x)*.041))
			fill(124+x, 307-h, 1, h, 0x3873a2)
			h = int(46 + 22*math.Cos(float64(x)*.027))
			fill(124+x, 307-h, 1, h, 0x203e67)
		}
		for i, c := range []int{gold, sky, mint, 0xeb86ac, 0x9386db} {
			fill(557, 49+i*53, 59, 41, c)
			fill(129+i*82, 329, 71, 20, c)
		}
	default:
		for i := range 3 {
			fill(125+168*i, 47, 155, 77, dock)
			fill(138+168*i, 61, 55, 6, sky)
			for j := range 12 {
				h := 8 + (i*31+j*19)%28
				fill(138+168*i+11*j, 111-h, 7, h, []int{mint, gold, sky}[i])
			}
		}
		for i := range 6 {
			fill(125, 157+36*i, 491, 1, dock)
		}
		for x := range 490 {
			h := int(48 + .21*float64(x) + 21*math.Sin(float64(x)*.034) + 11*math.Sin(float64(x)*.075))
			fill(125+x, 336-h, 1, h, 0x205469)
			fill(125+x, 333-h, 1, 5, mint)
		}
	}
	return &scenemodel.Texture{Image: img, Mipmaps: true}
}

func finishSurfaces(scene *scenemodel.Built) {
	maps := map[string]*scenemodel.Texture{}
	wallPanels := map[string]int{}
	officeParts(scene, func(d *scenemodel.Drawable, i int, name string) {
		p := &d.Parts[i]
		m := &p.Material
		room, _ := officeRoom(d.Object)
		scale := d.Node.Local.Scale
		kind := ""
		switch {
		case name == "screen" && p.Mesh.Bounds().Size().Y*scale.Y > .11:
			content := room
			if strings.HasPrefix(d.Object, "room_") && d.Node.Name != "screen" && room != "meeting" {
				// Leave the countdown digits and their backdrop intact.
				if room == "launch" {
					return
				}
				content = "wall" + strconv.Itoa(wallPanels[room]%6)
				wallPanels[room]++
				// Split the instanced wall material so each panel can bind a different texture.
				p.MaterialID = uint32(scene.Materials)
				scene.Materials++
			} else if scene.Objects[d.Object].FindByName("monitor_dual_bare") != nil {
				content = "data"
				if room == "data" {
					content = "engineering"
				}
			}
			kind = "display-" + content
			if maps[kind] == nil {
				maps[kind] = workstationDisplay(content)
			}
			m.BaseColor = linearTint(0xffffff)
			m.Emissive = vec{}
			m.Unlit = true
			// Screen meshes can be atlas-mapped or unwrapped at different rotations.
			bounds := p.Mesh.Bounds()
			span := bounds.Size()
			if span.X <= 0 || span.Y <= 0 {
				return
			}
			p.Mesh.UVs = make([]math3d.Vec2, len(p.Mesh.Positions))
			for j, pos := range p.Mesh.Positions {
				p.Mesh.UVs[j] = math3d.Vec2{X: (pos.X - bounds.Min.X) / span.X, Y: 1 - (pos.Y-bounds.Min.Y)/span.Y}
			}
		case m.BaseColorTexture != nil:
			return
		case room != "floor" && scale.X > 3 && scale.Z > 3 && scale.Y < .025:
			kind = "woven"
		case room == "floor" && (name == "stone" || name == "tile") && scale.X > 2 && scale.Z > 2:
			kind = "stone"
			m.Clearcoat, m.ClearcoatRoughness = .22, .39
		case name == "vellum" || name == "oak" || name == "walnut" || name == "bark":
			kind = "oak"
		case name == "brass" || name == "champagne" || name == "bronze" || name == "steel":
			m.Clearcoat, m.ClearcoatRoughness = .32, .24
		}
		if kind == "" {
			return
		}
		if len(p.Mesh.UVs) == 0 {
			p.Mesh.UVs = make([]math3d.Vec2, len(p.Mesh.Positions))
			for k, v := range p.Mesh.Positions {
				normal := p.Mesh.Normals[k]
				u, t := v.X, v.Y
				if absf(normal.Y) > .7 {
					t = v.Z
				} else if absf(normal.X) > .7 {
					u = v.Z
				}
				p.Mesh.UVs[k] = math3d.Vec2{X: u + .5, Y: t + .5}
			}
		}
		if maps[kind] == nil {
			maps[kind] = surfaceMap(kind)
		}
		m.BaseColorTexture = maps[kind]
	})
}

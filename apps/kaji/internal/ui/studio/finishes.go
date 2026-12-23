package studio

import (
	"image"
	"image/color"
	"math"
	"math/rand"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// Small, shared tileable surfaces. Keep the room palette and the evening tint in the material multiplier.
func surfaceMap(kind string) *scenemodel.Texture {
	const size = 512
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	rng := rand.New(rand.NewSource(97))
	for y := range size {
		grain := 0
		if kind == "satin" {
			grain = rng.Intn(15) - 7
		}
		for x := range size {
			value := 245 + rng.Intn(10)
			switch kind {
			case "satin":
				// A single broad reflection crosses the pair. Keep horizontal grain finer than the panel edges.
				u := float64(x) / size
				value = int(181+32*math.Exp(-42*(u-.33)*(u-.33))+15*math.Exp(-75*(u-.86)*(u-.86))) + grain + rng.Intn(7) - 3
				img.SetRGBA(x, y, color.RGBA{R: uint8(value + 4), G: uint8(value + 12), B: uint8(value - 6), A: 255})
				continue
			case "woven":
				// Twill reverses at each rib. The broad lozenge remains visible when the yarns mip away.
				warp := x
				if x/16%2 != 0 {
					warp = -x
				}
				value = 218 + rng.Intn(17)
				if (y+warp)&3 < 2 {
					value += 15
				}
				diamond := absf(float32(x%128)-64) + absf(float32(y%128)-64)
				if diamond < 44 || diamond > 84 {
					value -= 9
				}
				if absf(diamond-64) < 2 {
					value -= 15
				}
			case "parquet":
				// Bookmatched oak. Cut the grain with each slat so it changes direction at the mitres.
				lane, u := x/128, x%128
				if lane%2 == 1 {
					u = 127 - u
				}
				v := (y + 512 - u) % 512
				board := float64(lane*16 + v/32)
				grain := float64(v%32)*.97 + 3*math.Sin(float64(u)*.049+board) + 1.7*math.Sin(float64(u)*.13+board)
				value = 218 + int(12*math.Sin(board*7.7)+5*math.Sin(grain)+3*math.Sin(grain*2.5)) + rng.Intn(9)
				if v%32 == 0 || u == 0 {
					value -= 45
				} else if v%32 == 1 || u == 127 {
					value += 18
				}
			case "oak":
				grain := float64(y)*.64 + 2*math.Sin(float64(x)*math.Pi/128) + math.Sin(float64(x+y)*math.Pi/32)
				value = 225 + int(12*math.Sin(grain)+6*math.Sin(3*grain)) + rng.Intn(12)
			case "stone":
				// Honed stone slabs with fine mineral veins and a chamfer on the grout line.
				u, v := float64(x)*math.Pi/256, float64(y)*math.Pi/256
				seam := math.Sin(2*u + 3*v + .45*math.Sin(7*u-v) + .14*math.Sin(24*v+3*u))
				value = 236 + rng.Intn(12) + int(5*math.Cos(u-2*v)+3*math.Sin(4*v))
				if math.Abs(seam) < .038 {
					value -= 12
				}
				if x%256 < 2 || y%256 < 2 {
					value = 197
				} else if x%256 == 2 || y%256 == 2 {
					value = 255
				}
			}
			c := uint8(min(255, value))
			img.SetRGBA(x, y, color.RGBA{R: c, G: c, B: c, A: 255})
		}
	}
	tex := &scenemodel.Texture{Name: "finish-" + kind, Image: img, Mipmaps: true}
	switch kind {
	case "parquet", "stone", "woven":
		tex.Sampler = render3d.SamplerLinearRepeat()
	}
	return tex
}

// finishSurfaces textures the office surfaces and programs its screens for a company type (companyLook), returning the display program cache that the station panels share.
func finishSurfaces(scene *scenemodel.Built, company string) func(string) *scenemodel.Texture {
	maps := map[string]*scenemodel.Texture{}
	art := map[string]image.Image{}
	for _, d := range scene.Drawables {
		if (d.Object == "room_lobby" || d.Object == "room_marketing") && (strings.HasPrefix(d.Node.Name, "guide-") || strings.HasPrefix(d.Node.Name, "party-") || d.Node.Name == "harbor") {
			for _, p := range d.Parts {
				if t := p.Material.BaseColorTexture; t != nil && t.Image != nil {
					art[d.Node.Name] = t.Image
				}
			}
		}
	}
	display := func(content string) *scenemodel.Texture {
		key := "display-" + content
		if maps[key] == nil {
			maps[key] = workstationDisplay(company, content, art)
		}
		return maps[key]
	}
	wallPanels := map[string]int{}
	officeParts(scene, func(d *scenemodel.Drawable, i int, name string) {
		p := &d.Parts[i]
		m := &p.Material
		room, _ := officeRoom(d.Object)
		scale := d.Node.Local.Scale
		board := name == "snow" && scale.X > 2 && scale.Y > 1 && strings.HasPrefix(d.Node.Name, "decor.") && (room == "design" || room == "product" || room == "support")
		parent := d.Node.Parent()
		isDoor := parent != nil && (parent.Name == "lift0Left" || parent.Name == "lift0Right" || parent.Name == "lift1Left" || parent.Name == "lift1Right")
		kind := ""
		switch {
		case room == "floor" && isDoor:
			if name != "nickel" {
				return
			}
			kind = "satin"
			splitSurface(scene, p)
			m.BaseColor = linearTint(0xffffff)
			m.Metallic = .23
			m.Roughness = .57
			m.Emissive = vec{X: .078, Y: .077, Z: .072}
			start := float32(0)
			if strings.HasSuffix(parent.Name, "Right") {
				start = .5
			}
			bounds := p.Mesh.Bounds()
			p.Mesh.UVs = make([]math3d.Vec2, len(p.Mesh.Positions))
			for j, v := range p.Mesh.Positions {
				u := (v.X - bounds.Min.X) / bounds.Size().X
				p.Mesh.UVs[j] = math3d.Vec2{X: start + u*.5, Y: (v.Y - bounds.Min.Y) / bounds.Size().Y}
			}
		case board || (name == "screen" || (name == "screenoff" && (room == "engineering" || room == "data"))) && p.Mesh.Bounds().Size().Y*scale.Y > .11:
			content := room
			if strings.HasPrefix(d.Object, "room_") && d.Node.Name != "screen" && room != "meeting" {
				// The release countdown uses physical digits.
				if room == "launch" {
					return
				}
				// Project the display in front of the old raised bar meshes.
				pos := d.Node.Local.Pos
				pos.Z += .042
				d.Node.SetPosition(pos)
				content = "wall" + strconv.Itoa(wallPanels[room]%6)

				if board {
					content = room
					if room == "design" {
						content = "lineup"
					}
				}
				if room == "data" && scale.X > 2 {
					content = "data"
				}
				wallPanels[room]++
			} else if scene.Objects[d.Object].FindByName("monitor_dual_bare") != nil {
				content = "data"
				if room == "data" || room == "product" {
					content = "engineering"
				}
			}
			if !board && room == "design" && d.Node.Local.Pos.X > 0 {
				content = "gallery"
			}
			// The kiosk that stands in for the arcade cabinet plays the company's demo; on a lobby pedestal it shows the product on a device.
			if scene.Objects[d.Object].FindByName("kiosk") != nil {
				content = "play"
				if room == "lobby" {
					content = "device"
				}
			}
			// Monitors share glTF geometry across rooms but each program owns its material and UVs.
			splitSurface(scene, p)
			kind = "display-" + content
			display(content)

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
		case !gameKind(company) && strings.HasPrefix(d.Object, "room_") && characterArt(d.Node.Name) && m.BaseColorTexture != nil:
			// Another company type hangs its own posters in the game studio's character art frames, keeping each frame's shape.
			splitSurface(scene, p)
			key := "poster-" + room + "-" + d.Node.Name
			if maps[key] == nil {
				maps[key] = companyPoster(company, room, d.Node.Name)
			}
			m.BaseColorTexture = maps[key]
			return
		case m.BaseColorTexture != nil:
			return
		case room != "floor" && scale.X > 3 && scale.Z > 3 && scale.Y < .025:
			kind = "woven"
		case room == "floor" && name == "vellum" && scale.X > 3 && scale.Z > 3 && scale.Y < .025:
			kind = "parquet"
			m.Clearcoat, m.ClearcoatRoughness = .18, .31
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
		// Each floor plane has unit UVs regardless of room dimensions. Specify repeat counts in metres, independently from the display atlas transforms.
		switch kind {
		case "stone", "parquet", "woven":
			splitSurface(scene, p)
			span := float32(2.4)
			if kind == "woven" {
				span = 1.6
			}
			m.UVTransform.Scale = [2]float32{scale.X / span, scale.Z / span}
		}
		if maps[kind] == nil {
			maps[kind] = surfaceMap(kind)
		}
		m.BaseColorTexture = maps[kind]
		if strings.HasPrefix(kind, "display-") && !strings.HasPrefix(m.BaseColorTexture.Name, "studio-print-") {
			setDisplayFrame(m, 0, 0)
		}
	})
	return display
}

// A copied glTF part retains its private instancing keys. Give displays, lift panels and floor finishes independent UVs and bindings.
func splitSurface(scene *scenemodel.Built, p *scenemodel.Part) {
	*p = scenemodel.Part{Mesh: p.Mesh, Material: p.Material, MeshID: uint32(scene.Meshes), MaterialID: uint32(scene.Materials), VertexColors: p.VertexColors}
	scene.Materials++
	scene.Meshes++
}

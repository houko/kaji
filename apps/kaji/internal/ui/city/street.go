package city

import (
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

var names = [count]func(*core.Scope) string{locales.CityGarden, locales.CityCafe, locales.CityArcade, locales.CityMarket, locales.CityMusic, locales.CitySky}

const (
	cream    = 0xffe5b7
	ink      = 0x243654
	brass    = 0xe8ac54
	coral    = 0xec604a
	jade     = 0x228477
	glass    = 0x498eb0
	luminous = 1 << 24
	light    = luminous | 0xffd797
	mint     = luminous | 0x65ffdc
	pink     = luminous | 0xff68a2
)

var paint = [count]uint32{0x549d77, 0xce513a, 0x6550a3, 0xad3940, 0x128287, 0x345490}

type model struct {
	parts  []sceneformat.ObjectDoc
	colors map[string]uint32
	night  bool
}

func (m *model) shape(kind string, c uint32, x, y, z, width, height, depth float32) *sceneformat.ObjectDoc {
	id := "part" + strconv.Itoa(len(m.colors))
	m.colors[id] = c
	m.parts = append(m.parts, sceneformat.ObjectDoc{ID: id, Mesh: kind, X: x, Y: y, PosZ: z, ScaleX: &width, ScaleY: &height, ScaleZ: &depth})
	return &m.parts[len(m.parts)-1]
}
func (m *model) box(c uint32, x, y, z, width, height, depth float32) *sceneformat.ObjectDoc {
	return m.shape("box", c, x, y, z, width, height, depth)
}
func (m *model) cylinder(c uint32, x, y, z, r, h float32) *sceneformat.ObjectDoc {
	return m.shape("cylinder", c, x, y, z, 2*r, h, 2*r)
}
func (m *model) ball(c uint32, x, y, z, r float32) {
	m.shape("sphere", c, x, y, z, 2*r, 2*r, 2*r)
}
func (m *model) group(id string, pos vec, angle float32, draw func(*model)) {
	child := &model{colors: m.colors, night: m.night}
	draw(child)
	m.parts = append(m.parts, sceneformat.ObjectDoc{ID: id, X: pos.X, Y: pos.Y, PosZ: pos.Z, RotY: angle, Children: child.parts})
}

func build(night bool) (*scenemodel.Built, error) {
	m := &model{night: night, colors: map[string]uint32{}}
	ambient, sun := float32(.85), float32(2.35)
	sky, horizon, fill := "#2893eb", "#ffecc2", "#f1f4ff"
	if night {
		ambient, sun = .32, .5
		sky, horizon, fill = "#090e38", "#755699", "#b4bdff"
	}
	m.parts = append(m.parts, sceneformat.ObjectDoc{ID: "sun", RotX: -.92, RotY: -.64, Light: &sceneformat.LightDoc{Kind: "directional", Color: "#fff0d5", Intensity: &sun, Shadows: true}})
	m.boulevard()
	m.harbor()
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Environment: &sceneformat.EnvironmentDoc{
		AmbientColor: fill, AmbientIntensity: &ambient,
		Sky: &sceneformat.SkyDoc{Kind: "gradient", Zenith: sky, Horizon: horizon, Ground: fill},
		Fog: &sceneformat.FogDoc{Mode: "linear", Start: 22, End: 88, Color: horizon},
	}}
	// Build resolves every object path by scanning its layer. Keep the search bounded without splitting animated subtrees.
	addLayer := func(parts []sceneformat.ObjectDoc) {
		name := "block" + strconv.Itoa(len(doc.Layers))
		doc.Layers = append(doc.Layers, sceneformat.LayerDoc{Name: name, Objects: parts})
	}
	for batch := range slices.Chunk(m.parts, 32) {
		addLayer(batch)
	}
	for v := range count {
		shop := &model{night: night, colors: m.colors}
		shop.store(v)
		for parts := range slices.Chunk(shop.parts, 48) {
			pos := v.local(0, 0, 0)
			addLayer([]sceneformat.ObjectDoc{{ID: "shop" + strconv.Itoa(len(doc.Layers)), X: pos.X, PosZ: pos.Z, RotY: -arrival(v).yaw, Children: parts}})
		}
	}
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		return nil, err
	}
	// Share a single material slot across all instances of the same finish.
	ids := map[uint32]uint32{}
	for _, d := range scene.Drawables {
		c := m.colors[d.Object]
		if _, ok := ids[c]; !ok {
			ids[c] = uint32(len(ids))
		}
		p := &d.Parts[0]
		p.MaterialID = ids[c]
		linear := func(channel uint32) float32 { return float32(math.Pow(float64(channel&255)/255, 2.2)) }
		p.Material.BaseColor = math3d.Vec4{X: linear(c >> 16), Y: linear(c >> 8), Z: linear(c), W: 1}
		p.Material.Unlit = c&luminous != 0
		p.Material.Roughness = .76
	}
	return scene, nil
}

func (m *model) boulevard() {
	m.box(0x157fa0, 0, -.53, 0, 210, .5, 210)
	m.box(0xd4ae8a, -8, -.35, 0, 64, .66, 46)
	m.box(0x505e72, -9, -.028, 0, 65, .06, 6.4)
	for i := -12; i <= 8; i++ {
		x := float32(i) * 2.7
		m.box(cream, x, .007, 0, 1.34, .012, .08)
		for _, s := range []float32{-1, 1} {
			m.box(0xad9586, x, .001, s*5.55, .018, .012, 4.55)
			m.box(cream, x, .003, s*3.25, 2.65, .04, .16)
		}
	}
	for _, x := range []float32{-13, 0, 13} {
		for i := -4; i <= 4; i++ {
			m.box(0xfff2d1, x, .02, float32(i)*.69, 2.65, .012, .35)
		}
	}
	for j := -5; j <= 5; j++ {
		m.box(ink, 23, .53, float32(j)*3.4, .14, 1.16, .14)
	}
	m.box(brass, 23, 1.09, 0, .12, .1, 34)
	// The viaduct spans the far end of the boulevard, above the pedestrian precinct.
	for j := -3; j <= 3; j++ {
		m.box(0x657080, -24, 2.7, float32(j*8), 1, 5.6, 1.1)
	}
	m.box(ink, -24, 5.55, 0, 3, .55, 95)
	m.box(brass, -22.48, 5.7, 0, .06, .13, 95)
	m.group("train", vec{X: -24, Y: 5.88}, 0, func(train *model) {
		for j := -1; j <= 1; j++ {
			z := float32(j) * 6.1
			train.box(coral, 0, 1, z, 2.25, 2, 6)
			train.box(cream, 0, 1.95, z, 2.3, .22, 6)
			train.box(ink, 1.13, 1.2, z, .025, 1, 5.9)
			for w := -2; w <= 2; w++ {
				train.box(light, 1.15, 1.2, z+float32(w)*1.15, .03, .82, .94)
			}
		}
	})
	for j := -3; j <= 3; j++ {
		for _, s := range []float32{-1, 1} {
			x := float32(j * 9)
			m.tower(x, s*float32(23+j%2*2), float32(9+(j+3)*7%14), s)
			if j >= -2 && j <= 2 {
				m.tower(x+4, s*44, float32(13+(j+3)*13%17), s)
			}
		}
		m.group("west"+strconv.Itoa(j), vec{X: -35, Z: float32(j) * 9}, math.Pi/2, func(b *model) {
			b.tower(0, 0, float32(12+(j+4)*9%14), -1)
		})
	}
	for i := 0; i < 4; i++ {
		m.group("walker"+strconv.Itoa(i), vec{}, 0, func(b *model) {
			b.box(paint[i], 0, .94, 0, .48, .65, .32)
			b.ball(0xffbd8a, 0, 1.5, 0, .27)
			b.cylinder([]uint32{ink, coral, brass, jade}[i], 0, 1.66, 0, .285, .21)
			b.cylinder(ink, 0, 1.55, .1, .29, .04)
			for _, s := range []float32{-1, 1} {
				b.box(ink, s*.097, 1.47, .257, .05, .077, .035)
				b.group(legID(i, s), vec{X: .11 * s, Y: .67}, 0, func(leg *model) {
					leg.box(ink, 0, -.34, 0, .18, .62, .21)
					leg.box(cream, 0, -.59, .04, .2, .14, .33)
				})
				b.box(paint[i], .29*s, .99, 0, .12, .45, .24)
				b.ball(0xffbd8a, .29*s, .72, 0, .08)
			}
		})
	}
}

func (m *model) tower(x, z, h, s float32) {
	m.box(0x497190, x, h/2, z, 8.6, h, 7)
	m.box(0x7b97aa, x, h+.3, z, 7.6, .6, 6)
	m.box(ink, x+1, h+1, z, 2.8, 1.7, 2.8)
	for j := 0; j < 7; j++ {
		y := h - float32(j)*2.15 - 1
		if y < 1 {
			break
		}
		c := uint32(0x90c6d8)
		if m.night && j%3 != 2 {
			c = light
		}
		m.box(c, x, y, z-3.51*s, 7.7, 1, .05)
	}
	for j := -2; j <= 2; j++ {
		m.box(0x375370, x+float32(j)*1.7, h/2, z-3.57*s, .16, h, .1)
	}
}

func legID(i int, s float32) string { return "leg" + strconv.Itoa(i*2+int((s+1)/2)) }
func animate(scene *scenemodel.Built, t float32, camera vec) {
	scene.Objects["wheel"].SetRotation(math3d.QuatFromEuler(t*.08, 0, 0))
	scene.Objects["train"].SetPosition(vec{X: -24, Y: 5.88, Z: float32(math.Mod(float64(t*6+30), 60)) - 30})
	for i := 0; i < 4; i++ {
		n := scene.Objects["walker"+strconv.Itoa(i)]
		s := float32(i%2*2 - 1)
		n.SetPosition(vec{X: s * (float32(math.Mod(float64(t*1.35+float32(i)*11+13), 46)) - 23), Z: s * 3.84, Y: .034 * abs(sin(t*5))})
		n.SetRotation(math3d.QuatFromEuler(0, s*math.Pi/2, 0))
		n.SetVisible(n.Local.Pos.Sub(camera).Len() > 2.35)
		for _, side := range []float32{-1, 1} {
			scene.Objects[legID(i, side)].SetRotation(math3d.QuatFromEuler(side*.49*sin(t*5), 0, 0))
		}
	}
}

func (m *model) harbor() {
	m.box(0x754e4b, 38, .03, 0, 10, .58, 22)
	for _, s := range []float32{-1, 1} {
		m.box(cream, 37, 4, s*2, .54, 9, .53).RotX = -s * .46
		for _, x := range []float32{27, 31, 35, 40, 46} {
			m.box(0x80d4d9, x, -.252, s*x*.32, .16, .02, 3)
			m.box(0x80d4d9, x, -.252, s*x*.12, .16, .02, 2)
		}
	}
	m.group("wheel", vec{X: 37, Y: 8.4}, 0, func(wheel *model) {
		wheel.cylinder(brass, 0, 0, 0, .89, 2.1).RotZ = math.Pi / 2
		for i := 0; i < 20; i++ {
			a := float32(i) * math.Pi / 10
			wheel.box(cream, 0, 3.55*cos(a), 3.55*sin(a), .1, 7.1, .12).RotX = a
			wheel.box(mint, 0, 7*cos(a), 7*sin(a), .19, .18, 2.25).RotX = a
			if i%2 == 0 {
				wheel.ball([]uint32{pink, brass, light, mint}[i/2%4], 0, 7*cos(a), 7*sin(a), .71)
			}
		}
	})
	for _, x := range []float32{-19.5, -6.5, 6.5, 19.5} {
		m.box(ink, x, 5.69, 0, .046, .046, 15.8)
		for i := -6; i <= 6; i++ {
			z := float32(i) * 1.19
			drop := 1.34 - .018*z*z
			m.cylinder(ink, x, 5.69-drop*.5, z, .016, drop)
			m.ball([]uint32{light, light, mint, pink}[(i+6)%4], x, 5.69-drop, z, .14)
		}
	}
}

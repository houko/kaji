package city

import (
	"embed"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

var names = [count]func(*core.Scope) string{locales.CityGarden, locales.CityCafe, locales.CityArcade, locales.CityMarket, locales.CityMusic, locales.CitySky}

//go:embed city.jpg
var Cover []byte

//go:embed models/waterfront.glb models/*_1k.hdr
var cityFiles embed.FS

// StreetFiles exposes the same embedded street and lighting to the adjoining campus.
func StreetFiles() fs.FS { return cityFiles }

const StreetModel = "models/waterfront.glb"
const DaySky = "models/wide_street_01_1k.hdr"

type pedestrian struct {
	body             *scene3d.Node
	arm, thigh, knee [2]*scene3d.Node
}

type district struct {
	*scenemodel.Built
	wheel, train *scene3d.Node
	cabins       [16]*scene3d.Node
	people       [4]pedestrian
}

// PrepareDayStreet sets the same sky fill and window finishes on both sides of the gate before the scene copies the cached glTF materials.
func PrepareDayStreet(assets *scenemodel.Assets, env *sceneformat.EnvironmentDoc) error {
	model, err := assets.Model(StreetModel)
	if err != nil {
		return err
	}
	env.AmbientColor = "#f1f4fa"
	env.AmbientIntensity = sceneformat.Float32(.38)
	env.IBLIntensity = sceneformat.Float32(1.08)
	// Skip material cloning if this cached model was already prepared for daylight.
	for i := range model.Materials {
		if model.Materials[i].Name == "glazing_day" {
			return nil
		}
	}
	// The train, wheel and furniture share the original finishes. Make one daylight variant per finish for the building meshes only.
	facade := make(map[int]int)
	for i, mat := range model.Materials {
		switch mat.Name {
		case "glazing":
			// Opaque upper panes stand in for glass over recessed rooms.
			mat.BaseColorFactor = math3d.Vec4{X: .29, Y: .43, Z: .52, W: 1}
			mat.MetallicFactor, mat.RoughnessFactor = 0, .15
		case "lit":
			mat.BaseColorFactor = math3d.Vec4{X: .34, Y: .38, Z: .39, W: 1}
			mat.MetallicFactor, mat.RoughnessFactor = 0, .24
		case "tower":
			mat.BaseColorFactor = math3d.Vec4{X: .42, Y: .55, Z: .61, W: 1}
			mat.MetallicFactor, mat.RoughnessFactor = .12, .22
		case "display":
			mat.MetallicFactor = 0
		case "frame":
			mat.BaseColorFactor = math3d.Vec4{X: .105, Y: .132, Z: .15, W: 1}
			mat.MetallicFactor, mat.RoughnessFactor = .24, .44
		default:
			continue
		}
		mat.Name += "_day"
		facade[i] = len(model.Materials)
		model.Materials = append(model.Materials, mat)
	}
	for _, mesh := range model.Meshes {
		if !strings.HasPrefix(mesh.Name, "venue_") && !strings.HasPrefix(mesh.Name, "block_") {
			continue
		}
		for j, part := range mesh.Primitives {
			if id, ok := facade[part.Material]; ok {
				mesh.Primitives[j].Material = id
			}
		}
	}
	return nil
}

type cachedCityMode struct {
	once sync.Once
	env  scenemodel.Environment
	err  error
}

var (
	sharedCityAssets = sync.OnceValue(func() *scenemodel.Assets { return scenemodel.NewAssets(cityFiles) })
	cityDayCache     cachedCityMode
	cityNightCache   cachedCityMode
	daySkyOnce       sync.Once
	daySkyCube       *render3d.HDRCubemap
	daySkyErr        error
)

var pendantIDs = [count]string{"pendant0", "pendant1", "pendant2", "pendant3", "pendant4", "pendant5"}

func cityObjects(daylight string, sun float32) []sceneformat.ObjectDoc {
	objects := make([]sceneformat.ObjectDoc, 0, 2+int(count))
	objects = append(objects,
		sceneformat.ObjectDoc{ID: "waterfront", Model: StreetModel},
		sceneformat.ObjectDoc{ID: "sun", RotX: -.69, RotY: 1.18, Light: &sceneformat.LightDoc{Kind: "directional", Color: daylight, Intensity: &sun, Shadows: true, Shadow: sceneformat.ShadowSettings{MaxDistance: 34, Softness: 1.3}}},
	)
	tint := [count]string{"#fff1d8", "#ffdcaf", "#c7edff", "#ffe0b6", "#ffc98a", "#c2dfff"}
	for v := range count {
		pos := v.local(0, 3.29, -3.45)
		objects = append(objects, sceneformat.ObjectDoc{ID: pendantIDs[v], X: pos.X, Y: pos.Y, PosZ: pos.Z, Light: &sceneformat.LightDoc{Kind: "point", Color: tint[v], Intensity: sceneformat.Float32(19), Range: 6.5}})
	}
	return objects
}

func prepareCityMode(night bool) (*scenemodel.Assets, scenemodel.Environment, error) {
	assets := sharedCityAssets()
	cache := &cityDayCache
	if night {
		cache = &cityNightCache
	}
	cache.once.Do(func() {
		sky, haze := DaySky, "#c1d1de"
		envDoc := &sceneformat.EnvironmentDoc{}
		if night {
			envDoc.AmbientColor = "#c7d4e6"
			envDoc.AmbientIntensity = sceneformat.Float32(.073)
			envDoc.IBLIntensity = sceneformat.Float32(.31)
			sky, haze = "models/shanghai_bund_1k.hdr", "#18263a"
		} else {
			envDoc.AmbientColor = "#f1f4fa"
			envDoc.AmbientIntensity = sceneformat.Float32(.38)
			envDoc.IBLIntensity = sceneformat.Float32(1.08)
		}
		envDoc.Sky = &sceneformat.SkyDoc{Kind: "hdr", HDR: sky, RadianceSize: 128}
		envDoc.Fog = &sceneformat.FogDoc{Mode: "linear", Start: 25, End: 93, Color: haze}

		// Warm the shared street glTF model and bake the HDR sky/IBL concurrently on cold start.
		// Day/night material overrides are applied per built scene so both modes share one decoded model and texture cache.
		var (
			wg       sync.WaitGroup
			modelErr error
			envBuilt *scenemodel.Built
			envErr   error
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, modelErr = assets.Model(StreetModel)
		}()

		envBuilt, envErr = scenemodel.Build(&sceneformat.SceneDoc{
			Version:     sceneformat.CurrentVersion,
			Environment: envDoc,
		}, scene3d.NewScene().Root(), assets)
		if envErr == nil && !night {
			envErr = SetDaySky(envBuilt)
		}
		wg.Wait()
		if modelErr != nil {
			cache.err = modelErr
			return
		}
		if envErr != nil {
			cache.err = envErr
			return
		}
		env := envBuilt.Environment
		env.ToneMap.Operator = render3d.ToneMapNeutral
		ao := render3d.DefaultSSAOConfig()
		ao.Radius, ao.Intensity, ao.SampleCount = .44, 1.7, 12
		if !night {
			ao.Intensity = 1.05
		}
		env.SSAO, env.HasSSAO = ao, true
		cache.env = env
	})
	return assets, cache.env, cache.err
}

// applyCityStreetMaterials applies daylight facade finishes or nighttime emissives onto a freshly built
// scene without mutating the shared glTF document, letting day and night reuse one decoded model & JPEG cache.
func applyCityStreetMaterials(scene *scenemodel.Built, night bool) {
	model := scene.Models["waterfront"]
	if model == nil || model.Doc == nil {
		return
	}
	byNode := make(map[*scene3d.Node]*scenemodel.Drawable, len(scene.Drawables))
	for _, d := range scene.Drawables {
		if d.Object == "waterfront" {
			byNode[d.Node] = d
		}
	}
	var dayIDs [5]uint32 // glazing, lit, tower, display, frame
	for gi, node := range model.Nodes {
		d := byNode[node]
		if d == nil || gi >= len(model.Doc.Nodes) {
			continue
		}
		mi := model.Doc.Nodes[gi].Mesh
		if mi < 0 || mi >= len(model.Doc.Meshes) {
			continue
		}
		mesh := &model.Doc.Meshes[mi]
		isFacade := !night && (strings.HasPrefix(mesh.Name, "venue_") || strings.HasPrefix(mesh.Name, "block_"))
		if !night && !isFacade {
			continue
		}
		part := 0
		for _, prim := range mesh.Primitives {
			if prim.Mode != gltf.ModeTriangles && prim.Mode != gltf.ModeTriangleStrip && prim.Mode != gltf.ModeTriangleFan {
				continue
			}
			if part < len(d.Parts) && prim.Material >= 0 && prim.Material < len(model.Doc.Materials) {
				matName := model.Doc.Materials[prim.Material].Name
				p := &d.Parts[part]
				if night {
					switch matName {
					case "lit":
						p.Material.Emissive = vec{X: 1, Y: .64, Z: .32}
					case "lamp":
						p.Material.Emissive = vec{X: 3, Y: 2, Z: 1}
					}
				} else {
					slot := -1
					switch matName {
					case "glazing":
						p.Material.BaseColor = math3d.Vec4{X: .29, Y: .43, Z: .52, W: 1}
						p.Material.Metallic, p.Material.Roughness = 0, .15
						slot = 0
					case "lit":
						p.Material.BaseColor = math3d.Vec4{X: .34, Y: .38, Z: .39, W: 1}
						p.Material.Metallic, p.Material.Roughness = 0, .24
						slot = 1
					case "tower":
						p.Material.BaseColor = math3d.Vec4{X: .42, Y: .55, Z: .61, W: 1}
						p.Material.Metallic, p.Material.Roughness = .12, .22
						slot = 2
					case "display":
						p.Material.Metallic = 0
						slot = 3
					case "frame":
						p.Material.BaseColor = math3d.Vec4{X: .105, Y: .132, Z: .15, W: 1}
						p.Material.Metallic, p.Material.Roughness = .24, .44
						slot = 4
					}
					if slot >= 0 {
						if dayIDs[slot] == 0 {
							dayIDs[slot] = uint32(scene.Materials)
							scene.Materials++
						}
						p.MaterialID = dayIDs[slot]
					}
				}
			}
			part++
		}
	}
}

func build(night bool) (*district, error) {
	assets, env, err := prepareCityMode(night)
	if err != nil {
		return nil, err
	}
	sun, daylight := float32(3.5), "#fff1db"
	if night {
		sun, daylight = .37, "#a8c4ff"
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "city", Objects: cityObjects(daylight, sun)}},
	}
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		return nil, err
	}
	applyCityStreetMaterials(scene, night)
	scene.Environment = env
	return bindStreet(scene)
}

// SetDaySky replaces only the visible panorama after the street HDR has been baked into the diffuse and specular lighting. The waterfront horizon stays clear on both sides of the crossing.
func SetDaySky(scene *scenemodel.Built) error {
	daySkyOnce.Do(func() {
		daySkyCube, daySkyErr = render3d.GradientSkyHDRCubemap(
			[3]float32{.025, .18, .43}, [3]float32{.55, .76, .93}, [3]float32{.23, .31, .36}, 32,
		)
	})
	if daySkyErr != nil {
		return daySkyErr
	}
	scene.Environment.SkyCubemap = daySkyCube
	return nil
}

// StreetMotion animates the visible continuation of the same street outside the campus gate.
func StreetMotion(scene *scenemodel.Built) (func(float32, vec), error) {
	d, err := bindStreet(scene)
	if err != nil {
		return nil, err
	}
	return func(t float32, camera vec) { animate(d, t, camera) }, nil
}

func bindStreet(scene *scenemodel.Built) (*district, error) {
	root := scene.Objects["waterfront"]
	city := &district{Built: scene}
	if root != nil {
		root.Walk(func(n *scene3d.Node) bool {
			name := n.Name
			if name == "" {
				return true
			}
			switch name {
			case "wheel":
				if city.wheel == nil {
					city.wheel = n
				}
			case "train":
				if city.train == nil {
					city.train = n
				}
			default:
				if rest, ok := strings.CutPrefix(name, "cab"); ok {
					if idx, err := strconv.Atoi(rest); err == nil && idx >= 0 && idx < len(city.cabins) && city.cabins[idx] == nil {
						city.cabins[idx] = n
					}
				} else if rest, ok := strings.CutPrefix(name, "commuter"); ok && len(rest) == 1 {
					if idx := int(rest[0] - '0'); idx >= 0 && idx < len(city.people) && city.people[idx].body == nil {
						city.people[idx].body = n
					}
				} else if rest, ok := strings.CutPrefix(name, "arm"); ok && len(rest) == 3 && rest[1] == '_' {
					i, j := int(rest[0]-'0'), int(rest[2]-'0')
					if i >= 0 && i < len(city.people) && j >= 0 && j < 2 && city.people[i].arm[j] == nil {
						city.people[i].arm[j] = n
					}
				} else if rest, ok := strings.CutPrefix(name, "thigh"); ok && len(rest) == 3 && rest[1] == '_' {
					i, j := int(rest[0]-'0'), int(rest[2]-'0')
					if i >= 0 && i < len(city.people) && j >= 0 && j < 2 && city.people[i].thigh[j] == nil {
						city.people[i].thigh[j] = n
					}
				} else if rest, ok := strings.CutPrefix(name, "knee"); ok && len(rest) == 3 && rest[1] == '_' {
					i, j := int(rest[0]-'0'), int(rest[2]-'0')
					if i >= 0 && i < len(city.people) && j >= 0 && j < 2 && city.people[i].knee[j] == nil {
						city.people[i].knee[j] = n
					}
				}
			}
			return true
		})
	}
	if city.wheel == nil {
		return nil, fmt.Errorf("waterfront: missing node %q", "wheel")
	}
	if city.train == nil {
		return nil, fmt.Errorf("waterfront: missing node %q", "train")
	}
	for i, n := range city.cabins {
		if n == nil {
			return nil, fmt.Errorf("waterfront: missing node %q", "cab"+strconv.Itoa(i))
		}
	}
	for i := range city.people {
		p := &city.people[i]
		if p.body == nil {
			return nil, fmt.Errorf("waterfront: missing node %q", "commuter"+strconv.Itoa(i))
		}
		for j := range p.arm {
			id := strconv.Itoa(i) + "_" + strconv.Itoa(j)
			if p.arm[j] == nil {
				return nil, fmt.Errorf("waterfront: missing node %q", "arm"+id)
			}
			if p.thigh[j] == nil {
				return nil, fmt.Errorf("waterfront: missing node %q", "thigh"+id)
			}
			if p.knee[j] == nil {
				return nil, fmt.Errorf("waterfront: missing node %q", "knee"+id)
			}
		}
	}
	return city, nil
}

func quatRotX(angle float32) math3d.Quat {
	s, c := math.Sincos(float64(angle) * 0.5)
	return math3d.Quat{X: float32(s), W: float32(c)}
}

func fastMod(x, m float32) float32 {
	q := math.Trunc(float64(x) / float64(m))
	return float32(float64(x) - q*float64(m))
}

var (
	pedRotPos    = math3d.QuatFromEuler(0, math.Pi/2, 0)
	pedRotNeg    = math3d.QuatFromEuler(0, -math.Pi/2, 0)
	kneeRest     = quatRotX(.14)
	thighBiasSin = float32(math.Sin(-0.07 * 0.5))
	thighBiasCos = float32(math.Cos(-0.07 * 0.5))
	cabSinCos    = func() (pts [16][2]float32) {
		const step = 2 * math.Pi / 16
		for i := range pts {
			s, c := math.Sincos(float64(i) * step)
			pts[i] = [2]float32{float32(s), float32(c)}
		}
		return pts
	}()
)

func animate(scene *district, t float32, camera vec) {
	angle := t * .08
	scene.wheel.SetRotation(quatRotX(angle))
	// Compute sin/cos(angle) once and rotate all 16 cabins with angle addition.
	s064, c064 := math.Sincos(float64(angle))
	s0, c0 := float32(s064), float32(c064)
	for i, cab := range scene.cabins {
		sc := cabSinCos[i]
		s := s0*sc[1] + c0*sc[0]
		c := c0*sc[1] - s0*sc[0]
		cab.SetPosition(vec{X: 40, Y: 10.5 + 9*c, Z: 9 * s})
	}
	scene.train.SetPosition(vec{X: -24, Y: 6.10, Z: fastMod(t*6+44, 88) - 44})
	const minVisDistSq = 1.65 * 1.65
	for i, p := range scene.people {
		side := float32(i%2*2 - 1)
		speed := 1.21 + .063*float32(i)
		dist := t*speed + float32(i)*11 + 13
		phase := dist * 4.36
		sp64, cp64 := math.Sincos(float64(phase))
		sp, cp := float32(sp64), float32(cp64)
		pos := vec{X: side * (fastMod(dist, 46) - 23), Y: .032 * abs(sp), Z: side * (5.19 + float32(i/2)*.76)}
		p.body.SetPosition(pos)
		bodyRot := pedRotPos
		if side < 0 {
			bodyRot = pedRotNeg
		}
		if p.body.Local.Rot != bodyRot {
			p.body.SetRotation(bodyRot)
		}
		if vis := pos.Sub(camera).LenSq() > minVisDistSq; p.body.Visible != vis {
			p.body.SetVisible(vis)
		}
		// Arm rotations are opposite conjugates; thigh rotations share one Sincos via angle addition around -.07;
		// at least one knee is always at kneeRest.
		armPos := quatRotX(.31 * sp)
		p.arm[0].SetRotation(math3d.Quat{X: -armPos.X, W: armPos.W})
		p.arm[1].SetRotation(armPos)
		ts64, tc64 := math.Sincos(float64(.39*sp) * 0.5)
		ts, tc := float32(ts64), float32(tc64)
		p.thigh[0].SetRotation(math3d.Quat{X: ts*thighBiasCos + tc*thighBiasSin, W: tc*thighBiasCos - ts*thighBiasSin})
		p.thigh[1].SetRotation(math3d.Quat{X: -ts*thighBiasCos + tc*thighBiasSin, W: tc*thighBiasCos + ts*thighBiasSin})
		k0 := kneeRest
		k1 := kneeRest
		if cp < 0 {
			k0 = quatRotX(.14 - .72*cp)
		} else if cp > 0 {
			k1 = quatRotX(.14 + .72*cp)
		}
		if p.knee[0].Local.Rot != k0 {
			p.knee[0].SetRotation(k0)
		}
		if p.knee[1].Local.Rot != k1 {
			p.knee[1].SetRotation(k1)
		}
	}
}

package city

import (
	"embed"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"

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

func build(night bool) (*district, error) {
	const path = StreetModel
	assets := scenemodel.NewAssets(cityFiles)
	sun := float32(3.5)
	sky, haze, daylight := DaySky, "#c1d1de", "#fff1db"
	envDoc := &sceneformat.EnvironmentDoc{}
	if night {
		model, err := assets.Model(path)
		if err != nil {
			return nil, err
		}
		sun = .37
		envDoc.AmbientColor = "#c7d4e6"
		envDoc.AmbientIntensity = sceneformat.Float32(.073)
		envDoc.IBLIntensity = sceneformat.Float32(.31)
		sky, haze, daylight = "models/shanghai_bund_1k.hdr", "#18263a", "#a8c4ff"
		for i := range model.Materials {
			mat := &model.Materials[i]
			switch mat.Name {
			case "lit":
				mat.EmissiveFactor = vec{X: 1, Y: .64, Z: .32}
			case "lamp":
				mat.EmissiveFactor = vec{X: 3, Y: 2, Z: 1}
			}
		}
	} else if err := PrepareDayStreet(assets, envDoc); err != nil {
		return nil, err
	}
	objects := []sceneformat.ObjectDoc{
		{ID: "waterfront", Model: path},
		{ID: "sun", RotX: -.69, RotY: 1.18, Light: &sceneformat.LightDoc{Kind: "directional", Color: daylight, Intensity: &sun, Shadows: true, Shadow: sceneformat.ShadowSettings{MaxDistance: 34, Softness: 1.3}}},
	}
	tint := [count]string{"#fff1d8", "#ffdcaf", "#c7edff", "#ffe0b6", "#ffc98a", "#c2dfff"}
	for v := range count {
		pos := v.local(0, 3.29, -3.45)
		objects = append(objects, sceneformat.ObjectDoc{ID: "pendant" + strconv.Itoa(int(v)), X: pos.X, Y: pos.Y, PosZ: pos.Z, Light: &sceneformat.LightDoc{Kind: "point", Color: tint[v], Intensity: sceneformat.Float32(19), Range: 6.5}})
	}
	envDoc.Sky = &sceneformat.SkyDoc{Kind: "hdr", HDR: sky, RadianceSize: 128}
	envDoc.Fog = &sceneformat.FogDoc{Mode: "linear", Start: 25, End: 93, Color: haze}
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion,
		Layers:      []sceneformat.LayerDoc{{Name: "city", Objects: objects}},
		Environment: envDoc,
	}
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		return nil, err
	}
	env := &scene.Environment
	if !night {
		if err := SetDaySky(scene); err != nil {
			return nil, err
		}
	}
	env.ToneMap.Operator = render3d.ToneMapNeutral
	ao := render3d.DefaultSSAOConfig()
	ao.Radius, ao.Intensity, ao.SampleCount = .44, 1.7, 12
	if !night {
		ao.Intensity = 1.05
	}
	env.SSAO, env.HasSSAO = ao, true

	return bindStreet(scene)
}

// SetDaySky replaces only the visible panorama after the street HDR has been baked into the diffuse and specular lighting. The waterfront horizon stays clear on both sides of the crossing.
func SetDaySky(scene *scenemodel.Built) error {
	sky, err := render3d.GradientSkyHDRCubemap(
		[3]float32{.025, .18, .43}, [3]float32{.55, .76, .93}, [3]float32{.23, .31, .36}, 32,
	)
	if err != nil {
		return err
	}
	scene.Environment.SkyCubemap = sky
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
	var missing string
	bind := func(name string) *scene3d.Node {
		node := root.FindByName(name)
		if node == nil {
			missing = name
		}
		return node
	}
	city := &district{Built: scene, wheel: bind("wheel"), train: bind("train")}
	for i := range city.cabins {
		city.cabins[i] = bind("cab" + strconv.Itoa(i))
	}
	for i := range city.people {
		person := &city.people[i]
		person.body = bind("commuter" + strconv.Itoa(i))
		for j := range person.arm {
			id := fmt.Sprintf("%d_%d", i, j)
			person.arm[j], person.thigh[j], person.knee[j] = bind("arm"+id), bind("thigh"+id), bind("knee"+id)
		}
	}
	if missing != "" {
		return nil, fmt.Errorf("waterfront: missing node %q", missing)
	}
	return city, nil
}

func animate(scene *district, t float32, camera vec) {
	angle := t * .08
	scene.wheel.SetRotation(math3d.QuatFromEuler(angle, 0, 0))
	for i, cab := range scene.cabins {
		a := angle + float32(i)*2*math.Pi/float32(len(scene.cabins))
		cab.SetPosition(vec{X: 40, Y: 10.5 + 9*cos(a), Z: 9 * sin(a)})
	}
	scene.train.SetPosition(vec{X: -24, Y: 6.10, Z: float32(math.Mod(float64(t*6+44), 88)) - 44})
	for i, p := range scene.people {
		side := float32(i%2*2 - 1)
		speed := 1.21 + .063*float32(i)
		dist := t*speed + float32(i)*11 + 13
		phase := dist * 4.36
		pos := vec{X: side * (float32(math.Mod(float64(dist), 46)) - 23), Y: .032 * abs(sin(phase)), Z: side * (5.19 + float32(i/2)*.76)}
		p.body.SetPosition(pos)
		p.body.SetRotation(math3d.QuatFromEuler(0, side*math.Pi/2, 0))
		p.body.SetVisible(pos.Sub(camera).Len() > 1.65)
		for j := range p.arm {
			swing := float32(2*j - 1)
			p.arm[j].SetRotation(math3d.QuatFromEuler(.31*swing*sin(phase), 0, 0))
			p.thigh[j].SetRotation(math3d.QuatFromEuler(-.39*swing*sin(phase)-.07, 0, 0))
			p.knee[j].SetRotation(math3d.QuatFromEuler(.14+.72*max(0, swing*cos(phase)), 0, 0))
		}
	}
}

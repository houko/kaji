package modelview

import (
	"io/fs"
	"math"
	"path"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	studioassets "github.com/yldm-ai/kaji-assets/runtime/studio"
)

func TestStudioModels(t *testing.T) {
	paths, err := fs.Glob(studioassets.Files, "models/*.glb")
	if err != nil || len(paths) == 0 {
		t.Fatalf("studio models: %v (%d found)", err, len(paths))
	}
	for _, name := range paths {
		t.Run(path.Base(name), func(t *testing.T) {
			data, err := studioassets.Files.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decode(data); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInvalidModel(t *testing.T) {
	for _, data := range []string{"", "not a valid glb", "glTF\x02\x00\x00\x00\x10\x00\x00\x00"} {
		if _, err := decode([]byte(data)); err == nil {
			t.Fatal("invalid model accepted")
		}
	}
}

func TestOrbit(t *testing.T) {
	m := &model{center: math3d.Vec3{X: 3, Y: -2, Z: 8}, radius: 2}
	o := home()
	for _, aspect := range []float32{.4, 1, 2} {
		camera := o.camera(m, aspect)
		toCenter := m.center.Sub(camera.Pos)
		distance := toCenter.Len()
		if math.Abs(float64(camera.Forward().Dot(toCenter)/distance-1)) > .0001 {
			t.Fatal("camera missed the model center")
		}
		p := camera.Projection
		half := math.Atan(math.Tan(float64(p.FOVY)/2) * min(1, float64(aspect)))
		if float64(distance)*math.Sin(half) < float64(m.radius) || distance-m.radius <= p.Near || distance+m.radius >= p.Far {
			t.Fatalf("model clipped at aspect %v", aspect)
		}
	}
	initial := o.camera(m, 1).Pos
	o.drag(100, 2000)
	if o.camera(m, 1).Pos == initial || o.pitch >= math.Pi/2 {
		t.Fatal("orbit did not turn or passed the pole")
	}
	o.scale(1000)
	if o.zoom != 8 {
		t.Fatalf("maximum zoom: %v", o.zoom)
	}
	o.scale(.0001)
	if o.zoom != .2 {
		t.Fatalf("minimum zoom: %v", o.zoom)
	}
}

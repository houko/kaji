// Package modelview provides a read-only, orbitable GLB preview.
package modelview

import (
	"errors"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// Only the selected file is available. Never resolve URIs against the local filesystem.
type glb []byte

func (data glb) Model(string) (*gltf.Document, error) {
	return gltf.Load(data, nil)
}

type model struct {
	scene  *scenemodel.Built
	center math3d.Vec3
	radius float32
}

func decode(data []byte) (*model, error) {
	if len(data) < 12 || string(data[:4]) != "glTF" {
		return nil, errors.New("invalid GLB header")
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Preview",
		Layers:  []sceneformat.LayerDoc{{Name: "Preview", Objects: []sceneformat.ObjectDoc{{ID: "model", Model: "preview.glb"}}}},
	}
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), glb(data))
	if err != nil {
		return nil, err
	}
	bounds, ok := scene.WorldBounds()
	center, radius := bounds.Center(), bounds.Size().Len()*.5
	if !ok || !(radius > 0) || math.IsInf(float64(radius), 0) || !center.IsFinite() {
		return nil, errors.New("model has no finite bounds")
	}
	return &model{scene: scene, center: center, radius: radius}, nil
}

type orbit struct {
	yaw, pitch, zoom float32
}

func home() orbit { return orbit{yaw: .38, pitch: .19, zoom: 1} }

func (o *orbit) drag(dx, dy float32) {
	o.yaw -= dx * .009
	o.pitch = max(-1.54, min(1.54, o.pitch+dy*.009))
}

func (o *orbit) scale(factor float32) {
	o.zoom = max(.2, min(8, o.zoom*factor))
}

const (
	orbitFOV        = 0.7
	orbitTanHalfFOV = 0.36502849483042455 // math.Tan(0.35)
	orbitSinHalfFOV = 0.34289780745545134 // math.Sin(0.35)
)

func (o orbit) camera(m *model, aspect float32) *scene3d.Camera {
	// Fit the bounding sphere to the narrower field of view, including in a tall split pane.
	// Using sin(atan(x)) = x / sqrt(1 + x*x) avoids Tan/Atan/Sin calls on every drag frame.
	sinHalf := orbitSinHalfFOV
	if aspect < 1 {
		x := orbitTanHalfFOV * float64(aspect)
		sinHalf = x / math.Sqrt(1+x*x)
	}
	distance := 1.06 * m.radius / float32(sinHalf) / o.zoom
	sy, cy := math.Sincos(float64(o.yaw))
	sp, cp := math.Sincos(float64(o.pitch))
	offset := math3d.Vec3{X: float32(cp * sy), Y: float32(sp), Z: float32(cp * cy)}
	eye := m.center.Add(offset.Scale(distance))
	cam := scene3d.NewPerspectiveCamera(eye, orbitFOV, aspect, max(m.radius*.001, distance-1.2*m.radius), distance+2*m.radius)
	cam.LookAt(m.center, math3d.Vec3{Y: 1})
	return cam
}

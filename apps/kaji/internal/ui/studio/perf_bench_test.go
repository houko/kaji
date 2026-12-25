package studio

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPrepareOffice1F(b *testing.B) {
	crews := fullCrews()
	f := Floor{Office: true, Room: "product", Names: crews[0].Names, Crews: &crews}
	cap := staffCapacity{}.grow(f)
	plan := building(0, false)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		scene, err := prepareLevel(true, cap, plan, protocol.StudioKindGame)
		if err != nil {
			b.Fatal(err)
		}
		_ = scene
	}
}

func BenchmarkSurfaceMaps(b *testing.B) {
	kinds := []string{"satin", "woven", "parquet", "oak", "stone"}
	b.ReportAllocs()
	for b.Loop() {
		for _, k := range kinds {
			_ = surfaceMap(k)
		}
	}
}

func BenchmarkCrewModels(b *testing.B) {
	crews := fullCrews()
	for i := range crews {
		crews[i].Employees = crews[i].Keys
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, c := range crews {
			_ = crewModels(c)
		}
	}
}

func BenchmarkAllocateStaff(b *testing.B) {
	crews := fullCrews()
	for i := range crews {
		crews[i].Employees = crews[i].Keys
		crews[i].Phase = "building"
	}
	r, _ := layoutRoom("engineering")
	player := r.at(r.Inside)
	b.ReportAllocs()
	for b.Loop() {
		_ = layout.allocateStaff(crews[:], "engineering", [4]bool{true, true, true, true}, player, staffLimit)
	}
}

func BenchmarkOfficeChart(b *testing.B) {
	crews := fullCrews()
	f := Floor{Office: true, Room: "product", Names: crews[0].Names, Crews: &crews}
	w := officeWorld(f.Room)
	w.step(1.0/60, f, func(int) {})
	d := core.NewDrawing(nil)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.Reset()
		w.chart(d, 1280, 800, f)
	}
}

func BenchmarkPickObject(b *testing.B) {
	crews := fullCrews()
	f := Floor{Office: true, Room: "product", Names: crews[0].Names, Crews: &crews}
	w := officeWorld(f.Room)
	built, err := prepareLevel(true, staffCapacity{}.grow(f), building(0, false), "")
	if err != nil {
		b.Fatal(err)
	}
	w.built = built
	w.pose(f)
	w.sceneMode(f)
	cam := w.camera(1.6)
	ray := cam.ScreenRay(640, 400, 1280, 800)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _, _, _ = w.pickObject(ray, f)
	}
}

package studio

import (
	"fmt"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/city"
	"io/fs"
	"math"
)

// The north end of the square meets the western end of the shopping street. Turn its +X axis toward campus north (-Z).
const streetDepth = 27.6

type streetFiles struct{ fs.FS }

func (s streetFiles) Open(name string) (fs.File, error) {
	if name == city.StreetModel {
		return city.StreetFiles().Open(name)
	}
	return s.FS.Open(name)
}

func campusStreet(doc *sceneformat.SceneDoc, files fs.FS) fs.FS {
	for i := range doc.Layers {
		for j := range doc.Layers[i].Objects {
			o := &doc.Layers[i].Objects[j]
			if o.ID == "horizon" || o.ID == "bay" || o.ID == "garden" || campusIndex(o.ID) >= 0 {
				// Preserve the scene anchors used by the pose and visibility passes, without loading the island meshes.
				o.Model = ""
			}
		}
	}
	doc.Environment.Sky = &sceneformat.SkyDoc{Kind: "gradient", Zenith: "#639bc6", Horizon: "#dee6eb", Ground: "#a7b5bb"}
	doc.Environment.IBLIntensity = sceneformat.Float32(.55)
	doc.Environment.Fog = &sceneformat.FogDoc{Mode: "linear", Start: 40, End: 137, Color: "#aec8d9"}
	doc.Layers = append(doc.Layers, sceneformat.LayerDoc{Name: "street", Objects: []sceneformat.ObjectDoc{
		{ID: "waterfront", Model: city.StreetModel, PosZ: -streetDepth, RotY: math.Pi / 2},
	}})
	return streetFiles{files}
}

// Instance the street's static meshes, sharing their imported materials, textures and geometry. Each frontage moves with its own district.
func streetFronts(scene *scenemodel.Built, parent *scene3d.Node, id string, index int) error {
	root := scene.Objects["waterfront"]
	if id == "plaza" {
		for i := range 5 {
			n := root.FindByName(fmt.Sprintf("block_2_%d", i))
			if n == nil {
				return fmt.Errorf("missing west block %d", i)
			}
			n.SetVisible(false)
		}
		// The two end towers of the quay would otherwise obstruct the east-west footpath.
		for _, name := range []string{"block_0_0", "block_1_4"} {
			tower := root.FindByName(name)
			if tower == nil {
				return fmt.Errorf("missing street tower %s", name)
			}
			tower.SetVisible(false)
		}
		bridge := root.FindByName("viaduct")
		if bridge == nil {
			return fmt.Errorf("missing street viaduct")
		}
		bridge.SetPosition(vec{Z: 4})
	}
	place := func(model string, x, z, yaw, scale, height float32) error {
		for _, src := range scene.Drawables {
			if src.Object != "waterfront" || src.Node.Name != model+"_mesh" {
				continue
			}
			n := scene3d.NewNode(model)
			n.SetPosition(vec{X: x, Z: z - district.origin.Z})
			n.SetRotation(math3d.QuatFromEuler(0, yaw, 0))
			n.SetScale(vec{X: scale, Y: height, Z: scale})
			n.SetLocalBounds(src.Node.LocalBounds)
			if err := parent.AddChild(n); err != nil {
				return err
			}
			copy := *src
			copy.Object, copy.Node = id, n
			scene.Drawables = append(scene.Drawables, &copy)
			return nil
		}
		return fmt.Errorf("missing street mesh %s", model)
	}
	for i, s := range []float32{-1, 1} {
		if err := place("zelkova", s*5.8, -1.82, s*float32(index), 1.07, 1.1); err != nil {
			return err
		}
		if err := place("zelkova", s*7.35, 9.44, s*.9, .91, .98); err != nil {
			return err
		}
		tower := fmt.Sprintf("block_0_%d", (index*2+i)%5)
		if err := place(tower, s*5.1, 20, math.Pi, .94, 1.1); err != nil {
			return err
		}
		if id != "plaza" {
			if err := place(tower, s*5.06, -28, 0, .95, 1.4); err != nil {
				return err
			}
		}
	}
	if index == 0 || index == len(promenade)-1 {
		side := float32(1)
		if index == 0 {
			side = -1
		}
		for k := range 4 {
			if err := place(fmt.Sprintf("block_0_%d", k), 21*side, float32(k-1)*11, -side*math.Pi/2, 1.02, .8); err != nil {
				return err
			}
		}
	}
	if id != "plaza" {
		// The central block stays clear for the avenue. Side streets terminate at shop windows.
		if err := place(fmt.Sprintf("venue_%d", index%6), 0, -13.8, 0, 1.44, 1); err != nil {
			return err
		}
	}
	return nil
}

func (b *fittings) concourse(accent, index int) {
	const (
		steel = 0x334046
		brass = 0xb78c51
		curb  = 0xbfc0bd
	)
	// A continuous ground slab carries both sidewalks, the service road and the building foundations.
	b.box(0x737b7c, 0, -.62, 0, campusPitch, 1, 170)
	for row := range 8 {
		for col := range 16 {
			tint := []int{0xb6b6b0, 0xadafac, 0xbabbb6, 0xb8b9b6, 0xb3b3b2}[(row*7+col*3+index+row*col)%5]
			b.box(tint, (float32(col)-7.5)*1.25, -.051, .55+float32(row)*1.1, 1.243, .106, 1.094)
		}
	}
	b.compassRose(accent)
	plaza := promenade[index] == "plaza"
	if !plaza {
		b.box(0x414649, 0, -.103, -8.4, 20, .096, 7.6)
		b.box(curb, 0, -.054, -13.41, 20, .1, 2.61)
		for i := range 5 {
			b.box(0xeee6d1, float32(i*4)-8, -.052, -8.4, 2.22, .008, .09)
		}
		for i := range 11 {
			b.box(0xeee9df, 0, -.05, -11.7+float32(i)*.66, 2.7, .012, .32)
		}
	} else {
		for i := range 9 {
			b.box(0xeee9df, 0, -.07, -5.32-float32(i)*.63, 4.5, .022, .31)
		}
	}
	for _, s := range []float32{-1, 1} {
		// A dark stone strip and brass joints mark the east-west pedestrian route.
		b.box(accent, s*6.22, .004, 2.45, 7.56, .005, .28)
		b.box(brass, s*6.22, .007, 2.45, 7.56, .004, .026)
		for _, z := range []float32{.22, 5.83} {
			b.box(steel, s*5, .006, z, 10, .006, .037)
		}
		width := float32(10)
		if plaza {
			width = 7.48
		}
		b.box(curb, s*(10-width/2), -.047, -2.31, width, .109, 4.61)
		b.box(curb, s*(10-width/2), -.035, -4.59, width, .18, .19)
		// Recessed planting beds and timber seating stay outside pedestrian traffic.
		for _, plant := range []vec{{X: s * 5.8, Z: -1.82}, {X: s * 7.35, Z: 9.44}} {
			x, z := plant.X, plant.Z
			b.box(0x777a78, x, .18, z, 4.4, .39, 1.68)
			b.box(0x504b40, x, .39, z, 4.18, .06, 1.46)
			for i := range 26 {
				c := []int{0x446032, 0x718b42, 0x536d31, 0x687e41}[i%4]
				b.place(&b.leaf, c, x+float32(i%13-6)*.307, .49, z+float32(i/13)*.56-.28, .57, .35+float32(i%3)*.086, .62, 0, 0, 0)
			}
			for i := range 4 {
				b.box(0x996743, x, .45, z+.88+float32(i)*.094, 4.55, .078, .081)
			}
			for _, dx := range []float32{-1.8, 1.8} {
				b.box(steel, x+dx, .22, z+1, .09, .43, .42)
			}
		}
		x := s * 8.85
		b.cylinder(steel, x, 2.31, -2.77, .096, 4.62)
		b.cylinder(steel, x, .32, -2.77, .19, .64)
		b.box(steel, x, 4.57, -2.35, .25, .091, 1.32)
		b.box(0xffe2b1, x, 4.51, -2, .19, .041, .55)
		// Glazed office frontage with a sheltered entrance on the south side of the square.
		b.box(0x203841, 5.84*s, 2.4, 13, 8.32, 4.8, 1.2)
		for i := range 6 {
			x := (2.36 + float32(i)*1.39) * s
			b.box([]int{0x547381, 0x405f68, 0x486171, 0x30454f}[(i+index)%4], x, 2.38, 12.35, 1.325, 4.6, .08)
			b.box(steel, x, .37, 12.27, 1.38, .66, .22)
			b.box(steel, x, 3.52, 12.29, 1.38, .095, .17)
			b.box(0xaab2b0, x+.67*s, 2.42, 12.2, .09, 4.72, .31)
			if i%3 == 1 {
				for j := range 9 {
					b.box(0x967254, x+(float32(j)-4)*.143, 2.49, 12.09, .076, 4.36, .22)
				}
			}
		}
		b.box(steel, 5*s, 4.9, 13, 10, .28, 4)
		b.box(0xa8a396, 5*s, 5.15, 13, 10, .25, 4.12)
		b.box(steel, s*1.72, 1.98, 11.83, .16, 4, .97)
		b.box(0xbebbb1, s*1.93, 1.86, 11.87, .23, 3.73, 1.32)
		if plaza {
			b.box(0x29424d, s*.82, 1.6, 12.41, 1.6, 3.19, .11)
			b.box(0xb6b9ae, s*.027, 1.59, 12.28, .052, 3.15, .12)
			b.cylinder(brass, s*.18, 1.31, 12.13, .046, .92)
			for _, y := range []float32{.86, 1.01, 2.98} {
				b.box(0x849895, s*.82, y, 12.32, 1.63, .046, .08)
			}
			b.box(0x2c3132, s*2.32, .52, 10.91, .28, 1.04, .29)
			b.box(0xffe3b3, s*2.32, 1.01, 10.91, .29, .063, .3)
		}
		if (index == 0 && s < 0) || (index == len(promenade)-1 && s > 0) {
			for i := range 11 {
				b.cylinder(steel, s*9.86, .43, float32(i)*.8, .14, .86)
			}
			b.box(steel, s*9.86, .83, 4, .08, .09, 8.13)
		}
	}
	b.box(0x989b98, 0, -.052, 12, 20, .104, 6.42)
	b.box(steel, 0, 3.75, 11.2, 5.05, .18, 3.23)
	b.box(0x664635, 0, 4.26, 11.96, 5.06, 1.04, .8)
	for i := range 19 {
		b.box(0x956f4f, (float32(i)-9)*.263, 3.65, 11.02, .15, .07, 2.56)
	}
	if plaza {
		// Metal KAJI lettering above the entrance. Positive X points left from the street.
		letter := func(x, y, w, h, angle float32) {
			b.place(&b.cube, 0xffeaca, x, 4.38+y, 11.5, w, h, .08, 0, 0, angle)
		}
		letter(.86, 0, .075, .54, 0)
		letter(.695, .118, .078, .393, -.83)
		letter(.695, -.118, .078, .393, .83)
		letter(.392, 0, .072, .56, -.31)
		letter(.214, 0, .072, .56, .31)
		letter(.303, -.08, .24, .068, 0)
		letter(-.38, .032, .074, .478, 0)
		letter(-.25, -.235, .255, .07, 0)
		letter(-.118, -.175, .073, .18, 0)
		letter(-.74, 0, .08, .54, 0)
	}
	b.box(0xffe8c3, 0, 3.63, 9.76, 4.65, .05, .066)
	b.box(0x182d33, 0, 1.87, 12.65, 3.48, 3.74, .12)
}

// ConnectPlaza is the inverse of the campus street transform. Looking back from the commercial street shows the same gateway, pavement and headquarters.
func ConnectPlaza(scene *scenemodel.Built) error {
	b, err := newFittings("")
	if err != nil {
		return err
	}
	for offset := -1; offset <= 1; offset++ {
		i := campusIndex("plaza") + offset
		id := promenade[i]
		n := scene3d.NewNode(id)
		n.SetRotation(math3d.QuatFromEuler(0, -math.Pi/2, 0))
		n.SetPosition(vec{X: -streetDepth - district.origin.Z, Z: float32(offset) * campusPitch})
		if err := scene.Objects["waterfront"].AddChild(n); err != nil {
			return err
		}
		if err := b.fitSquare(scene, n, id, i); err != nil {
			return err
		}
	}
	return nil
}

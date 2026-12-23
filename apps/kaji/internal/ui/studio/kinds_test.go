package studio

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCompanyLook(t *testing.T) {
	for kind, want := range map[string]string{"": protocol.StudioKindGame, "mystery": protocol.StudioKindGame, protocol.StudioKindGame: protocol.StudioKindGame, protocol.StudioKindSoftware: protocol.StudioKindSoftware, protocol.StudioKindAgency: protocol.StudioKindAgency, protocol.StudioKindContent: protocol.StudioKindContent} {
		if got := companyLook(kind); got != want {
			t.Errorf("companyLook(%q) = %q, want %q", kind, got, want)
		}
	}
	for _, kind := range protocol.StudioKinds {
		if _, ok := kindProps[kind]; ok == (kind == protocol.StudioKindGame) {
			t.Errorf("%s: props %v", kind, ok)
		}
	}
}

func rgba(img image.Image) *image.RGBA {
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
	return out
}

// companySlots are the screen programs and status panels the office textures, by slot.
var companySlots = []string{"play", "lineup", "design", "gallery", "launch", "meeting", "marketing", "device", "wall3", "wall4", "wall5", "lobby", "print-ken", "engineering", "audio", "wall0", "wall1", "wall2", "data", "milestones", "product", "support"}

// Another company type draws its own programs and status panels into the game studio's slots at the same size, and shares only the mixing desk.
func TestCompanyScreens(t *testing.T) {
	for _, company := range protocol.StudioKinds[1:] {
		for _, slot := range companySlots {
			game, got := workstationDisplay("", slot, nil), workstationDisplay(company, slot, nil)
			if got.Name != game.Name || got.Image.Bounds() != game.Image.Bounds() {
				t.Errorf("%s %s: %s %v, want %s %v", company, slot, got.Name, got.Image.Bounds(), game.Name, game.Image.Bounds())
				continue
			}
			shared := slot == "audio"
			if same := bytes.Equal(rgba(got.Image).Pix, rgba(game.Image).Pix); same != shared {
				t.Errorf("%s %s: same as the game studio's %v, want %v", company, slot, same, shared)
			}
		}
	}
}

// gameArt stands in for the room models' character and key art with flat magenta, so a screen that paints any of it changes.
func gameArt() map[string]image.Image {
	art := map[string]image.Image{}
	for _, id := range []string{"harbor", "guide-ken", "guide-luna", "guide-mira", "party-ken", "party-luna", "party-mira", "party-pilot", "party-scout", "party-maker"} {
		img := image.NewRGBA(image.Rect(0, 0, 96, 64))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{R: 255, B: 255, A: 255}), image.Point{}, draw.Src)
		art[id] = img
	}
	return art
}

// No screen or status panel of another company type paints the game studio's character or key art, while the game studio's do.
func TestCompanyScreensSkipGameArt(t *testing.T) {
	art := gameArt()
	for _, company := range protocol.StudioKinds {
		painted := false
		for _, slot := range companySlots {
			bare, dressed := workstationDisplay(company, slot, nil), workstationDisplay(company, slot, art)
			same := bytes.Equal(rgba(bare.Image).Pix, rgba(dressed.Image).Pix)
			if company != protocol.StudioKindGame && !same {
				t.Errorf("%s %s paints the game studio's art", company, slot)
			}
			painted = painted || !same
		}
		if company == protocol.StudioKindGame && !painted {
			t.Error("the game studio's screens lost their art")
		}
	}
}

// characterArtTextures lists the texture names on the room models' character art frames.
func characterArtTextures(scene *scenemodel.Built) []string {
	var names []string
	for _, d := range scene.Drawables {
		if !strings.HasPrefix(d.Object, "room_") || !characterArt(d.Node.Name) {
			continue
		}
		for _, p := range d.Parts {
			if tex := p.Material.BaseColorTexture; tex != nil {
				names = append(names, tex.Name)
			}
		}
	}
	return names
}

// The game studio keeps its character art, statues and arcade; every other company type gets its own posters, lobby props and lounge prop on every storey.
func TestCompanyOffice(t *testing.T) {
	for _, company := range protocol.StudioKinds {
		game := company == protocol.StudioKindGame
		for _, level := range []int{0, 1} {
			scene, err := prepareLevel(true, staffCapacity{}, building(level, level > 0), company)
			if err != nil {
				t.Fatal(err)
			}
			art := characterArtTextures(scene)
			if len(art) == 0 {
				t.Fatalf("%s %dF: no character art frames", company, level+1)
			}
			for _, name := range art {
				if strings.HasPrefix(name, "poster-") == game || !game && !strings.HasPrefix(name, "poster-"+company+"-") {
					t.Errorf("%s %dF: art frame textured %q", company, level+1, name)
				}
			}
			lounge := scene.Objects["prop_lounge_4"]
			if lounge == nil {
				t.Fatalf("%s %dF: no lounge prop", company, level+1)
			}
			want := "arcade"
			if !game {
				want = kindProps[company].lounge
			}
			if lounge.FindByName(want) == nil || !game && lounge.FindByName("arcade") != nil {
				t.Errorf("%s %dF: lounge prop is not the %s", company, level+1, want)
			}
			if company == protocol.StudioKindSoftware {
				screen := false
				for _, d := range scene.Drawables {
					if d.Object == "prop_lounge_4" && d.Node.Name == "screen" && d.Parts[0].Material.BaseColorTexture != nil && d.Parts[0].Material.BaseColorTexture.Name == "studio-play" {
						screen = true
					}
				}
				if !screen {
					t.Errorf("%dF: the lounge kiosk does not play the demo", level+1)
				}
			}
			for _, name := range []string{"ken", "luna", "award", "kiosk", "easel", "camera"} {
				exhibit := scene.Objects["prop_lobby_"+name]
				shown := level > 0 && (name == atriumExhibits(company)[0] || name == atriumExhibits(company)[1])
				if (exhibit != nil) != shown {
					t.Errorf("%s %dF: lobby exhibit %s present %v, want %v", company, level+1, name, exhibit != nil, shown)
				}
			}
		}
	}
}

// Another company type's lobby props stand on the pedestals, stay visible and open a closer look like the statues.
func TestCompanyAtriumExhibits(t *testing.T) {
	for _, company := range protocol.StudioKinds[1:] {
		doc, _ := officeSceneFixture(t)
		installAtriumExhibits(doc, company)
		scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
		if err != nil {
			t.Fatal(err)
		}
		if err := fitStorey(scene, &research, company); err != nil {
			t.Fatal(err)
		}
		w := officeWorld("lobby")
		w.upper, w.built = true, scene
		f := Floor{Room: "lobby", Office: true, Upper: true, FirstPerson: true, Kind: company}
		w.step(.016, f, func(int) {})
		w.pose(f)
		w.sceneMode(f)
		r, _ := w.officeRoom()
		for i, name := range atriumExhibits(company) {
			n := scene.Objects["prop_lobby_"+name]
			if n == nil || !n.EffectiveVisible() {
				t.Fatalf("%s: %s missing", company, name)
			}
			side := float32(2*i - 1)
			if p := n.Local.Pos; absf(p.X-2.58*side) > .01 || absf(p.Y-.55) > .01 || absf(p.Z-.52) > .01 {
				t.Errorf("%s: %s off its pedestal at %v", company, name, p)
			}
			if top := n.WorldBounds().Max.Y; top > 1.2+.55+.01 {
				t.Errorf("%s: %s reaches %.2f", company, name, top)
			}
			eye := r.world(vec{Y: 1.6, Z: 1.55})
			// Aim at a solid part of each prop, in model metres: the award's column, the kiosk's screen, the easel's board and the camera body.
			_, scale := exhibitModel(name)
			solid := map[string]float32{"award": .4, "kiosk": 1.18, "easel": 1.1, "camera": .98}[name]
			aim := r.world(n.Local.Pos).Add(vec{Y: solid * scale})
			ray := math3d.Ray{Origin: eye, Dir: aim.Sub(eye).Norm()}
			if kind, _, _, _ := w.pickObject(ray, f); kind != "plinth" {
				t.Errorf("%s: %s picks as %q", company, name, kind)
			}
			center := r.world(n.Local.Pos).Add(vec{Y: .5})
			w.objectView = nil
			if !w.useObject(ray, f) || w.objectView == nil || w.objectView.center.Sub(center).Len() > .1 {
				t.Errorf("%s: cannot inspect %s", company, name)
			}
		}
	}
}

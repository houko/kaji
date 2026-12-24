//go:build !js && !ios && !android

package pet

import (
	"bytes"
	"testing"

	"golang.org/x/image/webp"
)

// Every character has a pack with a clip for every mood. Its sheets have as many frames as the clip plays, clear at the edges so that no neighbour shows through, and all of them together stay small.
func TestPacks(t *testing.T) {
	total := 0
	for _, who := range Characters {
		p := packs()[who]
		if p == nil {
			t.Fatalf("%s has no pack", who)
		}
		if p.Width != width || p.Height != height {
			t.Fatalf("%s is %v by %v, want %v by %v", who, p.Width, p.Height, width, height)
		}
		for _, name := range clips {
			clip := p.Policy.Find(name)
			if clip.ID != name {
				t.Fatalf("%s has no clip for %s", who, name)
			}
			data, err := art.ReadFile("art/" + who + "/sheets/" + clip.File)
			if err != nil {
				t.Fatal(err)
			}
			total += len(data)
			img, err := webp.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s %s: %v", who, name, err)
			}
			size := img.Bounds().Size()
			if w, h := clip.Frames*int(width)*2, int(height)*2; size.X != w || size.Y != h {
				t.Fatalf("%s %s is %v, want %d by %d", who, name, size, w, h)
			}
			for f := range clip.Frames {
				for y := range size.Y {
					for _, x := range [...]int{f * int(width) * 2, (f+1)*int(width)*2 - 1} {
						if _, _, _, a := img.At(x, y).RGBA(); a > 0x0fff {
							t.Fatalf("%s %s: frame %d is painted up to its side at %d,%d", who, name, f, x, y)
						}
					}
				}
				if _, _, _, a := img.At((2*f+1)*int(width), int(height)*5/4).RGBA(); a < 0xf000 {
					t.Errorf("%s %s: nobody stands in frame %d", who, name, f)
				}
			}
		}
	}
	if total > 5<<20 {
		t.Errorf("the sheets take %d bytes", total)
	}
}

func TestUnknownCharacter(t *testing.T) {
	if Character("../x") != "mira" || Character("ken") != "ken" {
		t.Error("a saved character with no art is not replaced")
	}
}

package main

import (
	"fmt"
	"github.com/nsgo-dev/nsgo-stage/motion"
	"github.com/nsgo-dev/nsgo-stage/stage3d"
	"os"
	"path/filepath"
	"testing"
)

func TestTimeline(t *testing.T) {
	c := turntable(nil)
	s := score()
	if c.Frames != 120 || c.FPS != 30 || s.Duration.Seconds() != 4 || c.Width != 1280 || c.Height != 720 {
		t.Fatal("unexpected export preset")
	}
}

func TestAngles(t *testing.T) {
	path := os.Getenv("KAJI_STAGE_TEST_GLB")
	if path == "" {
		t.Skip("set KAJI_STAGE_TEST_GLB to render a local model")
	}
	dir := os.Getenv("KAJI_STAGE_FRAMES")
	if dir == "" {
		dir = t.TempDir()
	}
	sc, err := stage3d.OpenContext(t.Context(), path, stage3d.Options{Width: 720, Height: 720, MSAA: 4, StudioLighting: true})
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	for _, i := range []int{0, 30, 60, 90} {
		if err := motion.Image(t.Context(), turntable(sc), filepath.Join(dir, fmt.Sprintf("angle%d.png", i)), motion.Options{From: i}); err != nil {
			t.Fatal(err)
		}
	}
}

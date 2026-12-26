package appicon

import (
	"bytes"
	"image/png"
	"testing"
)

func TestChoices(t *testing.T) {
	if Name("../bad") != Default || Name("") != Default || Name("classic") != Default {
		t.Fatal("invalid preference")
	}
	if !Supported {
		return
	}
	seen := map[string]bool{}
	for _, id := range Names {
		data := PNG(id)
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if Name(id) != id || seen[string(data)] || err != nil || cfg.Width != 1024 || cfg.Height != 1024 {
			t.Fatalf("%s: %v %v", id, cfg, err)
		}
		seen[string(data)] = true
	}
}

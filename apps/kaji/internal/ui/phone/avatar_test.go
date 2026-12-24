package phone

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every look an employee can have, and the user, has a square portrait of its own.
func TestEveryFaceHasAPortrait(t *testing.T) {
	names := []string{Owner}
	for look := range len(faces) {
		names = append(names, Face(protocol.StudioEmployee{Look: look}))
	}
	seen := map[string]string{}
	for _, name := range names {
		data := portrait(name).Data
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != cfg.Height || cfg.Width < 300 {
			t.Errorf("%s: %+v, %v", name, cfg, err)
		}
		if other := seen[string(data)]; other != "" {
			t.Errorf("%s has the portrait of %s", name, other)
		}
		seen[string(data)] = name
	}
}

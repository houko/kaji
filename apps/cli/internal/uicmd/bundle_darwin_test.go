//go:build darwin && !ios

package uicmd

import "testing"

func TestKajiBundle(t *testing.T) {
	for bundle, want := range map[string]bool{"dev.yldm.kaji": true, "dev.yldm.kaji.studio.practice": true, "dev.yldm.kajitsu": false, "com.example": false, "": false} {
		if kajiBundle(bundle) != want {
			t.Fatalf("kajiBundle(%q) != %v", bundle, want)
		}
	}
}

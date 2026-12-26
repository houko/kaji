package chatview

import (
	"slices"
	"testing"
)

func TestImagesFindsEveryPicture(t *testing.T) {
	text := "Before ![one](a.png) after\n\n- item\n  - ![two](b/c.png)\n\n> ![three](https://example.com/d.png)\n\n| shot |\n| --- |\n| [![four](e.png)](https://example.com) |\n\n```md\n![no](code.png)\n```\n"
	var got []string
	for _, img := range Images(text) {
		got = append(got, img.Alt+" "+img.Src)
	}
	want := []string{"one a.png", "two b/c.png", "three https://example.com/d.png", "four e.png"}
	if !slices.Equal(got, want) {
		t.Errorf("Images = %q, want %q", got, want)
	}
	if got := Images("Nothing to see"); got != nil {
		t.Errorf("Images of plain text = %v", got)
	}
}

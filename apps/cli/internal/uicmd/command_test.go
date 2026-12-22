//go:build !js

package uicmd

import (
	"strings"
	"testing"
)

func TestWindowCoordinates(t *testing.T) {
	b := bounds{X: -1440, Y: 33, Width: 1440, Height: 900}
	for _, tc := range []struct {
		x, y string
		want point
	}{
		{"0", "0", point{-1440, 33}}, {"1439.5", "899", point{-0.5, 932}},
	} {
		p, err := b.at([]string{tc.x, tc.y})
		if err != nil || p != tc.want {
			t.Fatalf("point = %v, %v", p, err)
		}
	}
	for _, args := range [][]string{nil, {"5"}, {"1440", "1"}, {"-1", "5"}, {"5", "900"}, {"NaN", "5"}, {"0", "+Inf"}, {"one", "2"}} {
		if _, err := b.at(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestInputText(t *testing.T) {
	const want = "Kaji 管家\n第二行"
	got, err := readText(strings.NewReader(want), nil, true)
	if err != nil || got != want {
		t.Fatalf("stdin = %q, %v", got, err)
	}
	if got, err = readText(nil, []string{""}, false); err != nil || got != "" {
		t.Fatalf("clear field = %q, %v", got, err)
	}
	for _, s := range []string{"a\x00b", "\xff", strings.Repeat("x", 65537)} {
		if _, err := readText(strings.NewReader(s), nil, true); err == nil {
			t.Error("invalid stdin accepted")
		}
	}
	if _, err := readText(nil, []string{"arg"}, true); err == nil {
		t.Fatal("accepted ambiguous input")
	}
}

func TestWindowActions(t *testing.T) {
	if p, err := windowArgs([]string{"move", "-123", "50"}); err != nil || p != (point{-123, 50}) {
		t.Fatalf("move on secondary display = %v, %v", p, err)
	}
	for _, args := range [][]string{{"close", "extra"}, {"invalid"}, {"resize", "2", "0"}, {"move", "NaN", "8"}, {"move", "1"}} {
		if _, err := windowArgs(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestUICommands(t *testing.T) {
	cmd := Command()
	for _, name := range []string{"windows", "window", "tree", "screenshot", "wait", "focus", "click", "move", "scroll", "drag", "type", "key", "set", "action"} {
		sub, _, err := cmd.Find([]string{name})
		if err != nil || sub.Name() != name {
			t.Errorf("missing ui %s", name)
		}
	}
}

//go:build (darwin && !ios) || windows || (linux && !android)

package kiln

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestModelFormats(t *testing.T) {
	for name, want := range map[string]string{
		"a.scene.yaml": "export", "part.cad.yaml": "cad", "a.sculpt.yaml": "sculpt", "a.assembly.yaml": "assemble",
		"a.GLB": "inspect", "a.gltf": "inspect", "a.obj": "inspect", "a.stl": "inspect", "bad.yaml": "", "test.glb.txt": "",
	} {
		if op := buildCommand(name); op != want {
			t.Errorf("%s: %s", name, op)
		}
	}
}

func TestRejectInvalidJobs(t *testing.T) {
	dir := t.TempDir()
	for _, job := range []Job{{Template: "other"}, {Source: "relative.glb"}, {Source: filepath.Join(dir, "wrong.yaml")}} {
		_, err := Build(t.Context(), "kiln", dir, job, func(string) { t.Fatal("ran invalid job") })
		if !errors.Is(err, ErrInput) {
			t.Fatal(err)
		}
	}
	if _, err := output(dir, "../escape.glb"); !errors.Is(err, ErrInput) {
		t.Fatal("accepted invalid output")
	}
	if _, err := Build(t.Context(), "", dir, Job{}, nil); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
}

func TestArcadeBudget(t *testing.T) {
	bin := Binary()
	if bin == "" {
		t.Skip("local Kiln required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	if err := os.CopyFS(dir, arcade); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"check", "arcade/orbit.scene.yaml"},
		{"export", "-o", "parts.glb", "arcade/orbit.scene.yaml"},
		{"atlas", "-size", "512", "-o", "game.glb", "parts.glb"},
		{"check", "-budget", "desktop", "game.glb"},
	} {
		if _, err := command(ctx, bin, dir, args[0], args[1:]...); err != nil {
			t.Fatal(err)
		}
	}
	model, err := output(dir, "game.glb")
	if err != nil {
		t.Fatal(err)
	}
	data, err := ReadModel(model)
	if err != nil || len(data) < 12 || string(data[:4]) != "glTF" {
		t.Fatal("invalid glb")
	}
}

//go:build !js && !ios && !android

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The phone's app and the desktop's are one app to the stores, the links and the user, although NSGo builds each from a project of its own.
func TestProjectMatchesTheDesktop(t *testing.T) {
	read := func(path string) (project struct {
		Name, ID, Version string
		URLSchemes        []string `yaml:"url_schemes"`
	}) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(data, &project); err != nil {
			t.Fatal(err)
		}
		return project
	}
	if phone, desktop := read("nsgo.yaml"), read("../nsgo.yaml"); desktop.Version == "" || !reflect.DeepEqual(phone, desktop) {
		t.Errorf("mobile/nsgo.yaml has %+v, nsgo.yaml %+v", phone, desktop)
	}

	// NSGo ships the resources beside each project and follows no link out of it, so the sounds of the notifications are here twice.
	sounds, err := filepath.Glob("../resources/sounds/*.wav")
	if err != nil || len(sounds) == 0 {
		t.Fatalf("no sounds: %v", err)
	}
	for _, path := range sounds {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join("resources", "sounds", filepath.Base(path)))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("the phone's %s is not the desktop's: %v", filepath.Base(path), err)
		}
	}
}

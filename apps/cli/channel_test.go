//go:build !js

package main

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/uicmd"
)

func TestAppHome(t *testing.T) {
	main := uicmd.App{Name: "Kaji", Channel: "release", PID: 1}
	studio := uicmd.App{Name: "Kaji Studio", Home: "/studio", Channel: "dev", PID: 2}
	local := uicmd.App{Name: "Kaji", Channel: "dev", PID: 3}
	for _, tc := range []struct {
		name, channel, home, err string
		apps                     []uicmd.App
	}{
		{name: "none", err: "no Kaji desktop app is running"},
		{name: "one", apps: []uicmd.App{studio}, home: "/studio"},
		{name: "default home", apps: []uicmd.App{main}, home: "/default"},
		{name: "ambiguous", apps: []uicmd.App{main, studio}, err: `Kaji Studio (dev, PID 2) --home "/studio"`},
		{name: "release", channel: "release", apps: []uicmd.App{main, studio}, home: "/default"},
		{name: "dev", channel: "dev", apps: []uicmd.App{main, studio}, home: "/studio"},
		{name: "no match", channel: "release", apps: []uicmd.App{studio}, err: "no release build"},
		{name: "shared home", apps: []uicmd.App{main, local}, home: "/default"},
		{name: "shared home by channel", channel: "dev", apps: []uicmd.App{main, local}, err: "share a home"},
	} {
		home, err := appHome(tc.apps, tc.channel, "/default")
		if home != tc.home || (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: home %q, error %v", tc.name, home, err)
		}
	}
}

func TestChannelFlag(t *testing.T) {
	t.Cleanup(func() { cmdutil.FlagChannel = "" })
	for _, tc := range []struct {
		args, err string
	}{
		{"version --channel dev", "use it with --app or kaji ui"},
		{"version --channel beta", "must be dev or release"},
		{"version --channel=", "must be dev or release"},
		{"ui windows --channel beta", "must be dev or release"},
	} {
		root := newRootCmd()
		root.SetArgs(strings.Fields(tc.args))
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: %v", tc.args, err)
		}
	}
	root := newRootCmd()
	windows, _, err := root.Find([]string{"ui", "windows"})
	if err != nil {
		t.Fatal(err)
	}
	cmdutil.FlagChannel = "dev"
	if err := checkChannel(windows, false); err != nil {
		t.Errorf("ui windows: %v", err)
	}
	if err := checkChannel(root, true); err != nil {
		t.Errorf("--app: %v", err)
	}
}

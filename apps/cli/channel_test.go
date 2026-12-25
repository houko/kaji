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
	lab := uicmd.App{Name: "Kaji", Home: "/lab", Channel: "dev", Daemon: "ws://127.0.0.1:9/ws", PID: 4}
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
		{name: "own daemon", apps: []uicmd.App{lab}, err: "--host ws://127.0.0.1:9/ws"},
		{name: "own daemon beside another", apps: []uicmd.App{main, lab}, err: "several Kaji apps"},
		{name: "own daemon of the other channel", channel: "release", apps: []uicmd.App{main, lab}, home: "/default"},
	} {
		home, err := appHome(tc.apps, tc.channel, "/default", false)
		if home != tc.home || (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: home %q, error %v", tc.name, home, err)
		}
	}
	// The bundled CLI differs between apps that share a home.
	if home, err := appHome([]uicmd.App{main, local}, "dev", "/default", true); err != nil || home != "/default" {
		t.Errorf("shared home for the bundled CLI: home %q, error %v", home, err)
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
	swap, _, err := root.Find([]string{"daemon", "swap"})
	if err != nil {
		t.Fatal(err)
	}
	if err := swap.ParseFlags([]string{"--bundled", "--channel=dev"}); err != nil {
		t.Fatal(err)
	}
	if err := root.PersistentPreRunE(swap, nil); err != nil {
		t.Errorf("daemon swap --bundled: %v", err)
	}
}

func TestAppCLI(t *testing.T) {
	main := uicmd.App{Channel: "release", CLI: "/main/kaji-cli"}
	studio := uicmd.App{Home: "/studio/", Channel: "dev", CLI: "/studio/kaji-cli"}
	local := uicmd.App{Channel: "dev", CLI: "/local/kaji-cli"}
	lab := uicmd.App{Home: "/default", Daemon: "ws://127.0.0.1:9/ws", CLI: "/lab/kaji-cli"}
	for _, tc := range []struct {
		name, channel, home string
		apps                []uicmd.App
		cli, err            string
	}{
		{name: "default home", home: "/default", apps: []uicmd.App{main, studio}, cli: "/main/kaji-cli"},
		{name: "own home", home: "/studio", apps: []uicmd.App{main, studio}, cli: "/studio/kaji-cli"},
		{name: "not running", home: "/other", apps: []uicmd.App{main, studio}, err: "--app"},
		{name: "same app twice", home: "/default", apps: []uicmd.App{main, main}, cli: "/main/kaji-cli"},
		{name: "another daemon", home: "/default", apps: []uicmd.App{main, lab}, cli: "/main/kaji-cli"},
		{name: "shared home", home: "/default", apps: []uicmd.App{main, local}, err: "/local/kaji-cli"},
		{name: "shared home by channel", channel: "dev", home: "/default", apps: []uicmd.App{main, local}, cli: "/local/kaji-cli"},
	} {
		cli, err := appCLI(tc.apps, tc.channel, tc.home, "/default")
		if cli != tc.cli || (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: CLI %q, error %v", tc.name, cli, err)
		}
	}
}

func TestSwapArguments(t *testing.T) {
	for _, args := range []string{"daemon swap", "daemon swap kaji --bundled", "daemon swap one two"} {
		root := newRootCmd()
		root.SilenceErrors, root.SilenceUsage = true, true
		root.SetArgs(strings.Fields(args))
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "either one binary or --bundled") {
			t.Errorf("%s: %v", args, err)
		}
	}
}

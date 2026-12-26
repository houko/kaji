//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func TestFleetPlatforms(t *testing.T) {
	if !slices.Contains(protocol.RolloutPlatforms, hostPlatform) {
		t.Skip("no rollout is built for this computer")
	}
	other := slices.DeleteFunc(slices.Clone(protocol.RolloutPlatforms), func(p string) bool { return p == hostPlatform })
	answers := map[string]string{"twin": hostPlatform, "one": other[0], "win": "windows"}
	var logged string
	f := Fleet{Dir: t.TempDir(), Log: func(format string, args ...any) { logged += fmt.Sprintf(format, args...) }}
	f.probe = func(_ context.Context, target sshtunnel.Target) (sshtunnel.ProbeResult, error) {
		switch answer := answers[target.Host]; answer {
		case "":
			return sshtunnel.ProbeResult{}, errors.New("out of reach")
		case "windows":
			return sshtunnel.ProbeResult{}, &sshtunnel.BootstrapError{Code: sshtunnel.ErrUnsupportedPlatform}
		default:
			goos, arch, _ := strings.Cut(answer, "/")
			return sshtunnel.ProbeResult{Platform: sshtunnel.Platform{OS: goos, Arch: arch}}, nil
		}
	}
	host := func(name string) protocol.ConnectedHost {
		return protocol.ConnectedHost{ID: name, Name: name, URL: "ssh://" + name}
	}
	check := func(what string, want []string, hosts ...protocol.ConnectedHost) {
		t.Helper()
		got := f.Platforms(t.Context(), hosts)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	off, relay := host("off"), host("relay")
	off.Disabled, relay.URL = true, "wss://relay"
	check("only this computer", []string{hostPlatform})
	check("hosts that take no build", []string{hostPlatform}, host("twin"), host("win"), off, relay)
	check("a host of another kind", []string{hostPlatform, other[0]}, host("twin"), host("one"))
	delete(answers, "one")
	check("a host that is off now", []string{hostPlatform, other[0]}, host("one"))
	if logged != "" {
		t.Errorf("logged %q", logged)
	}
	check("a host that never answered", slices.Clone(protocol.RolloutPlatforms), host("new"))
	if !strings.Contains(logged, "new") {
		t.Errorf("logged %q", logged)
	}
}

// The nodes get only what they need. The rest of a release is built for the upload, and leaves the files of the nodes alone.
func TestReleaseIsCompletedAfterTheNodes(t *testing.T) {
	if !slices.Contains(protocol.RolloutPlatforms, hostPlatform) {
		t.Skip("no rollout is built for this computer")
	}
	origin, run := newOrigin(t)
	s := Source{URL: origin, Branch: "main", Dir: filepath.Join(t.TempDir(), "rollouts"), Release: true}
	if _, err := s.Head(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	nodes := Build{Commit: run("rev-parse", "HEAD"), Version: "0.2.0.101", Binaries: testBuild(t, commit(1)).Binaries}
	for _, p := range protocol.RolloutPlatforms {
		if p != hostPlatform {
			delete(nodes.Binaries, p)
		}
	}
	full, err := s.complete(t.Context(), nodes)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes.Binaries) != 1 || len(full.Binaries) != len(protocol.RolloutPlatforms) || full.Binaries[hostPlatform] != nodes.Binaries[hostPlatform] || full.Version != nodes.Version {
		t.Fatalf("%+v became %+v", nodes, full)
	}
	if again, err := s.complete(t.Context(), full); err != nil || again.Binaries[protocol.RolloutPlatforms[0]] != full.Binaries[protocol.RolloutPlatforms[0]] {
		t.Fatalf("a complete release was built again: %+v, %v", again, err)
	}
}

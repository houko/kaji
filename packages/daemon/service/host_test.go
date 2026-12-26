//go:build !js && !ios && !android

package service

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

func TestDefinedHomeReadsWhatInstallWrote(t *testing.T) {
	for _, home := range []string{"/Users/ann/.kaji", "/Users/ann/my kaji/home", `/srv/a&b <c>/50% "x"/$HOME/back\slash`, "/データ/kaji"} {
		s := Spec{Binary: "/Applications/Kaji Studio.app/kaji", Home: home, Listen: "127.0.0.1:7000", LogPath: home + "/daemon.log", PathEnv: "/usr/bin:/bin"}
		if got := definedHome("darwin", []byte(RenderPlist(s))); got != home {
			t.Errorf("plist: home %q was read as %q", home, got)
		}
		if got := definedHome("linux", []byte(RenderUnit(s))); got != home {
			t.Errorf("unit: home %q was read as %q", home, got)
		}
	}
	for _, bad := range []string{"", "garbage", "[Service]\nExecStart=/usr/bin/kaji daemon run --home\n", "<plist><dict></dict></plist>"} {
		for _, goos := range []string{"darwin", "linux"} {
			if got := definedHome(goos, []byte(bad)); got != "" {
				t.Errorf("%s: %q names the home %q", goos, bad, got)
			}
		}
	}
}

// publish makes a daemon that this test process stands for run in home.
func publish(t *testing.T, home string) {
	t.Helper()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: "127.0.0.1:1", ServerID: mgr.ServerID()}); err != nil {
		t.Fatal(err)
	}
}

func TestHostHome(t *testing.T) {
	if !Supported() {
		t.Skip("no user services on this system")
	}
	for _, c := range []struct {
		name                             string
		installed, serviceUp, standardUp bool
		wantService, running             bool
	}{
		{name: "nothing is there"},
		{name: "a daemon of the default home", standardUp: true, running: true},
		{name: "a service with another home", installed: true, serviceUp: true, wantService: true, running: true},
		{name: "the service wins over a second daemon", installed: true, serviceUp: true, standardUp: true, wantService: true, running: true},
		{name: "a service that is down", installed: true, standardUp: true, running: true},
		{name: "a service that has yet to start", installed: true, wantService: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			user, svc := t.TempDir(), t.TempDir()
			t.Setenv("HOME", user)
			// An app or a shell with a home of its own does not change which daemon is the computer's.
			t.Setenv("KAJI_HOME", t.TempDir())
			def := filepath.Join(user, ".kaji")
			if c.installed {
				s := Spec{Binary: "/bin/kaji", Home: svc}
				content := RenderUnit(s)
				if runtime.GOOS == "darwin" {
					content = RenderPlist(s)
				}
				path := FilePath(runtime.GOOS, user)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if c.serviceUp {
				publish(t, svc)
			}
			if c.standardUp {
				publish(t, def)
			}
			want := def
			if c.wantService {
				want = svc
			}
			if home, running := HostHome(); home != want || running != c.running {
				t.Fatalf("HostHome() = %q, %v, want %q, %v", home, running, want, c.running)
			}
		})
	}
}

func TestShownHomeIsTheAppsOwnUnlessPublished(t *testing.T) {
	own := filepath.Join(t.TempDir(), "studio")
	want := func(pid int, home string) {
		t.Helper()
		if got := ShownHome(own, pid); got != home {
			t.Fatalf("app %d shows %q, want %q", pid, got, home)
		}
	}
	want(7, own)
	if err := PublishShownHome(own, 7, "/Users/ann/.kaji"); err != nil {
		t.Fatal(err)
	}
	want(7, "/Users/ann/.kaji")
	want(8, own) // what an app that ended left behind
	if err := PublishShownHome(own, 7, ""); err != nil {
		t.Fatal(err)
	}
	want(7, own)
}

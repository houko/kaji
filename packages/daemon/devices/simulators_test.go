//go:build !js

package devices

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeMac has a phone that is off, a tablet that somebody else booted and a watch.
type fakeMac struct {
	mu     sync.Mutex
	states map[string]string
	calls  []string
	// hold keeps boot and shutdown from ending until it is closed.
	hold chan struct{}
	fail error
}

func (f *fakeMac) run(_ context.Context, _, _ string, args ...string) ([]byte, error) {
	line := strings.Join(args, " ")
	verb, udid, _ := strings.Cut(line, " ")
	if verb == "boot" || verb == "shutdown" {
		if f.hold != nil {
			<-f.hold
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case line == "list -j devices available", line == "list -j devices booted":
		one := func(udid, name string) string {
			return `{"udid":"` + udid + `","name":"` + name + `","state":"` + f.states[udid] + `","deviceTypeIdentifier":"x"}`
		}
		return []byte(`{"devices":{"com.apple.CoreSimulator.SimRuntime.watchOS-27-0":[{"udid":"W","name":"Watch","state":"Shutdown"}],` +
			`"com.apple.CoreSimulator.SimRuntime.iOS-26-2":[` + one("T", "Tablet") + `],"com.apple.CoreSimulator.SimRuntime.iOS-27-0":[` + one("P", "Phone") + `]}}`), nil
	case verb == "boot", verb == "shutdown":
		f.calls = append(f.calls, line)
		if f.fail != nil {
			return nil, f.fail
		}
		want := map[string]string{"boot": "Booted", "shutdown": "Shutdown"}[verb]
		if f.states[udid] == want {
			return nil, errors.New("simctl: An error was encountered (code=405):\nUnable to " + verb + " device in current state: " + want)
		}
		f.states[udid] = want
		return nil, nil
	}
	return nil, errors.New("unexpected " + line)
}

func (f *fakeMac) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

func simulatorsOf(f *fakeMac) *Simulators {
	c := newSimctl("kaji")
	c.developer, c.run = func() string { return "/Xcode" }, f.run
	return newSimulators(newAttached(c.devices), namedMaker{"ios:", iosMaker{c}})
}

// settled waits until nothing is under way and returns simulator id.
func settled(t *testing.T, s *Simulators, id string) protocol.RemoteSimulator {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		for _, sim := range s.List(t.Context()) {
			if sim.ID == id && (sim.State == protocol.RemoteSimulatorOn || sim.State == protocol.RemoteSimulatorOff) {
				return sim
			}
		}
	}
	t.Fatalf("%s is still under way", id)
	return protocol.RemoteSimulator{}
}

func TestStartIOSSimulator(t *testing.T) {
	f := &fakeMac{states: map[string]string{"P": "Shutdown", "T": "Booted"}, hold: make(chan struct{})}
	s := simulatorsOf(f)
	list := s.List(t.Context())
	if len(list) != 2 || list[0].ID != "ios:P" || list[0].System != "iOS 27.0" || list[0].State != protocol.RemoteSimulatorOff || list[0].DisplayID != 0 {
		t.Fatalf("list = %+v", list)
	}
	if list[1].Name != "Tablet" || list[1].System != "iOS 26.2" || list[1].State != protocol.RemoteSimulatorOn || list[1].DisplayID != protocol.FirstDeviceDisplayID || list[1].Started {
		t.Fatalf("list = %+v", list)
	}

	on := protocol.RemoteSimulatorSetRequest{ID: "ios:P", On: true}
	for range 2 {
		if err := s.Set(t.Context(), on); err != nil {
			t.Fatal(err)
		}
	}
	if list = s.List(t.Context()); list[0].State != protocol.RemoteSimulatorStarting {
		t.Fatalf("while it starts: %+v", list[0])
	}
	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:P"}); err == nil {
		t.Fatal("shut down one that is still starting")
	}
	close(f.hold)
	phone := settled(t, s, "ios:P")
	if phone.State != protocol.RemoteSimulatorOn || !phone.Started || phone.DisplayID <= protocol.FirstDeviceDisplayID {
		t.Fatalf("started = %+v", phone)
	}
	if got := f.took(); !slices.Equal(got, []string{"boot P"}) {
		t.Fatalf("calls = %q", got)
	}

	// Only one that was started here goes without a further word.
	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:T"}); !errors.Is(err, ErrForeignSimulator) {
		t.Fatalf("shut down somebody else's: %v", err)
	}
	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:P"}); err != nil {
		t.Fatal(err)
	}
	if phone = settled(t, s, "ios:P"); phone.State != protocol.RemoteSimulatorOff || phone.Started || phone.DisplayID != 0 {
		t.Fatalf("shut down = %+v", phone)
	}
	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:T", Foreign: true}); err != nil {
		t.Fatal(err)
	}
	settled(t, s, "ios:T")
	if got := f.took(); !slices.Equal(got, []string{"shutdown P", "shutdown T"}) {
		t.Fatalf("calls = %q", got)
	}

	f.mu.Lock()
	f.fail = errors.New("simctl: no space left")
	f.mu.Unlock()
	if err := s.Set(t.Context(), on); err != nil {
		t.Fatal(err)
	}
	if phone = settled(t, s, "ios:P"); phone.Failed != "simctl: no space left" || phone.Started {
		t.Fatalf("failed = %+v", phone)
	}
	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:none", On: true}); err == nil {
		t.Fatal("started one that is not installed")
	}
}

func TestSimulatorIsAlreadyThere(t *testing.T) {
	f := &fakeMac{states: map[string]string{"P": "Booted", "T": "Shutdown"}}
	c := newSimctl("kaji")
	c.developer, c.run = func() string { return "/Xcode" }, f.run
	if ours, err := (iosMaker{c}).start(t.Context(), "P"); err != nil || ours {
		t.Fatalf("one that somebody else booted meanwhile = %v, %v", ours, err)
	}
	if err := (iosMaker{c}).stop(t.Context(), "T"); err != nil {
		t.Fatal(err)
	}
}

// fakeEmulators has adb list the virtual device that runs.
type fakeEmulators struct {
	mu      sync.Mutex
	running string
	calls   []string
}

func (f *fakeEmulators) set(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = name
}

func (f *fakeEmulators) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch line := strings.Join(args, " "); {
	case line == "devices -l":
		if f.running == "" {
			return []byte("List of devices attached\n8AXY device model:Pixel_3\n"), nil
		}
		return []byte("List of devices attached\n8AXY device model:Pixel_3\nemulator-5554 device model:sdk\n"), nil
	case strings.HasSuffix(line, "wm size"):
		return []byte("Physical size: 1080x2400\n"), nil
	case line == "-s emulator-5554 emu avd name":
		return []byte(f.running + "\r\nOK\r\n"), nil
	case line == "-s emulator-5554 emu kill":
		f.calls = append(f.calls, line)
		f.running = ""
		return []byte("OK: killing emulator, bye bye\r\nOK\r\n"), nil
	default:
		return nil, errors.New("unexpected " + line)
	}
}

func writeAVD(t *testing.T, home, name, config string) {
	t.Helper()
	dir := filepath.Join(home, name+".avd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{filepath.Join(home, name+".ini"): "avd.ini.encoding=UTF-8\npath=" + dir + "\ntarget=android-36\n", filepath.Join(dir, "config.ini"): config} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStartAndroidEmulator(t *testing.T) {
	home := t.TempDir()
	writeAVD(t, home, "Pixel_9", "avd.ini.displayname=Pixel 9 \"dev\"\nimage.sysdir.1=system-images/android-36/google_apis/arm64-v8a/\n")
	writeAVD(t, home, "Old_Tablet", "image.sysdir.1=system-images\\android-30\\default\\x86_64\\\nhw.ramSize=2048\n")
	if err := os.WriteFile(filepath.Join(home, "Gone.ini"), []byte("path=/nowhere/Gone.avd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fakeEmulators{}
	a := newADB()
	a.path, a.run = func() string { return "adb" }, f.run
	ended := make(chan error, 1)
	var launched []string
	var killed bool
	m := newAVDs(a)
	m.path, m.home, m.poll = func() string { return "emulator" }, func() string { return home }, 5*time.Millisecond
	m.launch = func(_, name string) (<-chan error, func(), error) {
		launched = append(launched, name)
		return ended, func() { killed = true }, nil
	}
	s := newSimulators(newAttached(a.devices), namedMaker{"avd:", m})
	list := s.List(t.Context())
	if len(list) != 2 || list[0].Name != "Old Tablet" || list[0].System != "Android API 30" || list[1].ID != "avd:Pixel_9" || list[1].Name != `Pixel 9 "dev"` || list[1].System != "Android API 36" || list[1].State != protocol.RemoteSimulatorOff {
		t.Fatalf("list = %+v", list)
	}
	on := protocol.RemoteSimulatorSetRequest{ID: "avd:Pixel_9", On: true}
	if err := s.Set(t.Context(), on); err != nil {
		t.Fatal(err)
	}
	f.set("Pixel_9")
	pixel := settled(t, s, "avd:Pixel_9")
	if pixel.State != protocol.RemoteSimulatorOn || !pixel.Started || pixel.DisplayID == 0 || !slices.Equal(launched, []string{"Pixel_9"}) {
		t.Fatalf("started = %+v, launched %q", pixel, launched)
	}
	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "avd:Pixel_9"}); err != nil {
		t.Fatal(err)
	}
	if pixel = settled(t, s, "avd:Pixel_9"); pixel.State != protocol.RemoteSimulatorOff || len(f.calls) != 1 {
		t.Fatalf("shut down = %+v, calls %q", pixel, f.calls)
	}

	ended <- errors.New("emulator: not enough space")
	if err := s.Set(t.Context(), on); err != nil {
		t.Fatal(err)
	}
	if pixel = settled(t, s, "avd:Pixel_9"); pixel.Failed != "emulator: not enough space" {
		t.Fatalf("failed = %+v", pixel)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := m.start(ctx, "Old_Tablet"); err == nil || !killed {
		t.Fatalf("one that never got a picture = %v, killed %v", err, killed)
	}
}

func TestLastEmulatorError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(path, []byte("INFO    | Android emulator version 36\nERROR   | first\nWARNING | later\nFATAL   | Not enough space | here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := lastError(path); got != "Not enough space | here" {
		t.Fatalf("last error = %q", got)
	}
}

//go:build !js

package devices

import (
	"context"
	"strings"
	"testing"
)

const benchADBListing = `* daemon started successfully
List of devices attached
8AXY0001           device usb:1-1 product:crosshatch model:Pixel_9_Pro device:crosshatch transport_id:1
8AXY0002           device usb:1-2 product:crosshatch model:Pixel_9_Pro device:crosshatch transport_id:2
emulator-5554      device product:sdk_gphone64_arm64 model:sdk_gphone64_arm64 device:emu64a transport_id:3
emulator-5556      offline transport_id:4
R5CX0001           unauthorized transport_id:5
192.168.1.42:5555  device product:dm3q model:SM_S918B device:dm3q transport_id:6
`

const benchSimctlJSON = `{"devices":{
"com.apple.CoreSimulator.SimRuntime.watchOS-27-0":[
  {"udid":"W1","name":"Apple Watch Ultra 3","state":"Booted","deviceTypeIdentifier":"watch"},
  {"udid":"W2","name":"Apple Watch Series 11","state":"Shutdown","deviceTypeIdentifier":"watch"}
],
"com.apple.CoreSimulator.SimRuntime.tvOS-27-0":[
  {"udid":"T1","name":"Apple TV 4K","state":"Shutdown","deviceTypeIdentifier":"tv"}
],
"com.apple.CoreSimulator.SimRuntime.iOS-26-4":[
  {"udid":"U5","name":"iPhone 16","state":"Shutdown","deviceTypeIdentifier":"com.apple.CoreSimulator.SimDeviceType.iPhone-16"},
  {"udid":"U6","name":"iPhone 16 Pro","state":"Booted","deviceTypeIdentifier":"com.apple.CoreSimulator.SimDeviceType.iPhone-16-Pro"}
],
"com.apple.CoreSimulator.SimRuntime.iOS-27-0":[
  {"udid":"U1","name":"iPhone 17 Pro","state":"Booted","deviceTypeIdentifier":"com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro"},
  {"udid":"U2","name":"iPad Pro 13-inch","state":"Booted","deviceTypeIdentifier":"com.apple.CoreSimulator.SimDeviceType.iPad-Pro-13"},
  {"udid":"U3","name":"iPhone 17","state":"Shutdown","deviceTypeIdentifier":"com.apple.CoreSimulator.SimDeviceType.iPhone-17"},
  {"udid":"U4","name":"iPhone 17 Pro Max","state":"Booted","deviceTypeIdentifier":"com.apple.CoreSimulator.SimDeviceType.iPhone-17-Pro-Max"}
]}}`

func BenchmarkParseDevices(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		got := parseDevices(benchADBListing)
		if len(got) != 4 {
			b.Fatalf("len = %d", len(got))
		}
	}
}

func BenchmarkAndroidScreenSize(b *testing.B) {
	payload := []byte("Physical size: 1440x3200\nOverride size: 1080x2400\n")
	a := &adb{
		run: func(context.Context, string, ...string) ([]byte, error) { return payload, nil },
	}
	d := &android{adb: a, path: "adb", serial: "8AXY"}
	ctx := b.Context()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w, h, err := d.screenSize(ctx)
		if err != nil || w != 1080 || h != 2400 {
			b.Fatalf("%dx%d %v", w, h, err)
		}
	}
}

func BenchmarkParseSimulators(b *testing.B) {
	raw := []byte(benchSimctlJSON)
	b.ReportAllocs()
	for b.Loop() {
		got, err := parseSimulators(raw)
		if err != nil || len(got) != 4 {
			b.Fatalf("len=%d err=%v", len(got), err)
		}
	}
}

func BenchmarkCharKey(b *testing.B) {
	const sample = "The quick brown fox jumps over 12345 lazy dogs! @#$%^&*()-_=+[]{};:'\",.<>/?"
	b.ReportAllocs()
	for b.Loop() {
		var acc uint32
		for _, r := range sample {
			u, _, _ := charKey(r)
			acc += u
		}
		if acc == 0 {
			b.Fatal("zero")
		}
	}
}

func BenchmarkAndroidTextParts(b *testing.B) {
	lines := []string{
		"simple_identifier_no_spaces",
		"hello world from kaji remote desktop",
		"it's 5%s; rm -rf $HOME and %s again",
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, line := range lines {
			parts := textParts(line)
			if len(parts) == 0 {
				b.Fatal("empty")
			}
		}
	}
}

func BenchmarkAttachedDisplaysCached(b *testing.B) {
	f := &fakeADB{listing: benchADBListing, w: 1080, h: 2400}
	at := attach(f)
	if got := at.Displays(); len(got) != 4 {
		b.Fatalf("len = %d", len(got))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := at.Displays()
		if len(got) != 4 || strings.TrimSpace(got[0].Name) == "" {
			b.Fatalf("unexpected %+v", got)
		}
	}
}

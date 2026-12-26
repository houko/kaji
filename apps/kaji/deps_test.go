//go:build !js && !ios && !android

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The app works with the root package of nsgo-deployer and its panel. The SDKs of the platforms belong to the daemon, and one import of its project package would put them all into every phone and browser.
func TestNoPlatformSDK(t *testing.T) {
	for _, target := range []string{"darwin/arm64", "windows/amd64", "linux/amd64", "ios/arm64", "android/arm64", "js/wasm"} {
		system, arch, _ := strings.Cut(target, "/")
		cmd := exec.Command("go", "list", "-deps", ".")
		cmd.Env = append(os.Environ(), "GOOS="+system, "GOARCH="+arch, "CGO_ENABLED=1")
		var problem strings.Builder
		cmd.Stderr = &problem
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("%s: %v\n%s", target, err, &problem)
			continue
		}
		for pkg := range strings.FieldsSeq(string(out)) {
			for _, sdk := range []string{"k8s.io/", "github.com/moby/", "github.com/superfly/"} {
				if strings.HasPrefix(pkg, sdk) {
					t.Errorf("%s depends on %s", target, pkg)
				}
			}
		}
	}
}

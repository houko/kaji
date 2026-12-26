package client

import (
	"os/exec"
	"strings"
	"testing"
)

// The app and the client work with the root package of nsgo-deployer alone. The SDKs of the platforms belong to the daemon, and one import of its project package would put them all into every phone and browser.
func TestNoPlatformSDK(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for pkg := range strings.FieldsSeq(string(out)) {
		for _, sdk := range []string{"k8s.io/", "github.com/moby/", "github.com/superfly/"} {
			if strings.HasPrefix(pkg, sdk) {
				t.Errorf("depends on %s", pkg)
			}
		}
	}
}

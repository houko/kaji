//go:build !js

package providers

import "testing"

func TestCompareWithLatestReleasePrereleases(t *testing.T) {
	cases := []struct{ installed, latest, want string }{
		{"1.4.0-beta.1", "1.4.0-beta.2", "available"},
		{"1.4.0-beta.2", "1.4.0-beta.1", "current"},
		{"1.4.0-beta.10", "1.4.0-beta.9", "current"},
		{"1.4.0-alpha.3", "1.4.0-beta.1", "available"},
		{"1.4.0-rc.1", "1.4.0", "available"},
		{"1.4.0", "1.4.0-rc.1", "current"},
		{"v1.4.0+build.7 (cli)", "1.4.0", "current"},
	}
	for _, c := range cases {
		if got := compareWithLatestRelease(c.installed, c.latest).Status; got != c.want {
			t.Fatalf("%s vs %s = %s, want %s", c.installed, c.latest, got, c.want)
		}
	}
}

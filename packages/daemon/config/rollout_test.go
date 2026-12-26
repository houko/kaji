//go:build !js

package config

import "testing"

// `kaji daemon config set rollout.target ...` is how the rollout target is chosen.
func TestRolloutTargetSetByDottedPath(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{
		{"rollout.target", "release"},
		{"rollout.target", "r2"},
		{"rollout.r2.endpoint", "https://0123.r2.cloudflarestorage.com"},
		{"rollout.r2.bucket", "builds"},
		{"rollout.github.repo", "me/builds"},
		{"rollout.platforms", "[linux/amd64, darwin/arm64]"},
	} {
		if _, err := mgr.SetConfigValue(kv[0], ParseConfigScalar(kv[1])); err != nil {
			t.Fatalf("set %s: %v", kv[0], err)
		}
	}
	for _, kv := range [][2]string{
		{"rollout.target", "ftp"},
		{"rollout.platforms", "[windows/amd64]"},
		{"rollout.r2.endpoint", "http://0123.r2.cloudflarestorage.com"},
		{"rollout.r2.endpoint", "https://0123.r2.cloudflarestorage.com/builds"},
	} {
		if _, err := mgr.SetConfigValue(kv[0], ParseConfigScalar(kv[1])); err == nil {
			t.Fatalf("%s %s was accepted", kv[0], kv[1])
		}
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Config().Rollout; got.Target != "r2" || got.R2.Endpoint != "https://0123.r2.cloudflarestorage.com" || got.R2.Bucket != "builds" || got.GitHub.Repo != "me/builds" || len(got.Platforms) != 2 || got.Platforms[0] != "linux/amd64" {
		t.Fatalf("rollout = %+v", got)
	}
}

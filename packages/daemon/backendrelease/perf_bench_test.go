//go:build !js && !ios && !android

package backendrelease

import (
	"bytes"
	"cmp"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"golang.org/x/mod/semver"
)

func refSplit(tag string) (base, build string) {
	core, pre, hasPre := strings.Cut(tag, "-")
	if hasPre {
		pre = "-" + pre
	}
	parts := strings.Split(core, ".")
	if len(parts) != 4 {
		return "", ""
	}
	return strings.Join(parts[:3], "."), "v" + parts[3] + ".0.0" + pre
}

func refVersion(tag string) string {
	base, build := refSplit(tag)
	for _, v := range []string{base, build} {
		if !semver.IsValid(v) || semver.Canonical(v) != v {
			return ""
		}
	}
	if pre := semver.Prerelease(build); pre != "" && pre != "-beta" && !strings.HasPrefix(pre, "-beta.") {
		return ""
	}
	return tag
}

func refBuildTag(version string) string {
	core, pre, hasPre := strings.Cut(strings.TrimPrefix(version, "v"), "-")
	if strings.Count(core, ".") == 2 {
		core += ".0"
	}
	tag := "v" + core
	if hasPre {
		if commit, ok := strings.CutPrefix(pre, "dev."); ok && len(commit) == 40 {
			pre = "dev"
		}
		tag += "-" + pre
	}
	if base, build := refSplit(tag); !semver.IsValid(base) || !semver.IsValid(build) {
		return ""
	}
	return tag
}

func refCompare(a, b string) int {
	aBase, aBuild := refSplit(a)
	bBase, bBuild := refSplit(b)
	return cmp.Or(semver.Compare(aBase, bBase), semver.Compare(aBuild, bBuild))
}

func refOlder(a, b string) bool {
	a, b = refBuildTag(a), refBuildTag(b)
	return a != "" && b != "" && refCompare(a, b) < 0
}

func refDowngrade(running, next string) bool {
	if !refOlder(next, running) {
		return false
	}
	_, runningCount, runningDev := strings.Cut(refBuildTag(running), "-dev")
	_, nextCount, nextDev := strings.Cut(refBuildTag(next), "-dev")
	return !(runningDev && nextDev) && !(runningDev && runningCount == "") && !(nextDev && nextCount == "")
}

func refNewer(offered, current string) bool {
	v := refVersion("v" + offered)
	floor := "v" + strings.TrimPrefix(current, "v")
	return v != "" && refVersion(floor) != "" && refCompare(v, floor) > 0
}

func TestVersionParserParityWithSemver(t *testing.T) {
	samples := []string{
		"",
		"0.1.0",
		"v0.1.0",
		"0.1.0.0",
		"v0.1.0.0",
		"0.1.0.1",
		"v0.1.0.1",
		"0.1.0.01",
		"v0.1.0.01",
		"0.1.0.10",
		"0.1.0.1-beta",
		"v0.1.0.1-beta",
		"0.1.0.1-beta.1",
		"0.1.0.1-beta.2",
		"0.1.0.1-beta.10",
		"0.1.0.1-beta.01",
		"0.1.0.1-beta.a",
		"0.1.0.1-beta+meta",
		"0.1.0.1-beta.1+meta.01",
		"0.1.0.1+debug",
		"0.1.0.1-alpha",
		"0.1.0.1-dev",
		"0.1.0.1-dev.1",
		"0.1.0.1-dev.11",
		"0.1.0-dev.b70fe4cc50722d5eb70fe4cc50722d5eb70fe4cc",
		"0.1.0-dev.0123456789012345678901234567890123456789",
		"0.1.0.1-dev.0123456789012345678901234567890123456789+m",
		"1.2.3.99999999999999999999999",
		"1.2.3.100000000000000000000000",
		"0.1.0.1/../x",
		"0.1.0.1.1",
		"0.1.0.",
		"custom",
		"v1.2.3.4-",
		"v1.2.3.4-beta..1",
		"v1.2.3.4-beta+",
	}
	for _, s := range samples {
		if got, want := Version(s), refVersion(s); got != want {
			t.Errorf("Version(%q) = %q, want %q", s, got, want)
		}
		if got, want := Version("v"+s), refVersion("v"+s); got != want {
			t.Errorf("Version(%q) = %q, want %q", "v"+s, got, want)
		}
	}
	for _, a := range samples {
		for _, b := range samples {
			if got, want := older(a, b), refOlder(a, b); got != want {
				t.Errorf("older(%q, %q) = %v, want %v", a, b, got, want)
			}
			if got, want := Downgrade(a, b), refDowngrade(a, b); got != want {
				t.Errorf("Downgrade(%q, %q) = %v, want %v", a, b, got, want)
			}
			if got, want := Newer(a, b), refNewer(a, b); got != want {
				t.Errorf("Newer(%q, %q) = %v, want %v", a, b, got, want)
			}
		}
	}
}

func BenchmarkVersion(b *testing.B) {
	tags := []string{"v0.1.0.4", "v1.10.2.15", "v0.1.0.1-beta.2", "v0.1.0.01", "v0.1.0"}
	b.ReportAllocs()
	for b.Loop() {
		for _, tag := range tags {
			_ = Version(tag)
		}
	}
}

func BenchmarkNewer(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = Newer("0.1.0.10", "0.1.0.9")
		_ = Newer("0.1.0.1-beta.2", "0.1.0.1-beta")
		_ = Newer("0.1.0.4", "0.1.0.4")
	}
}

func BenchmarkDowngrade(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = Downgrade("0.1.0.5", "0.1.0.4")
		_ = Downgrade("0.1.0.5-dev.11", "0.1.0.5-dev.2")
		_ = Downgrade("0.1.0.5", "0.1.0.5-beta")
		_ = Downgrade("0.1.0.4", "0.1.0.5")
	}
}

func BenchmarkSuperseded(b *testing.B) {
	t1 := devrelease.DaemonTarget{Binary: "kaji", Version: "0.1.0.3"}
	t2 := devrelease.DaemonTarget{Binary: "kaji", Version: "0.1.0.5-dev.2"}
	b.ReportAllocs()
	for b.Loop() {
		_ = Superseded(t1, "0.1.0.4")
		_ = Superseded(t2, "0.1.0.5-dev.11")
	}
}

func BenchmarkFetchDownload(b *testing.B) {
	payload := bytes.Repeat([]byte("kaji-cli-binary-payload-01234567"), 64*1024) // 2 MiB
	sha := devrelease.Hash(payload)
	real := releaseHTTP.Transport
	b.Cleanup(func() { releaseHTTP.Transport = real })
	releaseHTTP.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
	})
	r := Release{Tag: "v1.0.0.0", SHA256: sha, Size: int64(len(payload))}
	plat := sshtunnel.Platform{OS: "linux", Arch: "arm64"}
	home := b.TempDir()
	bin := filepath.Join(home, "daemon-builds", "downloads", r.Tag, plat.OS+"-"+plat.Arch, "kaji-cli")

	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for b.Loop() {
		_ = os.Remove(bin)
		if _, err := r.fetch(b.Context(), home, plat); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLocalMismatchSize(b *testing.B) {
	dir := b.TempDir()
	bin := filepath.Join(dir, "kaji-cli")
	payload := bytes.Repeat([]byte("kaji-cli-binary-payload-01234567"), 64*1024) // 2 MiB
	if err := os.WriteFile(bin, payload, 0o700); err != nil {
		b.Fatal(err)
	}
	r := Release{Tag: "v1.0.0.0", SHA256: devrelease.Hash(payload), Size: int64(len(payload)) + 1}
	plat := sshtunnel.Platform{OS: "linux", Arch: "arm64"}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = r.local(bin, plat)
	}
}

func BenchmarkLatest(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://github.com/yldm-ai/kaji/releases/tag/v0.1.1.12")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv.Close()
	ctx := b.Context()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		v, err := latest(ctx, srv.URL)
		if err != nil || v != "0.1.1.12" {
			b.Fatalf("v=%q err=%v", v, err)
		}
	}
}

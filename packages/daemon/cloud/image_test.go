//go:build !js

package cloud

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// imageProvider has the image of every name but kaji-rust-*.
type imageProvider struct{ fakeProvider }

func (imageProvider) ResolveImage(_ context.Context, _ protocol.CloudNodeSpec, _, image string) (string, error) {
	if strings.HasPrefix(image, "kaji-rust-") {
		return "", errors.New("no such image")
	}
	return "resolved/" + image, nil
}

// repository makes a folder with files, whose names end in their content after a colon.
func repository(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		name, content, _ := strings.Cut(f, ":")
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestImageLayers(t *testing.T) {
	const tokyo = "ap-northeast-1"
	none := protocol.CloudProviderConfig{}
	own := protocol.CloudProviderConfig{Image: "base", Images: map[string]string{"base": "mine", "go": "mine-{arch}", "go@" + tokyo: "ami-1", "cuda": "cuda", "gone": "kaji-rust-x"}}
	golang, node, asked := repository(t, "go.mod", "package.json"), repository(t, "package.json"), repository(t, "go.mod", "kaji.yaml:cloud:\n  image: python\n")
	for name, tc := range map[string]struct {
		provider, layer, region string
		config                  protocol.CloudProviderConfig
		dir                     string
		image, provision, err   string
	}{
		"nothing known":             {config: none, image: "resolved/kaji-base-arm64"},
		"language of the project":   {config: none, dir: golang, image: "resolved/kaji-go-arm64"},
		"tools in the project":      {config: none, dir: node, image: "resolved/kaji-node-arm64"},
		"kaji.yaml before language": {config: none, dir: asked, image: "resolved/kaji-python-arm64"},
		"kaji.yaml before config":   {config: own, dir: asked, image: "resolved/kaji-python-arm64"},
		"config before language":    {config: own, dir: golang, image: "resolved/mine"},
		"the user before all":       {config: own, dir: asked, layer: "go", image: "resolved/mine-arm64"},
		"image of the region":       {config: own, layer: "go", region: tokyo, image: "resolved/ami-1"},
		"plain Ubuntu":              {config: own, dir: asked, layer: protocol.CloudStockImage, image: "stock"},
		"image not built yet":       {config: none, layer: "rust", image: "stock", provision: "rust"},
		"configured image is gone":  {config: own, layer: "gone", err: "no such image"},
		"unknown layer":             {config: own, layer: "java", err: "choose one of base, go, node, rust, python, cuda, gone, ubuntu"},
		"elsewhere by default":      {provider: "azure", config: none, dir: golang, image: "stock"},
		"elsewhere by name":         {provider: "azure", config: none, dir: golang, layer: "go", image: "stock", provision: "go"},
		"elsewhere by kaji.yaml":    {provider: "azure", config: none, dir: asked, image: "stock", provision: "python"},
		"own image elsewhere":       {provider: "azure", config: own, layer: "go", err: "cannot use images"},
		"damaged kaji.yaml":         {config: none, dir: repository(t, "kaji.yaml:cloud: ["), err: "failed to parse"},
	} {
		t.Run(name, func(t *testing.T) {
			var p Provider = imageProvider{}
			if tc.provider != "" {
				p = fakeProvider{}
			} else {
				tc.provider = "gcp"
			}
			e, _ := lookup(tc.provider)
			got, err := e.image(t.Context(), p, tc.config, Offer{Spec: protocol.CloudNodeSpec{Image: tc.layer, Region: tc.region}, Arch: arm64, Image: "stock"}, tc.dir)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error = %v, want one with %q", err, tc.err)
				}
				return
			}
			if err != nil || got.offer.Image != tc.image || got.provision != tc.provision || got.offer.Spec.Image == "" {
				t.Fatalf("%+v %v", got, err)
			}
			if tc.provision != "" && !strings.Contains(got.note, "plain Ubuntu") {
				t.Errorf("the quote does not say that the tools are installed: %q", got.note)
			}
		})
	}
}

func TestAWSResolveImage(t *testing.T) {
	image := func(id, date, state, arch, root, size string) string {
		return `<item><imageId>` + id + `</imageId><creationDate>` + date + `</creationDate><imageState>` + state + `</imageState><architecture>` + arch + `</architecture><rootDeviceName>` + root +
			`</rootDeviceName><blockDeviceMapping><item><deviceName>` + root + `</deviceName><ebs><volumeSize>` + size + `</volumeSize></ebs></item></blockDeviceMapping></item>`
	}
	const older, newer = "2026-12-01T00:00:00.000Z", "2026-12-20T00:00:00.000Z"
	fake := &fakeCloud{t: t}
	fake.handle = func(action string, r *http.Request, body string) (int, string) {
		if action != "DescribeImages" || !strings.Contains(r.URL.Host, "ap-northeast-1") {
			return fake.unexpected(action, body)
		}
		set := ""
		switch {
		case strings.Contains(body, "kaji-go-amd64"):
			fake.has(body, "Owner.1=self", "tag:kaji-image", "available")
			set = image("ami-new", newer, "available", "x86_64", "/dev/sda1", "20") + image("ami-old", older, "available", "x86_64", "/dev/sda1", "20")
		case strings.Contains(body, "ami-pending"):
			set = image("ami-pending", newer, "pending", "x86_64", "/dev/sda1", "20")
		case strings.Contains(body, "ami-arm"):
			set = image("ami-arm", newer, "available", "arm64", "/dev/sda1", "20")
		case strings.Contains(body, "ami-large"):
			set = image("ami-large", newer, "available", "x86_64", "/dev/sda1", "80")
		case strings.Contains(body, "ami-amazon"):
			set = image("ami-amazon", newer, "available", "x86_64", "/dev/xvda", "8")
		case strings.Contains(body, "ami-gone"):
			return 400, `<Response><Errors><Error><Code>InvalidAMIID.NotFound</Code><Message>gone</Message></Error></Errors></Response>`
		case strings.Contains(body, "ami-denied"):
			return 403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>denied</Message></Error></Errors></Response>`
		}
		return 200, `<DescribeImagesResponse><imagesSet>` + set + `</imagesSet></DescribeImagesResponse>`
	}
	a := awsCloud{aws.Config{Credentials: credentials.NewStaticCredentialsProvider("id", "secret", ""), HTTPClient: &http.Client{Transport: fake}}}
	for ref, want := range map[string]string{
		"kaji-go-amd64": "ami-new", "kaji-rust-amd64": "error: ap-northeast-1 has no image kaji-rust-amd64", "ami-pending": "error: not ready", "ami-arm": "error: is for arm64",
		"ami-large": "error: at least 80 GB", "ami-amazon": "error: /dev/xvda", "ami-gone": "error: has no image ami-gone", "ami-denied": "error: denied",
	} {
		got, err := a.ResolveImage(t.Context(), protocol.CloudNodeSpec{Region: "ap-northeast-1", InstanceType: "t3.large", DiskGB: 40}, amd64, ref)
		if message, fails := strings.CutPrefix(want, "error: "); fails {
			if err == nil || !strings.Contains(err.Error(), message) {
				t.Errorf("%s: %q, %v; want an error with %q", ref, got, err, message)
			}
		} else if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", ref, got, err, want)
		}
	}
}

// TestNodeWithoutAnImageGetsItsTools: the node installs the layers itself and is signed in with a token of its own, which ends with it.
func TestNodeWithoutAnImageGetsItsTools(t *testing.T) {
	dir := repository(t, "go.mod")
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.project = dir
		signIn(t, w, m)
		n, err := buy(t, m, atGCP)
		if err != nil {
			t.Fatal(err)
		}
		pass(time.Second)
		onlyNode(t, m, protocol.CloudNodeReady)
		if len(w.scripts) != 3 || !strings.Contains(w.scripts[1], ` install base go </dev/null`) || !strings.Contains(w.scripts[1], `sudo KAJI_SEED="$HOME"`) {
			t.Fatalf("%d scripts: %.200q", len(w.scripts), w.scripts)
		}
		if got := w.tokens[tokenName(n.ID)]; got != testAddress+" 50" {
			t.Fatalf("token = %q", got)
		}
		sealed := wrap(base64.StdEncoding.EncodeToString([]byte(`{"api_base":"https://gateway.example","relay_key":"` + testKey + `"}`)))
		if !strings.Contains(w.scripts[2], sealed) {
			t.Errorf("the node did not get its token: %s", w.scripts[2])
		}
		if strings.Contains(w.userData, testKey) || strings.Contains(w.userData, sealed) {
			t.Error("the token is in the user data")
		}
		if rec := w.records[n.ID]; !rec.ProvisionDone || !rec.TokenDone || strings.Contains(jsonOf(rec), testKey) {
			t.Errorf("record = %+v", rec)
		}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID}); err != nil {
			t.Fatal(err)
		}
		pass(time.Second)
		if len(w.tokens) != 0 || len(w.machines) != 0 || len(w.records) != 0 {
			t.Fatalf("left over: %v %v %v", w.tokens, w.machines, w.records)
		}
	})
}

func TestTokenProblems(t *testing.T) {
	t.Run("a node comes up without EveryAPI", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.signInErr = errors.New("claude: rejected " + testKey)
			signIn(t, w, m)
			if _, err := buy(t, m, atGCP); err != nil {
				t.Fatal(err)
			}
			pass(time.Second)
			n := onlyNode(t, m, protocol.CloudNodeReady)
			if !strings.Contains(n.Missing, "a sign-in to EveryAPI (claude: rejected [key])") {
				t.Fatalf("missing = %q", n.Missing)
			}
		})
	})
	t.Run("without an account nothing is left to revoke", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.tokenErr = errors.New("the everyapi CLI is not installed")
			signIn(t, w, m)
			n, err := buy(t, m, atGCP)
			if err != nil {
				t.Fatal(err)
			}
			pass(time.Second)
			if n := onlyNode(t, m, protocol.CloudNodeReady); !strings.Contains(n.Missing, "not installed") {
				t.Fatalf("missing = %q", n.Missing)
			}
			if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID}); err != nil {
				t.Fatal(err)
			}
			pass(time.Second)
			if nodes := nodesOf(t, m); len(nodes) != 0 {
				t.Fatalf("a node without a token stays: %+v", nodes)
			}
		})
	})
	t.Run("a token that stays does not keep the machine", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			signIn(t, w, m)
			n, err := buy(t, m, atGCP)
			if err != nil {
				t.Fatal(err)
			}
			pass(time.Second)
			w.set(func() { w.tokenErr = errors.New("signed out") })
			if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
				t.Fatal(err)
			}
			pass(time.Second)
			left := onlyNode(t, m, protocol.CloudNodeDestroying)
			if len(w.machines) != 0 || providerOf(t, m, "gcp").Budget.HourlyUSD != 0 || !strings.Contains(left.Error, tokenName(n.ID)+" could not be revoked: signed out") {
				t.Fatalf("node = %+v, machines %v", left, w.machines)
			}
			w.set(func() { w.tokenErr = nil })
			pass(destroyRetryMax)
			if len(w.tokens) != 0 || len(nodesOf(t, m)) != 0 {
				t.Fatalf("left over: %v", w.tokens)
			}
		})
	})
	t.Run("no quota, no token", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.config = map[string]protocol.CloudProviderConfig{"gcp": {EveryAPIQuotaUSD: new(0.0)}}
			signIn(t, w, m)
			if _, err := buy(t, m, atGCP); err != nil {
				t.Fatal(err)
			}
			pass(time.Second)
			onlyNode(t, m, protocol.CloudNodeReady)
			if len(w.tokens) != 0 || len(w.scripts) != 2 {
				t.Fatalf("tokens %v, %d scripts", w.tokens, len(w.scripts))
			}
		})
	})
}

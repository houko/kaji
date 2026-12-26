//go:build !js

package cloud

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"google.golang.org/api/cloudbilling/v1"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
)

func gcpSKU(description, unit, usage string, nanos int, regions ...string) obj {
	return obj{"description": description, "category": obj{"usageType": usage}, "serviceRegions": regions, "pricingInfo": []obj{
		{"pricingExpression": obj{"usageUnit": unit, "tieredRates": []obj{{"unitPrice": obj{"units": "0", "nanos": nanos}}}}}}}
}

// gcpPricing returns a cloud whose price catalog is answered by handle, with a cache of its own.
func gcpPricing(t *testing.T, handle func(page string) (int, string)) (gcpCloud, *fakeCloud) {
	t.Helper()
	fake := &fakeCloud{t: t, handle: func(_ string, r *http.Request, _ string) (int, string) { return handle(r.URL.Query().Get("pageToken")) }}
	billing, err := cloudbilling.NewService(t.Context(), option.WithHTTPClient(&http.Client{Transport: fake}))
	if err != nil {
		t.Fatal(err)
	}
	return gcpCloud{project: "acme", billing: billing, prices: &gcpPrices{}}, fake
}

const tokyo = "asia-northeast1"

func TestGCPPrices(t *testing.T) {
	g, fake := gcpPricing(t, func(page string) (int, string) {
		if page == "" {
			return 200, jsonOf(obj{"nextPageToken": "2", "skus": []obj{
				gcpSKU("E2 Instance Core running in Japan", "h", "OnDemand", 27_980_000, tokyo),
				gcpSKU("E2 Instance Core running in Americas", "h", "OnDemand", 1, "us-central1"),
				gcpSKU("Spot Preemptible E2 Instance Core running in Japan", "h", "Preemptible", 2, tokyo),
				gcpSKU("E2 Instance Core running in Japan", "h", "Commit1Yr", 3, tokyo),
				gcpSKU("N2 Custom Instance Core running in Japan", "h", "OnDemand", 4, tokyo),
				gcpSKU("N2D AMD Instance Core running in Japan", "h", "OnDemand", 5, tokyo),
				gcpSKU("C2D AMD Instance Core running in Japan", "h", "OnDemand", 6, tokyo),
				gcpSKU("C2D AMD Instance Core running in Japan", "h", "OnDemand", 7, tokyo),
				gcpSKU("C2D AMD Instance Ram running in Japan", "GiBy.h", "OnDemand", 7, tokyo),
			}})
		}
		return 200, jsonOf(obj{"skus": []obj{
			gcpSKU("E2 Instance Ram running in Japan", "GiBy.h", "OnDemand", 3_751_000, tokyo),
			gcpSKU("N2 Instance Core running in Japan", "h", "OnDemand", 40_550_000, tokyo),
			gcpSKU("N2 Instance Ram running in Japan", "GiBy.h", "OnDemand", 5_435_000, tokyo),
		}})
	})
	for _, c := range []struct {
		machine  string
		region   string
		cores    int64
		memoryGB int64
		shared   bool
		want     float64
		note     string
	}{
		{machine: "e2-micro", cores: 2, memoryGB: 1, shared: true, want: 0.010746},
		{machine: "e2-small", cores: 2, memoryGB: 2, shared: true, want: 0.021492},
		{machine: "e2-medium", cores: 2, memoryGB: 4, shared: true, want: 0.042984},
		{machine: "e2-standard-2", cores: 2, memoryGB: 8, want: 0.085968},
		{machine: "e2-standard-4", cores: 4, memoryGB: 16, want: 0.171936},
		{machine: "n2-standard-2", cores: 2, memoryGB: 8, want: 0.12458},
		{machine: "n2-standard-4", cores: 4, memoryGB: 16, want: 0.24916},
		{machine: "n2d-standard-2", cores: 2, memoryGB: 8, note: "no on-demand memory price for N2D machines in " + tokyo},
		{machine: "e2-medium", region: "mars-north1", cores: 2, memoryGB: 4, shared: true, note: "no on-demand core price for E2 machines in mars-north1"},
		{machine: "c2d-standard-2", cores: 2, memoryGB: 8, note: "more than one on-demand core price"},
		{machine: "g1-small", cores: 1, memoryGB: 2, shared: true, note: "no simple hourly price for g1-small"},
	} {
		region := c.region
		if region == "" {
			region = tokyo
		}
		p := g.price(t.Context(), protocol.CloudNodeSpec{Region: region, InstanceType: c.machine}, &compute.MachineType{GuestCpus: c.cores, MemoryMb: c.memoryGB * 1024, IsSharedCpu: c.shared})
		if p.Known != (c.note == "") || p.Hourly != c.want || !strings.Contains(p.Note, c.note) || (p.Known && p.Currency != "USD") {
			t.Errorf("%s in %s: %+v, want %v %s", c.machine, region, p, c.want, c.note)
		}
	}
	if len(fake.calls) != 2 {
		t.Errorf("the catalog of two pages was requested %d times", len(fake.calls))
	}
}

func TestGCPPriceCacheExpiresAndKeepsNoErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		status, answer := 403, `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"off","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED"}]}}`
		g, fake := gcpPricing(t, func(string) (int, string) { return status, answer })
		price := func() protocol.CloudPrice {
			return g.price(t.Context(), protocol.CloudNodeSpec{Region: tokyo, InstanceType: "e2-medium"}, &compute.MachineType{GuestCpus: 2, MemoryMb: 4096, IsSharedCpu: true})
		}
		if p := price(); p.Known || !strings.Contains(p.Note, "gcloud services enable cloudbilling.googleapis.com --project acme") {
			t.Fatalf("with the API off: %+v", p)
		}
		status, answer = 200, jsonOf(obj{"skus": []obj{gcpSKU("E2 Instance Core running in Japan", "h", "OnDemand", 20_000_000, tokyo), gcpSKU("E2 Instance Ram running in Japan", "GiBy.h", "OnDemand", 5_000_000, tokyo)}})
		if p := price(); !p.Known || p.Hourly != 0.04 {
			t.Fatalf("after the API was turned on: %+v", p)
		}
		calls := len(fake.calls)
		time.Sleep(gcpPriceTTL - time.Minute)
		if price(); len(fake.calls) != calls {
			t.Error("the cached catalog was requested again")
		}
		time.Sleep(2 * time.Minute)
		if price(); len(fake.calls) != calls+1 {
			t.Error("the old catalog was not replaced")
		}
	})
}

func TestGCPResolveImage(t *testing.T) {
	fake := &fakeCloud{t: t, handle: func(action string, _ *http.Request, _ string) (int, string) {
		image := func(name, arch string, disk int) (int, string) {
			return 200, jsonOf(obj{"name": name, "status": "READY", "architecture": arch, "diskSizeGb": strconv.Itoa(disk)})
		}
		switch _, path, _ := strings.Cut(action, "/projects/"); path {
		case "acme/global/images/family/kaji-go-amd64":
			return image("kaji-go-7", "X86_64", 20)
		case "shared/global/images/family/base":
			return image("base-3", "", 40)
		case "shared/global/images/base-2":
			return image("base-2", "X86_64", 80)
		case "acme/global/images/family/arm":
			return image("arm-1", "ARM64", 10)
		case "acme/global/images/family/new":
			return 200, `{"name":"new-1","status":"PENDING"}`
		}
		return 404, `{"error":{"code":404,"message":"not found"}}`
	}}
	service, err := compute.NewService(t.Context(), option.WithHTTPClient(&http.Client{Transport: fake}))
	if err != nil {
		t.Fatal(err)
	}
	g := gcpCloud{project: "acme", compute: service}
	for ref, want := range map[string]string{
		"kaji-go-amd64": "projects/acme/global/images/kaji-go-7",
		"projects/shared/global/images/family/base": "projects/shared/global/images/base-3",
		"projects/shared/global/images/base-2":      "error: at least 80 GB",
		"arm":                                       "error: is for arm64",
		"new":                                       "error: not ready",
		"missing":                                   "error: has no image or image family missing",
		"projects/shared":                           "error: is neither",
		"a/b":                                       "error: is neither",
	} {
		got, err := g.ResolveImage(t.Context(), protocol.CloudNodeSpec{InstanceType: "e2-medium", DiskGB: 40}, amd64, ref)
		if message, fails := strings.CutPrefix(want, "error: "); fails {
			if err == nil || !strings.Contains(err.Error(), message) {
				t.Errorf("%s: %q, %v; want an error with %q", ref, got, err, message)
			}
		} else if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", ref, got, err, want)
		}
	}
}

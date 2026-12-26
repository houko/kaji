//go:build !js

package cloud

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"google.golang.org/api/cloudbilling/v1"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
)

func BenchmarkCompleteSpec(b *testing.B) {
	e, err := lookup("aws")
	if err != nil {
		b.Fatal(err)
	}
	spec := protocol.CloudNodeSpec{
		Provider:      "aws",
		Region:        "us-west-2",
		Zone:          "us-west-2a",
		InstanceType:  "c7g.xlarge",
		Subnet:        "subnet-0a1b2c3d4e5f",
		SecurityGroup: "sg-0123456789abcdef",
		DiskGB:        100,
		IdleMinutes:   45,
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := e.complete(spec); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheckCredentials(b *testing.B) {
	e, err := lookup("azure")
	if err != nil {
		b.Fatal(err)
	}
	creds := map[string]string{
		"tenantId":       "11111111-2222-3333-4444-555555555555",
		"clientId":       "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"clientSecret":   "secret-value-xyz",
		"subscriptionId": "99999999-8888-7777-6666-555555555555",
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := e.checkCredentials(creds); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWrapBase64_64KB(b *testing.B) {
	data := strings.Repeat("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVowMTIzNDU2Nzg5", 1400) // ~67 KB
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for b.Loop() {
		out := wrap(data)
		if len(out) <= len(data) {
			b.Fatal("short")
		}
	}
}

func newBenchManager(n int) *Manager {
	w := newWorld()
	w.secrets[credentialsKey("aws")] = `{"accessKeyId":"a","secretAccessKey":"b"}`
	m := NewManager(Options{
		Store:    w,
		Secrets:  w,
		Hosts:    w,
		Dir:      "/tmp/unused",
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnChange: func() {},
	})
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range n {
		id := fmt.Sprintf("%012x", i)
		m.nodes[id] = &node{
			rec: store.CloudNodeRecord{
				Node: protocol.CloudNode{
					ID:        id,
					HostID:    hostID(id),
					Phase:     protocol.CloudNodeReady,
					CreatedAt: base.Add(time.Duration(n-i) * time.Minute),
					Spec:      protocol.CloudNodeSpec{Provider: "aws", Name: fmt.Sprintf("node-%03d", i)},
				},
			},
		}
	}
	return m
}

func BenchmarkManagerStatus_100Nodes(b *testing.B) {
	m := newBenchManager(100)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		st, err := m.Status()
		if err != nil || len(st.Nodes) != 100 {
			b.Fatalf("nodes=%d err=%v", len(st.Nodes), err)
		}
	}
}

func BenchmarkManagerOwnsHost_100Nodes(b *testing.B) {
	m := newBenchManager(100)
	hit := hostID(fmt.Sprintf("%012x", 99))
	miss := "ssh-box-1"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !m.OwnsHost(hit) || m.OwnsHost(miss) {
			b.Fatal("wrong")
		}
	}
}

type staticTransport struct {
	body string
}

func (t staticTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode:    http.StatusOK,
		Status:        "200 OK",
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(strings.NewReader(t.body)),
		ContentLength: int64(len(t.body)),
		Request:       r,
	}, nil
}

func BenchmarkGCPPriceScan_500SKUs(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"skus":[`)
	for i := range 500 {
		if i > 0 {
			sb.WriteByte(',')
		}
		if i == 250 {
			sb.WriteString(`{"description":"E2 Instance Core running in Iowa","category":{"usageType":"OnDemand"},"serviceRegions":["us-central1"],"pricingInfo":[{"pricingExpression":{"usageUnit":"h","tieredRates":[{"unitPrice":{"units":"0","nanos":21811000}}]}}]}`)
		} else if i == 450 {
			sb.WriteString(`{"description":"E2 Instance Ram running in Iowa","category":{"usageType":"OnDemand"},"serviceRegions":["us-central1"],"pricingInfo":[{"pricingExpression":{"usageUnit":"GiBy.h","tieredRates":[{"unitPrice":{"units":"0","nanos":2923000}}]}}]}`)
		} else {
			fmt.Fprintf(&sb, `{"description":"N2D AMD Instance Core running in Region %d","category":{"usageType":"OnDemand"},"serviceRegions":["europe-west4"],"pricingInfo":[{"pricingExpression":{"usageUnit":"h","tieredRates":[{"unitPrice":{"units":"0","nanos":31611000}}]}}]}`, i)
		}
	}
	sb.WriteString(`]}`)

	hc := &http.Client{Transport: staticTransport{body: sb.String()}}
	billingSvc, err := cloudbilling.NewService(b.Context(), option.WithHTTPClient(hc))
	if err != nil {
		b.Fatal(err)
	}
	g := gcpCloud{project: "acme", billing: billingSvc, prices: &gcpPrices{}}
	spec := protocol.CloudNodeSpec{Region: "us-central1", InstanceType: "e2-standard-4"}
	mt := &compute.MachineType{GuestCpus: 4, MemoryMb: 16384}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		g.prices.rates = nil // read the catalog again
		p := g.price(b.Context(), spec, mt)
		if !p.Known {
			b.Fatalf("price not known: %+v", p)
		}
	}
}

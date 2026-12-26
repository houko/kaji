//go:build !js

package daemoncmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestParseCloudPrice(t *testing.T) {
	for in, want := range map[string]string{
		"0.0832 USD": "0.0832 USD/h", "0.2 usd": "0.2 USD/h", " 1.5  CNY ": "1.5 CNY/h", "0 USD": "0 USD/h",
		"": "", "0.2": "", "USD": "", "-1 USD": "", "NaN USD": "", "Inf USD": "", "0.2 US": "", "0,2 USD": "",
	} {
		v, currency, err := parseCloudPrice("price", in)
		got := ""
		if err == nil {
			got = formatCloudPrice(protocol.CloudPrice{Known: true, Hourly: v, Currency: currency})
		}
		if got != want {
			t.Errorf("%q = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestAcceptsCloudPrice(t *testing.T) {
	known := protocol.CloudPrice{Known: true, Hourly: 0.2, Currency: "USD"}
	for _, tc := range []struct {
		name     string
		price    protocol.CloudPrice
		limited  bool
		limit    float64
		currency string
		unknown  bool
		want     bool
		err      string
	}{
		{name: "nothing accepted", price: known},
		{name: "at the limit", price: known, limited: true, limit: 0.2, currency: "USD", want: true},
		{name: "above the limit", price: known, limited: true, limit: 0.19, currency: "USD", err: "above --max-hourly"},
		{name: "another currency", price: known, limited: true, limit: 5, currency: "CNY", err: "is in USD"},
		{name: "a known price is not an unknown one", price: known, unknown: true},
		{name: "a limit says nothing about an unknown price", limited: true, limit: 5, currency: "USD"},
		{name: "unknown and accepted", unknown: true, want: true},
	} {
		got, err := acceptsCloudPrice(tc.price, tc.limited, tc.limit, tc.currency, tc.unknown)
		if got != tc.want || (err == nil) != (tc.err == "") || (err != nil && !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("%s: %v, %v", tc.name, got, err)
		}
	}
}

func TestCloudSpecFlags(t *testing.T) {
	for idle, want := range map[string]int{"": 0, "never": protocol.CloudIdleNever, "45m": 45, "2h": 120} {
		f := cloudSpecFlags{idle: idle}
		if req, err := f.request("aws"); err != nil || req.Spec.IdleMinutes != want || req.Spec.Provider != "aws" {
			t.Errorf("--idle %q: %+v, %v", idle, req.Spec, err)
		}
	}
	for _, idle := range []string{"90s", "0m", "-5m", "soon"} {
		f := cloudSpecFlags{idle: idle}
		if _, err := f.request("aws"); err == nil {
			t.Errorf("--idle %q was taken", idle)
		}
	}
	if _, err := (&cloudSpecFlags{setupFile: filepath.Join(t.TempDir(), "none.sh")}).request("aws"); err == nil {
		t.Error("a missing setup script was ignored")
	}
}

func TestReadCloudCredentials(t *testing.T) {
	aws := protocol.CloudProvider{ID: "aws", Fields: []protocol.CloudCredentialField{{Name: "accessKeyId", Env: "KAJI_TEST_CLOUD_ID"}, {Name: "secretAccessKey", Env: "KAJI_TEST_CLOUD_SECRET"}}}
	gcp := protocol.CloudProvider{ID: "gcp", Fields: []protocol.CloudCredentialField{{Name: "serviceAccount"}}}
	read := func(p protocol.CloudProvider, fromEnv bool, text string) (map[string]string, error) {
		path := filepath.Join(t.TempDir(), "in")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		return readCloudCredentials(p, fromEnv, in)
	}
	if got, err := read(aws, false, `{"accessKeyId":"id","secretAccessKey":"s3cret"}`+"\n"); err != nil || got["accessKeyId"] != "id" || got["secretAccessKey"] != "s3cret" {
		t.Errorf("JSON: %v, %v", got, err)
	}
	if got, err := read(gcp, false, "{\"type\":\"service_account\"}\n"); err != nil || got["serviceAccount"] != `{"type":"service_account"}` {
		t.Errorf("key file: %v, %v", got, err)
	}
	if _, err := read(aws, false, "s3cret"); err == nil || strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), "secretAccessKey") {
		t.Errorf("not JSON: %v", err)
	}
	t.Setenv("KAJI_TEST_CLOUD_ID", "id")
	t.Setenv("KAJI_TEST_CLOUD_SECRET", "")
	if _, err := read(aws, true, ""); err == nil || !strings.Contains(err.Error(), "KAJI_TEST_CLOUD_SECRET") {
		t.Errorf("a missing variable: %v", err)
	}
	t.Setenv("KAJI_TEST_CLOUD_SECRET", "s3cret")
	if got, err := read(aws, true, ""); err != nil || got["secretAccessKey"] != "s3cret" {
		t.Errorf("environment: %v, %v", got, err)
	}
}

func TestCloudBudgetLines(t *testing.T) {
	if got := budgetLine(&protocol.CloudBudget{SpentUSD: 1.234, HourlyUSD: 0.2, DailyUSD: 30, Images: 2, ImagesGB: 24}); !strings.Contains(got, "1.23 of 30 USD spent today") || !strings.Contains(got, "2 stored images of 24 GB") {
		t.Errorf("budget: %s", got)
	}
	if got := budgetLine(nil); !strings.Contains(got, "unknown") {
		t.Errorf("unreadable: %s", got)
	}
	for want, p := range map[string]protocol.CloudPoolStatus{
		"kaji cloud pool enable":                         {},
		"at most 3 USD per hour at aws":                  {Enabled: true, Provider: "aws", HourlyCapUSD: 3},
		"creates no node now: today's budget is used up": {Enabled: true, Blocked: "today's budget is used up"},
	} {
		if got := poolLine(p); !strings.Contains(got, want) {
			t.Errorf("pool: %s, want %q", got, want)
		}
	}
}

func TestCloudLayersFlag(t *testing.T) {
	req, err := (&cloudSpecFlags{layers: "python, go"}).request("")
	if err != nil || req.Spec.Layers != "go,python" {
		t.Fatalf("layers = %q, %v", req.Spec.Layers, err)
	}
	if _, err := (&cloudSpecFlags{layers: "emacs"}).request(""); err == nil {
		t.Fatal("an unknown layer was taken")
	}
}

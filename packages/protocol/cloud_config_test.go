package protocol

import (
	"math"
	"slices"
	"testing"
)

func TestValidateCloudConfig(t *testing.T) {
	usd := func(v float64) CloudProviderConfig { return CloudProviderConfig{DailyBudgetUSD: &v} }
	for name, c := range map[string]struct {
		id  string
		cfg CloudProviderConfig
		ok  bool
	}{
		"empty":             {"gcp", CloudProviderConfig{}, true},
		"zero budget":       {"aws", usd(0), true},
		"negative budget":   {"aws", usd(-1), false},
		"no number":         {"aws", usd(math.NaN()), false},
		"endless budget":    {"aws", usd(math.Inf(1)), false},
		"unknown provider":  {"gpc", CloudProviderConfig{}, false},
		"empty type":        {"gcp", CloudProviderConfig{AllowedTypes: []string{""}}, false},
		"layers":            {"gcp", CloudProviderConfig{Image: "base", Images: map[string]string{"base": "kaji-base"}}, true},
		"stock by name":     {"gcp", CloudProviderConfig{Image: CloudStockImage}, true},
		"missing layer":     {"gcp", CloudProviderConfig{Image: "cuda", Images: map[string]string{"base": "kaji-base"}}, false},
		"built-in layer":    {"gcp", CloudProviderConfig{Image: "go"}, true},
		"regional layer":    {"aws", CloudProviderConfig{Image: "cuda", Images: map[string]string{"cuda@ap-northeast-1": "ami-1"}}, true},
		"no region":         {"aws", CloudProviderConfig{Images: map[string]string{"go@": "ami-1"}}, false},
		"regional stock":    {"aws", CloudProviderConfig{Images: map[string]string{CloudStockImage + "@eu-west-1": "ami-1"}}, false},
		"no token":          {"aws", CloudProviderConfig{EveryAPIQuotaUSD: new(0.0)}, true},
		"negative quota":    {"aws", CloudProviderConfig{EveryAPIQuotaUSD: new(-1.0)}, false},
		"layer named stock": {"gcp", CloudProviderConfig{Images: map[string]string{CloudStockImage: "x"}}, false},
	} {
		if err := ValidateCloudConfig(map[string]CloudProviderConfig{c.id: c.cfg}); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	c := CloudProviderConfig{Images: map[string]string{"go": "kaji-go", "go@ap-northeast-1": "ami-1", "base": "kaji-base"}}
	if a, b := c.ImageFor("go", "ap-northeast-1"), c.ImageFor("go", "us-east-1"); a != "ami-1" || b != "kaji-go" {
		t.Errorf("regional image = %q, other region = %q", a, b)
	}
	if got := c.Layers(); !slices.Equal(got, []string{"base", "go"}) {
		t.Errorf("layers = %v", got)
	}
	if b := (CloudProviderConfig{}).DailyBudget(); b != DefaultCloudDailyBudgetUSD {
		t.Errorf("default budget = %v", b)
	}
	if b := usd(0).DailyBudget(); b != 0 {
		t.Errorf("a budget of 0 became %v", b)
	}
}

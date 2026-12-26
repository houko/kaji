package protocol

import (
	"math"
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
		"missing layer":     {"gcp", CloudProviderConfig{Image: "go", Images: map[string]string{"base": "kaji-base"}}, false},
		"layer named stock": {"gcp", CloudProviderConfig{Images: map[string]string{CloudStockImage: "x"}}, false},
	} {
		if err := ValidateCloudConfig(map[string]CloudProviderConfig{c.id: c.cfg}); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if b := (CloudProviderConfig{}).DailyBudget(); b != DefaultCloudDailyBudgetUSD {
		t.Errorf("default budget = %v", b)
	}
	if b := usd(0).DailyBudget(); b != 0 {
		t.Errorf("a budget of 0 became %v", b)
	}
}

package protocol

import (
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func readCloudPool(t *testing.T, doc string) CloudPoolConfig {
	t.Helper()
	var c CloudPoolConfig
	if err := yaml.Unmarshal([]byte(doc), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCloudPoolDefaults(t *testing.T) {
	p, settings, err := CloudPoolConfig{}.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Enabled || p.Provider != "aws" || p.Region != "ap-northeast-1" || p.DailyCapUSD != 30 || p.DailyAlertUSD != 20 || p.HourlyCapUSD != 3 || p.IdleDestroy != 30*time.Minute {
		t.Fatalf("defaults = %+v", p)
	}
	if len(p.Types) != 6 || p.Types["t3.large"] != 0.1088 || p.Types["c7i.xlarge"] != 0.2247 {
		t.Fatalf("types = %v", p.Types)
	}
	for _, s := range settings {
		if s.Source != SettingDefault {
			t.Errorf("%s comes from %s", s.Path, s.Source)
		}
	}
}

func TestCloudPoolOverrides(t *testing.T) {
	p, settings, err := readCloudPool(t, "enabled: true\ntypes: {t3.small: 0.03, m7i.large: 0.13}\ndaily_alert_usd: 0\nidle_destroy: 1h\n").Resolve(map[string]CloudProviderConfig{"aws": {DailyBudgetUSD: new(12.5), InstanceType: "m7i.large"}})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Enabled || p.DailyCapUSD != 12.5 || p.DailyAlertUSD != 0 || p.HourlyCapUSD != 3 || p.IdleDestroy != time.Hour || len(p.Types) != 2 || p.DefaultType != "m7i.large" {
		t.Fatalf("pool = %+v", p)
	}
	got := map[string]CloudPoolSetting{}
	for _, s := range settings {
		got[s.Path] = s
	}
	for key, want := range map[string][2]string{
		"cloud.aws.daily_budget_usd": {"12.5", SettingConfig},
		"cloud.aws.instance_type":    {"m7i.large", SettingConfig},
		"cloud.aws.region":           {"ap-northeast-1", SettingDefault},
		"cloud_pool.daily_alert_usd": {"0", SettingConfig}, // a zero is a choice, not a missing value
		"cloud_pool.hourly_cap_usd":  {"3", SettingDefault},
		"cloud_pool.types":           {"{t3.small: 0.03, m7i.large: 0.13}", SettingConfig},
		"cloud_pool.idle_destroy":    {"1h", SettingConfig},
	} {
		if got[key].Value != want[0] || got[key].Source != want[1] {
			t.Errorf("%s = %+v, want %v", key, got[key], want)
		}
	}
}

// TestCloudPoolTypesDecide: a usual machine type outside the pool's list does not stop the pool.
func TestCloudPoolTypesDecide(t *testing.T) {
	p, _, err := readCloudPool(t, "types: {t3.small: 0.03, m7i.large: 0.13}\n").Resolve(nil)
	if err != nil || p.DefaultType != "t3.small" {
		t.Fatalf("default type = %q, %v", p.DefaultType, err)
	}
}

func TestCloudPoolRefusesWhatItCannotUse(t *testing.T) {
	for doc, want := range map[string]string{
		"hourly_cap_usd: .nan":  "hourly_cap_usd",
		"types: {t3.small: 0}":  "price per hour",
		"idle_destroy: 1m":      "idle_destroy",
		"idle_destroy: soon":    "idle_destroy",
		"sessions_per_node: 0":  "sessions_per_node",
		"disk_gb: 5":            "disk_gb",
		"provider: gcp":         "aws only",
		"layers: [emacs]":       "setup script",
		"github: token":         "deploy_key or off",
		"everyapi_key_days: -1": "everyapi_key_days",
	} {
		if err := readCloudPool(t, doc).Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", doc, err, want)
		}
	}
}

// TestCloudPoolEmptyListIsAChoice: an empty list has to survive the way through the file, or it would turn back into the default.
func TestCloudPoolEmptyListIsAChoice(t *testing.T) {
	c := readCloudPool(t, "providers: []\n")
	b, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := readCloudPool(t, string(b)).Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Providers) != 0 || len(p.Layers) != 0 {
		t.Fatalf("pool = %+v", p)
	}
	if got := p.ImagesHourly(20) * hoursPerMonth; got < 0.99 || got > 1.01 {
		t.Fatalf("20 GB of images cost %v a month, want 1", got)
	}
}

func TestCloudLayersKeepOneOrder(t *testing.T) {
	if got := JoinCloudLayers([]string{"python", "go"}, nil, SplitCloudLayers("node,go")); got != "go,node,python" {
		t.Fatalf("layers = %q", got)
	}
	if got := SplitCloudLayers(JoinCloudLayers()); len(got) != 0 {
		t.Fatalf("no layers = %q", got)
	}
}

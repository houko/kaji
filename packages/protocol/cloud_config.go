package protocol

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// DefaultCloudDailyBudgetUSD is the daily budget of a cloud provider whose configuration names none. Every provider has its own; none is shared.
const DefaultCloudDailyBudgetUSD = 30

// CloudAnyType in AllowedTypes allows every machine type.
const CloudAnyType = "*"

// CloudStockImage names the provider's plain Ubuntu, whatever image is configured as the default.
const CloudStockImage = "ubuntu"

// The defaults of AWS, which the pool shares.
const (
	DefaultAWSRegion       = "ap-northeast-1"
	DefaultAWSInstanceType = "t3.large"
)

// CloudImageLayers are the image layers Kaji knows how to make: base has the agent CLIs and common tools, each of the others adds one language to it. A node gets their tools even where no image of them exists.
var CloudImageLayers = []string{"base", "go", "node", "rust", "python"}

// DefaultEveryAPIQuotaUSD is what a node's own EveryAPI token may spend unless the configuration says otherwise.
const DefaultEveryAPIQuotaUSD = 50

// CloudProjectConfig is the cloud section of a repository's kaji.yaml.
type CloudProjectConfig struct {
	// Image is the image layer that nodes for this repository start from.
	Image string `yaml:"image,omitempty"`
}

// CloudProviderIDs are the providers that DaemonConfig.Cloud can hold.
var CloudProviderIDs = []string{"aws", "gcp", "azure", "aliyun", "tencent", "volcengine"}

// CloudProviderConfig replaces a cloud provider's defaults and limits what the daemon may create there. An empty field keeps the built-in default.
type CloudProviderConfig struct {
	Region       string `yaml:"region,omitempty"`
	InstanceType string `yaml:"instance_type,omitempty"`
	// AllowedTypes are the machine types that may be created; CloudAnyType allows all.
	AllowedTypes []string `yaml:"allowed_types,omitempty"`
	// DailyBudgetUSD limits what the provider's machines may cost per UTC day. Zero creates nothing; without a value it is DefaultCloudDailyBudgetUSD.
	DailyBudgetUSD *float64 `yaml:"daily_budget_usd,omitempty"`
	// Images maps the name of an image layer, such as base or go, to the provider's image; {arch} in it becomes amd64 or arm64. A name with a region, such as go@ap-northeast-1, is for that region only and goes before the plain one.
	Images map[string]string `yaml:"images,omitempty"`
	// Image is the layer for nodes that name none and whose project names none; empty lets the daemon choose by the project's language.
	Image string `yaml:"image,omitempty"`
	// EveryAPIQuotaUSD limits what the EveryAPI token of each node may spend. Zero gives nodes no token; without a value it is DefaultEveryAPIQuotaUSD.
	EveryAPIQuotaUSD *float64 `yaml:"everyapi_quota_usd,omitempty"`
}

// DailyBudget is the budget with its default.
func (c CloudProviderConfig) DailyBudget() float64 {
	if c.DailyBudgetUSD == nil {
		return DefaultCloudDailyBudgetUSD
	}
	return *c.DailyBudgetUSD
}

// EveryAPIQuota is the limit of a node's EveryAPI token with its default.
func (c CloudProviderConfig) EveryAPIQuota() float64 {
	if c.EveryAPIQuotaUSD == nil {
		return DefaultEveryAPIQuotaUSD
	}
	return *c.EveryAPIQuotaUSD
}

// ImageFor returns the configured image of a layer in a region, or "".
func (c CloudProviderConfig) ImageFor(layer, region string) string {
	if image := c.Images[layer+"@"+region]; image != "" {
		return image
	}
	return c.Images[layer]
}

// Layers returns the names of the configured image layers, each once and sorted.
func (c CloudProviderConfig) Layers() []string {
	var out []string
	for name := range c.Images {
		name, _, _ = strings.Cut(name, "@")
		out = append(out, name)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ValidateCloudConfig checks DaemonConfig.Cloud.
func ValidateCloudConfig(cfg map[string]CloudProviderConfig) error {
	for id, c := range cfg {
		if !slices.Contains(CloudProviderIDs, id) {
			return fmt.Errorf("cloud.%s: unknown cloud provider; choose one of %s", id, strings.Join(CloudProviderIDs, ", "))
		}
		if b := c.DailyBudget(); !(b >= 0) || math.IsInf(b, 0) {
			return fmt.Errorf("cloud.%s.daily_budget_usd must be an amount in USD, or 0 to create nothing", id)
		}
		if q := c.EveryAPIQuota(); !(q >= 0) || math.IsInf(q, 0) {
			return fmt.Errorf("cloud.%s.everyapi_quota_usd must be an amount in USD, or 0 to give nodes no EveryAPI token", id)
		}
		if slices.Contains(c.AllowedTypes, "") {
			return fmt.Errorf("cloud.%s.allowed_types has an empty entry", id)
		}
		for name, image := range c.Images {
			layer, region, regional := strings.Cut(name, "@")
			if layer == "" || layer == CloudStockImage || image == "" {
				return fmt.Errorf("cloud.%s.images: every image needs a name other than %s and a value", id, CloudStockImage)
			}
			if regional && region == "" {
				return fmt.Errorf("cloud.%s.images: %q names no region", id, name)
			}
		}
		if c.Image != "" && c.Image != CloudStockImage && !slices.Contains(CloudImageLayers, c.Image) && !slices.Contains(c.Layers(), c.Image) {
			return fmt.Errorf("cloud.%s.image: there is no %q in cloud.%s.images", id, c.Image, id)
		}
	}
	return nil
}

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

// CloudAutoImage is the account's own image from deploy/node-image that has the most of a node's layers, or else CloudStockImage. Only AWS has it, where it is the default.
const CloudAutoImage = "auto"

// The defaults of AWS, which the pool shares.
const (
	DefaultAWSRegion       = "ap-northeast-1"
	DefaultAWSInstanceType = "t3.large"
)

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
	// Images maps the name of an image layer, such as base or go, to the provider's image; {arch} in it becomes amd64 or arm64.
	Images map[string]string `yaml:"images,omitempty"`
	// Image is the layer for nodes that name none; empty means CloudAutoImage at AWS and CloudStockImage elsewhere.
	Image string `yaml:"image,omitempty"`
}

// DailyBudget is the budget with its default.
func (c CloudProviderConfig) DailyBudget() float64 {
	if c.DailyBudgetUSD == nil {
		return DefaultCloudDailyBudgetUSD
	}
	return *c.DailyBudgetUSD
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
		if slices.Contains(c.AllowedTypes, "") {
			return fmt.Errorf("cloud.%s.allowed_types has an empty entry", id)
		}
		for name, image := range c.Images {
			if name == "" || name == CloudStockImage || name == CloudAutoImage || image == "" {
				return fmt.Errorf("cloud.%s.images: every image needs a name other than %s and %s, and a value", id, CloudStockImage, CloudAutoImage)
			}
		}
		if c.Image != "" && c.Image != CloudStockImage && !(id == "aws" && c.Image == CloudAutoImage) && c.Images[c.Image] == "" {
			return fmt.Errorf("cloud.%s.image: there is no %q in cloud.%s.images", id, c.Image, id)
		}
	}
	return nil
}

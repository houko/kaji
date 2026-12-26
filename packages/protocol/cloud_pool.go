package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CloudPoolConfig lets the daemon create and destroy cloud nodes by itself, within a list of machine types and a budget that the user approves once. The region, the usual machine type, the daily budget and the images are those of its provider in DaemonConfig.Cloud. A setting that is left out takes its default, so config.yaml holds only what differs. All amounts are US dollars.
type CloudPoolConfig struct {
	// Enabled is the approval of the types and the budget. Without it every node needs an approval of its own.
	Enabled  bool   `yaml:"enabled,omitempty"`
	Provider string `yaml:"provider,omitempty"`
	// Types are the machine types that may be created, with their price per hour. A list here replaces the default one.
	Types  map[string]float64 `yaml:"types,omitempty"`
	DiskGB *int               `yaml:"disk_gb,omitempty"`
	// DiskGBMonthUSD and AddressHourUSD are what a node costs on top of its type: its disk, per GB and month, and its public address, per hour.
	DiskGBMonthUSD *float64 `yaml:"disk_gb_month_usd,omitempty"`
	AddressHourUSD *float64 `yaml:"address_hour_usd,omitempty"`
	// DailyAlertUSD is reported once a day when it is passed; 0 reports nothing.
	DailyAlertUSD *float64 `yaml:"daily_alert_usd,omitempty"`
	// HourlyCapUSD bounds what the running nodes cost together per hour.
	HourlyCapUSD *float64 `yaml:"hourly_cap_usd,omitempty"`
	// IdleDestroy is how long a node may be without work, such as 30m.
	IdleDestroy string `yaml:"idle_destroy,omitempty"`
	// SessionsPerNode is how much waiting work one new node is created for.
	SessionsPerNode *int `yaml:"sessions_per_node,omitempty"`
	// SnapshotGBMonthUSD is what storing the images costs, per GB and month, which counts against the budget.
	SnapshotGBMonthUSD *float64 `yaml:"snapshot_gb_month_usd,omitempty"`
	// Layers are the toolchains every node gets, besides the base tools and the layers of the project it is created for.
	Layers *[]string `yaml:"layers,omitempty"`
	// Providers are the agent providers a node is meant for. It takes work once at least one is ready, and only for those that are.
	Providers *[]string `yaml:"providers,omitempty"`
	// Projects are repositories every node clones, besides the one of the work it is created for.
	Projects *[]string `yaml:"projects,omitempty"`
	// EveryAPIKeyDays is how long the EveryAPI key that each node gets for itself is valid; it is revoked with the node. 0 gives nodes no key.
	EveryAPIKeyDays *int `yaml:"everyapi_key_days,omitempty"`
	// GitHub is deploy_key, which gives each node a key of its own for each of its repositories, or off.
	GitHub string `yaml:"github,omitempty"`
	// SetupFile is a shell script on the daemon's computer that runs on every new node after its tools are installed.
	SetupFile string `yaml:"setup_file,omitempty"`
}

// Values of cloud_pool.github.
const (
	CloudGitHubDeployKey = "deploy_key"
	CloudGitHubOff       = "off"
)

// CloudLayers are the toolchains a node can have on top of the base tools, which are the agent CLIs, GitHub's CLI and what builds need everywhere.
var CloudLayers = []string{"go", "node", "rust", "python"}

// CheckCloudLayers rejects a layer that does not exist.
func CheckCloudLayers(layers []string) error {
	for _, l := range layers {
		if !slices.Contains(CloudLayers, l) {
			return fmt.Errorf("there is no layer %q; choose from %s, and install anything else with a setup script", l, strings.Join(CloudLayers, ", "))
		}
	}
	return nil
}

// JoinCloudLayers merges lists of layers into the form of CloudNodeSpec.Layers, in the order of CloudLayers.
func JoinCloudLayers(lists ...[]string) string {
	var out []string
	for _, l := range CloudLayers {
		if slices.ContainsFunc(lists, func(list []string) bool { return slices.Contains(list, l) }) {
			out = append(out, l)
		}
	}
	return strings.Join(out, ",")
}

// SplitCloudLayers is the reverse of JoinCloudLayers.
func SplitCloudLayers(layers string) []string {
	return strings.FieldsFunc(layers, func(r rune) bool { return r == ',' })
}

// CloudPool holds the settings in force.
type CloudPool struct {
	Enabled  bool
	Provider string
	// Region, DefaultType and DailyCapUSD come from the provider's configuration.
	Region             string
	Types              map[string]float64
	DefaultType        string
	DiskGB             int
	DiskGBMonthUSD     float64
	AddressHourUSD     float64
	DailyCapUSD        float64
	DailyAlertUSD      float64
	HourlyCapUSD       float64
	IdleDestroy        time.Duration
	SessionsPerNode    int
	SnapshotGBMonthUSD float64
	Layers             []string
	Providers          []string
	Projects           []string
	EveryAPIKeyDays    int
	GitHub             string
	SetupFile          string
}

// Where a setting in force comes from.
const (
	SettingDefault = "default"
	SettingConfig  = "config.yaml"
)

// CloudPoolSetting is one setting in force. Path is its key for `kaji daemon config set`.
type CloudPoolSetting struct {
	Path   string `json:"path"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

// defaultCloudPool is AWS Tokyo with its on-demand prices for Linux of December 2026.
func defaultCloudPool() CloudPool {
	return CloudPool{
		Provider: "aws", Region: DefaultAWSRegion, DefaultType: DefaultAWSInstanceType,
		Types: map[string]float64{
			"t3.small": 0.0272, "t3.medium": 0.0544, "t3.large": 0.1088, "t3.xlarge": 0.2176,
			"c7i.large": 0.11235, "c7i.xlarge": 0.2247,
		},
		DiskGB: 40, DiskGBMonthUSD: 0.096, AddressHourUSD: 0.005,
		DailyAlertUSD: 20, HourlyCapUSD: 3,
		IdleDestroy: 30 * time.Minute, SessionsPerNode: 2,
		SnapshotGBMonthUSD: 0.05,
		Providers:          []string{EveryAPIClaudeProviderID, EveryAPICodexProviderID, EveryAPIAntigravityProviderID},
		EveryAPIKeyDays:    30, GitHub: CloudGitHubDeployKey,
	}
}

// hoursPerMonth is what providers divide a monthly price by.
const hoursPerMonth = 730

// DiskHourly is what a disk costs per hour, whether its machine runs or not.
func (p CloudPool) DiskHourly(gb int) float64 { return float64(gb) * p.DiskGBMonthUSD / hoursPerMonth }

// ImagesHourly is what storing gb of images costs per hour.
func (p CloudPool) ImagesHourly(gb int) float64 {
	return float64(gb) * p.SnapshotGBMonthUSD / hoursPerMonth
}

// Resolve fills in the defaults and tells where each setting comes from. clouds is DaemonConfig.Cloud.
func (c CloudPoolConfig) Resolve(clouds map[string]CloudProviderConfig) (CloudPool, []CloudPoolSetting, error) {
	p := defaultCloudPool()
	p.Enabled = c.Enabled
	var settings []CloudPoolSetting
	var err error
	from := func(path string, set bool, value string) {
		source := SettingDefault
		if set {
			source = SettingConfig
		}
		settings = append(settings, CloudPoolSetting{Path: path, Value: value, Source: source})
	}
	add := func(key string, set bool, value string) { from("cloud_pool."+key, set, value) }
	add("enabled", c.Enabled, strconv.FormatBool(c.Enabled))
	text := func(key, set string, into *string) {
		*into = cmp.Or(set, *into)
		add(key, set != "", *into)
	}
	text("provider", c.Provider, &p.Provider)
	if p.Provider != "aws" {
		err = errors.New("cloud_pool.provider: the pool works with aws only; create nodes elsewhere with `kaji cloud create`")
	}
	cloud := clouds[p.Provider]
	p.Region, p.DefaultType, p.DailyCapUSD = cmp.Or(cloud.Region, p.Region), cmp.Or(cloud.InstanceType, p.DefaultType), cloud.DailyBudget()
	if len(c.Types) > 0 {
		p.Types = c.Types
	}
	names := slices.SortedFunc(maps.Keys(p.Types), func(a, b string) int {
		return cmp.Or(cmp.Compare(p.Types[a], p.Types[b]), strings.Compare(a, b))
	})
	prices := make([]string, len(names))
	for i, name := range names {
		price := p.Types[name]
		prices[i] = name + ": " + FormatUSD(price)
		if name == "" || !(price > 0) || math.IsInf(price, 0) {
			err = errors.Join(err, fmt.Errorf("cloud_pool.types: %q needs its price per hour in US dollars", name))
		}
	}
	add("types", len(c.Types) > 0, "{"+strings.Join(prices, ", ")+"}")
	if _, ok := p.Types[p.DefaultType]; !ok {
		p.DefaultType = names[0] // the cheapest that the pool may create
	}
	from("cloud."+p.Provider+".region", cloud.Region != "", p.Region)
	from("cloud."+p.Provider+".instance_type", cloud.InstanceType == p.DefaultType, p.DefaultType)
	from("cloud."+p.Provider+".daily_budget_usd", cloud.DailyBudgetUSD != nil, FormatUSD(p.DailyCapUSD))
	from("cloud."+p.Provider+".image", cloud.Image != "", cmp.Or(cloud.Image, CloudAutoImage))
	count := func(key string, set *int, into *int, least int) {
		if set != nil {
			*into = *set
		}
		add(key, set != nil, strconv.Itoa(*into))
		if *into < least {
			err = errors.Join(err, fmt.Errorf("cloud_pool.%s must be at least %d", key, least))
		}
	}
	amount := func(key string, set *float64, into *float64) {
		if set != nil {
			*into = *set
		}
		add(key, set != nil, FormatUSD(*into))
		if !(*into >= 0) || math.IsInf(*into, 0) {
			err = errors.Join(err, fmt.Errorf("cloud_pool.%s must be an amount in US dollars", key))
		}
	}
	count("disk_gb", c.DiskGB, &p.DiskGB, 20)
	amount("disk_gb_month_usd", c.DiskGBMonthUSD, &p.DiskGBMonthUSD)
	amount("address_hour_usd", c.AddressHourUSD, &p.AddressHourUSD)
	amount("daily_alert_usd", c.DailyAlertUSD, &p.DailyAlertUSD)
	amount("hourly_cap_usd", c.HourlyCapUSD, &p.HourlyCapUSD)
	idle := cmp.Or(c.IdleDestroy, "30m")
	d, idleErr := ParseDuration(idle)
	if idleErr == nil && (d < 5*time.Minute || d%time.Minute != 0) {
		idleErr = errors.New("it takes whole minutes, at least 5m")
	}
	if idleErr != nil {
		err = errors.Join(err, fmt.Errorf("cloud_pool.idle_destroy: %w", idleErr))
	}
	p.IdleDestroy = d
	add("idle_destroy", c.IdleDestroy != "", idle)
	count("sessions_per_node", c.SessionsPerNode, &p.SessionsPerNode, 1)
	amount("snapshot_gb_month_usd", c.SnapshotGBMonthUSD, &p.SnapshotGBMonthUSD)
	list := func(key string, set *[]string, into *[]string) {
		if set != nil {
			*into = *set
		}
		add(key, set != nil, cmp.Or(strings.Join(*into, ", "), "none"))
		if slices.Contains(*into, "") {
			err = errors.Join(err, fmt.Errorf("cloud_pool.%s has an empty entry", key))
		}
	}
	list("layers", c.Layers, &p.Layers)
	if layerErr := CheckCloudLayers(p.Layers); layerErr != nil {
		err = errors.Join(err, fmt.Errorf("cloud_pool.layers: %w", layerErr))
	}
	list("providers", c.Providers, &p.Providers)
	list("projects", c.Projects, &p.Projects)
	count("everyapi_key_days", c.EveryAPIKeyDays, &p.EveryAPIKeyDays, 0)
	text("github", c.GitHub, &p.GitHub)
	if p.GitHub != CloudGitHubDeployKey && p.GitHub != CloudGitHubOff {
		err = errors.Join(err, fmt.Errorf("cloud_pool.github must be %s or %s", CloudGitHubDeployKey, CloudGitHubOff))
	}
	text("setup_file", c.SetupFile, &p.SetupFile)
	return p, settings, err
}

// Validate rejects settings the pool cannot run with.
func (c CloudPoolConfig) Validate() error {
	_, _, err := c.Resolve(nil)
	return err
}

// FormatUSD writes an amount without the noise of its binary form.
func FormatUSD(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
}

// CloudPoolStatus tells whether the daemon creates nodes by itself. What they cost is in the budget of their provider.
type CloudPoolStatus struct {
	Enabled       bool    `json:"enabled"`
	Provider      string  `json:"provider"`
	DailyAlertUSD float64 `json:"dailyAlertUsd"`
	HourlyCapUSD  float64 `json:"hourlyCapUsd"`
	// Blocked is why no node would be created for waiting work now, and what to do about it.
	Blocked  string             `json:"blocked,omitempty"`
	Settings []CloudPoolSetting `json:"settings"`
}

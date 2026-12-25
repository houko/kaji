//go:build !js

// Package cloud creates machines in public clouds that run a kaji daemon and join the connected hosts, and destroys them when they are idle.
package cloud

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// nodeTag marks every resource of a node with its ID. A provider looks machines up by it and never touches one without it.
const nodeTag = "kaji-node"

// Request is one machine as a provider sees it. Repeating it unchanged must not create a second machine.
type Request struct {
	NodeID string
	Spec   protocol.CloudNodeSpec
	Arch   string
	Image  string
	// UserData is the cloud-init document, PublicKey the SSH key in it.
	UserData  string
	PublicKey string
}

// resourceName is the name of a node's resources; every provider accepts lower case letters, digits and dashes.
func (r Request) resourceName() string { return "kaji-node-" + r.NodeID }

// Offer is what a provider asks for a machine, with the choices it made for fields the user left empty.
type Offer struct {
	Spec  protocol.CloudNodeSpec
	Arch  string // amd64 or arm64
	Image string
	Price protocol.CloudPrice
}

// Machine is a machine that exists at a provider.
type Machine struct {
	// Address is the public address, empty until there is one.
	Address string
	// Failure is why the provider gave up on the machine.
	Failure string
}

// Provider is one cloud with the credentials of one account.
type Provider interface {
	// Offer resolves and prices a machine; it creates nothing. A price it cannot find out is part of the offer, not an error.
	Offer(ctx context.Context, spec protocol.CloudNodeSpec) (Offer, error)
	// Create requests the machine and is safe to repeat.
	Create(ctx context.Context, r Request) error
	// Find returns the machine, or nil when the provider lists none.
	Find(ctx context.Context, r Request) (*Machine, error)
	// Destroy deletes the machine and everything created for it alone; it succeeds when nothing is left to delete.
	Destroy(ctx context.Context, r Request) error
}

// Opener connects to a provider with an account's credentials.
type Opener func(provider string, credentials map[string]string) (Provider, error)

const (
	arm64 = "arm64"
	amd64 = "amd64"
)

type catalogEntry struct {
	protocol.CloudProvider
	open func(credentials map[string]string, hc *http.Client) (Provider, error)
}

var catalog = []catalogEntry{
	{open: newAWS, CloudProvider: protocol.CloudProvider{ID: "aws", Name: "AWS", Region: "us-east-1", InstanceType: "t3.large", Fields: []protocol.CloudCredentialField{
		{Name: "accessKeyId", Label: "Access key ID", Env: "AWS_ACCESS_KEY_ID"},
		{Name: "secretAccessKey", Label: "Secret access key", Env: "AWS_SECRET_ACCESS_KEY"},
	}}},
	{open: newGCP, CloudProvider: protocol.CloudProvider{ID: "gcp", Name: "Google Cloud", Region: "us-central1", InstanceType: "e2-standard-2", Fields: []protocol.CloudCredentialField{
		{Name: "serviceAccount", Label: "Service account key (JSON)", Env: "GOOGLE_CREDENTIALS"},
	}}},
	{open: newAzure, CloudProvider: protocol.CloudProvider{ID: "azure", Name: "Azure", Region: "eastus", InstanceType: "Standard_D2s_v5", Fields: []protocol.CloudCredentialField{
		{Name: "tenantId", Label: "Tenant ID", Env: "AZURE_TENANT_ID"},
		{Name: "clientId", Label: "Client ID", Env: "AZURE_CLIENT_ID"},
		{Name: "clientSecret", Label: "Client secret", Env: "AZURE_CLIENT_SECRET"},
		{Name: "subscriptionId", Label: "Subscription ID", Env: "AZURE_SUBSCRIPTION_ID"},
	}}},
	{open: newAliyun, CloudProvider: protocol.CloudProvider{ID: "aliyun", Name: "Alibaba Cloud", Region: "cn-hangzhou", InstanceType: "ecs.g7.large", Requires: []string{"subnet", "securityGroup"}, Fields: []protocol.CloudCredentialField{
		{Name: "accessKeyId", Label: "AccessKey ID", Env: "ALIBABA_CLOUD_ACCESS_KEY_ID"},
		{Name: "accessKeySecret", Label: "AccessKey secret", Env: "ALIBABA_CLOUD_ACCESS_KEY_SECRET"},
	}}},
	{open: newTencent, CloudProvider: protocol.CloudProvider{ID: "tencent", Name: "Tencent Cloud", Region: "ap-guangzhou", InstanceType: "S5.MEDIUM8", Requires: []string{"securityGroup"}, Fields: []protocol.CloudCredentialField{
		{Name: "secretId", Label: "SecretId", Env: "TENCENTCLOUD_SECRET_ID"},
		{Name: "secretKey", Label: "SecretKey", Env: "TENCENTCLOUD_SECRET_KEY"},
	}}},
	{open: newVolcengine, CloudProvider: protocol.CloudProvider{ID: "volcengine", Name: "Volcengine", Region: "cn-beijing", InstanceType: "ecs.g3i.large", Requires: []string{"subnet", "securityGroup"}, Fields: []protocol.CloudCredentialField{
		{Name: "accessKeyId", Label: "Access key ID", Env: "VOLCENGINE_ACCESS_KEY"},
		{Name: "secretAccessKey", Label: "Secret access key", Env: "VOLCENGINE_SECRET_KEY"},
	}}},
}

func lookup(provider string) (catalogEntry, error) {
	for _, e := range catalog {
		if e.ID == provider {
			return e, nil
		}
	}
	ids := make([]string, len(catalog))
	for i, e := range catalog {
		ids[i] = e.ID
	}
	return catalogEntry{}, fmt.Errorf("unknown cloud provider %q; choose one of %s", provider, strings.Join(ids, ", "))
}

// Open connects to a provider's real API.
func Open(provider string, credentials map[string]string) (Provider, error) {
	e, err := lookup(provider)
	if err != nil {
		return nil, err
	}
	return e.open(credentials, &http.Client{Timeout: time.Minute})
}

// checkCredentials keeps the known fields and reports missing ones.
func (e catalogEntry) checkCredentials(in map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(e.Fields))
	for _, f := range e.Fields {
		v := strings.TrimSpace(in[f.Name])
		if v == "" {
			return nil, fmt.Errorf("%s needs %s (%s)", e.Name, f.Label, f.Name)
		}
		out[f.Name] = v
	}
	for name := range in {
		if !slices.ContainsFunc(e.Fields, func(f protocol.CloudCredentialField) bool { return f.Name == name }) {
			return nil, fmt.Errorf("%s has no credential field %q", e.Name, name)
		}
	}
	return out, nil
}

const (
	defaultDiskGB      = 40
	minDiskGB          = 20
	maxDiskGB          = 2000
	defaultIdleMinutes = 30
	minIdleMinutes     = 5
)

// complete fills a spec with the provider's defaults and checks what does not depend on the provider's answers.
func (e catalogEntry) complete(s protocol.CloudNodeSpec) (protocol.CloudNodeSpec, error) {
	if s.Region == "" {
		s.Region = e.Region
	}
	if s.InstanceType == "" {
		s.InstanceType = e.InstanceType
	}
	// Region and names become part of host names, URLs and filters.
	for label, v := range map[string]string{"region": s.Region, "zone": s.Zone, "instance type": s.InstanceType, "subnet": s.Subnet, "security group": s.SecurityGroup} {
		if strings.Trim(strings.ToLower(v), "abcdefghijklmnopqrstuvwxyz0123456789-_./") != "" {
			return s, fmt.Errorf("invalid %s %q", label, v)
		}
	}
	if strings.ContainsAny(s.Region+s.Zone+s.InstanceType, "/") || strings.Contains(s.Region, ".") {
		return s, errors.New("invalid region, zone or instance type")
	}
	switch {
	case s.DiskGB == 0:
		s.DiskGB = defaultDiskGB
	case s.DiskGB < minDiskGB || s.DiskGB > maxDiskGB:
		return s, fmt.Errorf("the disk must have %d to %d GB", minDiskGB, maxDiskGB)
	}
	switch {
	case s.IdleMinutes == 0:
		s.IdleMinutes = defaultIdleMinutes
	case s.IdleMinutes != protocol.CloudIdleNever && s.IdleMinutes < minIdleMinutes:
		return s, fmt.Errorf("the idle time must be at least %d minutes", minIdleMinutes)
	}
	if slices.Contains(e.Requires, "subnet") && s.Subnet == "" {
		return s, fmt.Errorf("%s needs a subnet of your account; its machines get a public address", e.Name)
	}
	if slices.Contains(e.Requires, "securityGroup") && s.SecurityGroup == "" {
		return s, fmt.Errorf("%s needs a security group of your account that allows TCP port 22 from this machine", e.Name)
	}
	return s, nil
}

func unknownPrice(reason string, err error) protocol.CloudPrice {
	if err != nil {
		reason += ": " + err.Error()
	}
	return protocol.CloudPrice{Note: reason}
}

// ubuntuArch maps the architecture names providers use.
func ubuntuArch(name string) string {
	switch strings.ToLower(name) {
	case "arm64", "arm", "aarch64":
		return arm64
	}
	return amd64
}

//go:build !js

package cloud

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/cloudbilling/v1"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

// gcpComputeService is Compute Engine in the Cloud Billing catalog.
const gcpComputeService = "services/6F81-5844-456A"

type gcpCloud struct {
	project string
	compute *compute.Service
	billing *cloudbilling.APIService
}

func newGCP(c map[string]string, hc *http.Client) (Provider, error) {
	key := []byte(c["serviceAccount"])
	var account struct {
		ProjectID string `json:"project_id"`
	}
	// JWTConfigFromJSON takes service account keys only; other credential files can name commands and URLs to call.
	conf, err := google.JWTConfigFromJSON(key, compute.ComputeScope, cloudbilling.CloudBillingReadonlyScope)
	if err != nil {
		return nil, errors.New("the Google Cloud credentials are not a service account key")
	}
	if err := json.Unmarshal(key, &account); err != nil || account.ProjectID == "" {
		return nil, errors.New("the service account key names no project")
	}
	authorized := option.WithHTTPClient(conf.Client(context.WithValue(context.Background(), oauth2.HTTPClient, hc)))
	g := gcpCloud{project: account.ProjectID}
	if g.compute, err = compute.NewService(context.Background(), authorized); err != nil {
		return nil, err
	}
	if g.billing, err = cloudbilling.NewService(context.Background(), authorized); err != nil {
		return nil, err
	}
	return g, nil
}

func (g gcpCloud) Offer(ctx context.Context, s protocol.CloudNodeSpec) (Offer, error) {
	types := map[string]*compute.MachineType{}
	err := g.compute.MachineTypes.AggregatedList(g.project).Filter(fmt.Sprintf("name = %q", s.InstanceType)).Pages(ctx, func(page *compute.MachineTypeAggregatedList) error {
		for scope, list := range page.Items {
			zone := strings.TrimPrefix(scope, "zones/")
			if !strings.HasPrefix(zone, s.Region+"-") || (s.Zone != "" && zone != s.Zone) {
				continue
			}
			for _, t := range list.MachineTypes {
				if t.Name == s.InstanceType {
					types[zone] = t
				}
			}
		}
		return nil
	})
	if err != nil {
		return Offer{}, err
	}
	if len(types) == 0 {
		return Offer{}, fmt.Errorf("%s has no machine type %s", cmp.Or(s.Zone, s.Region), s.InstanceType)
	}
	s.Zone = slices.Min(slices.Collect(maps.Keys(types)))
	arch := ubuntuArch(types[s.Zone].Architecture)
	return Offer{Spec: s, Arch: arch, Image: "projects/ubuntu-os-cloud/global/images/family/ubuntu-2404-lts-" + arch, Price: g.price(ctx, s, types[s.Zone])}, nil
}

var gcpPriced = regexp.MustCompile(`^([a-z]+[0-9]+[a-z]?)-(standard|highmem|highcpu)-[0-9]+$`)

// price adds up the catalog's prices for one core and one GiB of memory of the machine family; the catalog has no price per machine type.
func (g gcpCloud) price(ctx context.Context, s protocol.CloudNodeSpec, t *compute.MachineType) protocol.CloudPrice {
	family := gcpPriced.FindStringSubmatch(s.InstanceType)
	if family == nil || t.IsSharedCpu {
		return unknownPrice("Google Cloud publishes no simple hourly price for this machine type", nil)
	}
	sku := regexp.MustCompile(`^` + strings.ToUpper(family[1]) + `(?: AMD| Arm| Predefined)? Instance (Core|Ram) running in `)
	prices := map[string][]float64{}
	err := g.billing.Services.Skus.List(gcpComputeService).CurrencyCode("USD").PageSize(5000).Pages(ctx, func(page *cloudbilling.ListSkusResponse) error {
		for _, k := range page.Skus {
			m := sku.FindStringSubmatch(k.Description)
			if m == nil || k.Category == nil || k.Category.UsageType != "OnDemand" || !slices.Contains(k.ServiceRegions, s.Region) || len(k.PricingInfo) == 0 {
				continue
			}
			e := k.PricingInfo[len(k.PricingInfo)-1].PricingExpression
			unit := map[string]string{"Core": "h", "Ram": "GiBy.h"}[m[1]]
			if e == nil || e.UsageUnit != unit || len(e.TieredRates) == 0 || e.TieredRates[len(e.TieredRates)-1].UnitPrice == nil {
				continue
			}
			p := e.TieredRates[len(e.TieredRates)-1].UnitPrice
			if v := float64(p.Units) + float64(p.Nanos)/1e9; !slices.Contains(prices[m[1]], v) {
				prices[m[1]] = append(prices[m[1]], v)
			}
		}
		return nil
	})
	if err != nil {
		return unknownPrice("the Google Cloud price catalog could not be read", err)
	}
	if len(prices["Core"]) != 1 || len(prices["Ram"]) != 1 {
		return unknownPrice("the Google Cloud price catalog has no single price for this machine type", nil)
	}
	return protocol.CloudPrice{Known: true, Hourly: prices["Core"][0]*float64(t.GuestCpus) + prices["Ram"][0]*float64(t.MemoryMb)/1024, Currency: "USD",
		Note: "on-demand cores and memory; disk, public address and traffic cost extra"}
}

// gcpDisk is a disk type the machine family can boot from; the newest families take only Hyperdisk.
func gcpDisk(machineType string) string {
	for _, family := range []string{"c4", "n4", "m4", "x4"} {
		if strings.HasPrefix(machineType, family) {
			return "hyperdisk-balanced"
		}
	}
	return "pd-balanced"
}

func (g gcpCloud) Create(ctx context.Context, r Request) error {
	zone := "zones/" + r.Spec.Zone
	network := &compute.NetworkInterface{AccessConfigs: []*compute.AccessConfig{{Type: "ONE_TO_ONE_NAT", Name: "External NAT"}}}
	if r.Spec.Subnet == "" {
		network.Network = "global/networks/default"
	} else {
		network.Subnetwork = "regions/" + r.Spec.Region + "/subnetworks/" + r.Spec.Subnet
	}
	in := &compute.Instance{
		Name: r.resourceName(), Description: r.Spec.Name, MachineType: zone + "/machineTypes/" + r.Spec.InstanceType,
		Labels:            map[string]string{nodeTag: r.NodeID},
		NetworkInterfaces: []*compute.NetworkInterface{network},
		Disks: []*compute.AttachedDisk{{Boot: true, AutoDelete: true, InitializeParams: &compute.AttachedDiskInitializeParams{
			SourceImage: r.Image, DiskSizeGb: int64(r.Spec.DiskGB), DiskType: zone + "/diskTypes/" + gcpDisk(r.Spec.InstanceType),
		}}},
		Metadata: &compute.Metadata{Items: []*compute.MetadataItems{
			{Key: "user-data", Value: &r.UserData},
			{Key: "block-project-ssh-keys", Value: new("true")},
		}},
	}
	if r.Spec.SecurityGroup != "" {
		// Firewall rules of a VPC network select machines by network tag.
		in.Tags = &compute.Tags{Items: []string{r.Spec.SecurityGroup}}
	}
	op, err := g.compute.Instances.Insert(g.project, r.Spec.Zone, in).Context(ctx).Do()
	if gcpStatus(err) == http.StatusConflict {
		return nil // the name belongs to this node alone, so an earlier attempt made it
	}
	if err != nil {
		return err
	}
	// A zone without capacity accepts the request and fails the operation.
	for op.Status != "DONE" {
		if op, err = g.compute.ZoneOperations.Wait(g.project, r.Spec.Zone, op.Name).Context(ctx).Do(); err != nil {
			return err
		}
	}
	if op.Error != nil && len(op.Error.Errors) > 0 {
		return errors.New(cmp.Or(op.Error.Errors[0].Message, op.Error.Errors[0].Code))
	}
	return nil
}

func gcpStatus(err error) int {
	var api *googleapi.Error
	if errors.As(err, &api) {
		return api.Code
	}
	return 0
}

func (g gcpCloud) Find(ctx context.Context, r Request) (*Machine, error) {
	i, err := g.compute.Instances.Get(g.project, r.Spec.Zone, r.resourceName()).Context(ctx).Do()
	if gcpStatus(err) == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if i.Labels[nodeTag] != r.NodeID {
		return nil, nil
	}
	m := &Machine{}
	for _, n := range i.NetworkInterfaces {
		for _, a := range n.AccessConfigs {
			m.Address = cmp.Or(m.Address, a.NatIP)
		}
	}
	return m, nil
}

func (g gcpCloud) Destroy(ctx context.Context, r Request) error {
	m, err := g.Find(ctx, r)
	if err != nil || m == nil {
		return err
	}
	_, err = g.compute.Instances.Delete(g.project, r.Spec.Zone, r.resourceName()).Context(ctx).Do()
	if gcpStatus(err) == http.StatusNotFound {
		return nil
	}
	return err
}

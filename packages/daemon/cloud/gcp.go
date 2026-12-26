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
	prices  *gcpPrices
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
	g := gcpCloud{project: account.ProjectID, prices: &gcpPriceCache}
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

// parseGCPMachineFamily matches ^([a-z]+[0-9]+[a-z]?)-(standard|highmem|highcpu)-[0-9]+$
// and returns the uppercased family prefix (e.g. "E2", "N2D").
func parseGCPMachineFamily(s string) (string, bool) {
	p1, rest, ok := strings.Cut(s, "-")
	if !ok {
		return "", false
	}
	p2, p3, ok := strings.Cut(rest, "-")
	if !ok || (p2 != "standard" && p2 != "highmem" && p2 != "highcpu") || len(p3) == 0 {
		return "", false
	}
	for i := 0; i < len(p3); i++ {
		if p3[i] < '0' || p3[i] > '9' {
			return "", false
		}
	}
	// p1 must match [a-z]+[0-9]+[a-z]?
	i := 0
	for i < len(p1) && p1[i] >= 'a' && p1[i] <= 'z' {
		i++
	}
	if i == 0 || i == len(p1) {
		return "", false
	}
	dStart := i
	for i < len(p1) && p1[i] >= '0' && p1[i] <= '9' {
		i++
	}
	if i == dStart {
		return "", false
	}
	if i < len(p1) {
		if p1[i] < 'a' || p1[i] > 'z' || i+1 != len(p1) {
			return "", false
		}
	}
	var up [16]byte
	if len(p1) <= len(up) {
		for j := 0; j < len(p1); j++ {
			c := p1[j]
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			up[j] = c
		}
		return string(up[:len(p1)]), true
	}
	return strings.ToUpper(p1), true
}

// matchGCPSKU matches ^<familyUpper>(?: AMD| Arm| Predefined)? Instance (Core|Ram) running in
func matchGCPSKU(desc, familyUpper string) (isCore bool, unit string, ok bool) {
	rest, found := strings.CutPrefix(desc, familyUpper)
	if !found {
		return false, "", false
	}
	if r, ok2 := strings.CutPrefix(rest, " AMD"); ok2 {
		rest = r
	} else if r, ok2 := strings.CutPrefix(rest, " Arm"); ok2 {
		rest = r
	} else if r, ok2 := strings.CutPrefix(rest, " Predefined"); ok2 {
		rest = r
	}
	rest, found = strings.CutPrefix(rest, " Instance ")
	if !found {
		return false, "", false
	}
	if strings.HasPrefix(rest, "Core running in ") {
		return true, "h", true
	}
	if strings.HasPrefix(rest, "Ram running in ") {
		return false, "GiBy.h", true
	}
	return false, "", false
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

// gcpError returns the API's own error in err, or nil.
func gcpError(err error) *googleapi.Error {
	var api *googleapi.Error
	if errors.As(err, &api) {
		return api
	}
	return nil
}

func gcpStatus(err error) int {
	if api := gcpError(err); api != nil {
		return api.Code
	}
	return 0
}

// ResolveImage takes the name of an image family in the account's own project, or a full path of a family or an image (projects/P/global/images/[family/]NAME). A family becomes its current image, so that a repeated create request is identical.
func (g gcpCloud) ResolveImage(ctx context.Context, s protocol.CloudNodeSpec, arch, ref string) (string, error) {
	project, name, isFamily := g.project, ref, true
	if rest, ok := strings.CutPrefix(ref, "projects/"); ok {
		project, name, _ = strings.Cut(rest, "/global/images/")
		name, isFamily = strings.CutPrefix(name, "family/")
	}
	if project == "" || name == "" || strings.Contains(project+name, "/") {
		return "", fmt.Errorf("%q is neither an image family nor projects/PROJECT/global/images/[family/]NAME", ref)
	}
	var image *compute.Image
	var err error
	if isFamily {
		image, err = g.compute.Images.GetFromFamily(project, name).Context(ctx).Do()
	} else {
		image, err = g.compute.Images.Get(project, name).Context(ctx).Do()
	}
	if gcpStatus(err) == http.StatusNotFound {
		return "", fmt.Errorf("project %s has no image or image family %s", project, name)
	}
	if err != nil {
		return "", err
	}
	if image.Status != "READY" {
		return "", fmt.Errorf("%s is not ready (%s)", image.Name, image.Status)
	}
	// Images made before Google recorded it have no architecture.
	if image.Architecture != "" && image.Architecture != "ARCHITECTURE_UNSPECIFIED" && ubuntuArch(image.Architecture) != arch {
		return "", fmt.Errorf("%s is for %s, but %s is %s", image.Name, ubuntuArch(image.Architecture), s.InstanceType, arch)
	}
	if image.DiskSizeGb > int64(s.DiskGB) {
		return "", fmt.Errorf("%s needs a disk of at least %d GB", image.Name, image.DiskSizeGb)
	}
	return "projects/" + project + "/global/images/" + image.Name, nil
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

//go:build !js

package cloud

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/volcengine/volcengine-go-sdk/service/ecs"
	"github.com/volcengine/volcengine-go-sdk/service/vpc"
	"github.com/volcengine/volcengine-go-sdk/volcengine"
	"github.com/volcengine/volcengine-go-sdk/volcengine/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type volcengineCloud struct {
	credentials map[string]string
	hc          *http.Client
}

func newVolcengine(c map[string]string, hc *http.Client) (Provider, error) {
	return volcengineCloud{c, hc}, nil
}

func (v volcengineCloud) session(region string) (*session.Session, error) {
	return session.NewSession(volcengine.NewConfig().WithRegion(region).WithAkSk(v.credentials["accessKeyId"], v.credentials["secretAccessKey"]).WithHTTPClient(v.hc))
}

func (v volcengineCloud) ecs(region string) (*ecs.ECS, error) {
	s, err := v.session(region)
	if err != nil {
		return nil, err
	}
	return ecs.New(s), nil
}

func (v volcengineCloud) Offer(ctx context.Context, s protocol.CloudNodeSpec) (Offer, error) {
	sess, err := v.session(s.Region)
	if err != nil {
		return Offer{}, err
	}
	subnet, err := vpc.New(sess).DescribeSubnetAttributesWithContext(ctx, &vpc.DescribeSubnetAttributesInput{SubnetId: volcengine.String(s.Subnet)})
	if err != nil {
		return Offer{}, err
	}
	zone := value(subnet.ZoneId)
	if zone == "" || (s.Zone != "" && s.Zone != zone) {
		return Offer{}, errors.New("subnet " + s.Subnet + " is not in zone " + cmp.Or(s.Zone, "(unknown)"))
	}
	s.Zone = zone
	images, err := ecs.New(sess).DescribeImagesWithContext(ctx, &ecs.DescribeImagesInput{
		InstanceTypeId: volcengine.String(s.InstanceType), Platform: volcengine.String("Ubuntu"), Visibility: volcengine.String("public"),
		IsSupportCloudInit: volcengine.Bool(true), MaxResults: volcengine.Int32(100),
	})
	if err != nil {
		return Offer{}, err
	}
	var usable []*ecs.ImageForDescribeImagesOutput
	for _, i := range images.Images {
		if strings.Contains(value(i.PlatformVersion), "24.04") {
			usable = append(usable, i)
		}
	}
	if len(usable) == 0 {
		return Offer{}, errors.New(s.Region + " has no Ubuntu 24.04 image for " + s.InstanceType)
	}
	image := slices.MinFunc(usable, func(a, b *ecs.ImageForDescribeImagesOutput) int {
		return cmp.Compare(len(value(a.ImageName)), len(value(b.ImageName)))
	})
	return Offer{Spec: s, Arch: ubuntuArch(value(image.Architecture)), Image: value(image.ImageId),
		Price: unknownPrice("Volcengine's price API takes billing codes that it does not publish for instance types; see its price page", nil)}, nil
}

func (v volcengineCloud) Create(ctx context.Context, r Request) error {
	c, err := v.ecs(r.Spec.Region)
	if err != nil {
		return err
	}
	_, err = c.RunInstancesWithContext(ctx, &ecs.RunInstancesInput{
		ClientToken: volcengine.String(r.resourceName()), Count: volcengine.Int32(1),
		InstanceName: volcengine.String(cmp.Or(r.Spec.Name, r.resourceName())), InstanceTypeId: volcengine.String(r.Spec.InstanceType),
		ImageId: volcengine.String(r.Image), ZoneId: volcengine.String(r.Spec.Zone), InstanceChargeType: volcengine.String("PostPaid"),
		UserData: volcengine.String(base64.StdEncoding.EncodeToString([]byte(r.UserData))),
		NetworkInterfaces: []*ecs.NetworkInterfaceForRunInstancesInput{{
			SubnetId: volcengine.String(r.Spec.Subnet), SecurityGroupIds: volcengine.StringSlice([]string{r.Spec.SecurityGroup}),
		}},
		EipAddress: &ecs.EipAddressForRunInstancesInput{BandwidthMbps: volcengine.Int32(100), ChargeType: volcengine.String("PayByTraffic"), ReleaseWithInstance: volcengine.Bool(true)},
		Volumes:    []*ecs.VolumeForRunInstancesInput{{Size: volcengine.Int32(int32(r.Spec.DiskGB)), VolumeType: volcengine.String("ESSD_PL0"), DeleteWithInstance: volcengine.String("true")}},
		Tags:       []*ecs.TagForRunInstancesInput{{Key: volcengine.String(nodeTag), Value: volcengine.String(r.NodeID)}},
	})
	return err
}

func (v volcengineCloud) instance(ctx context.Context, c *ecs.ECS, r Request) (*ecs.InstanceForDescribeInstancesOutput, error) {
	out, err := c.DescribeInstancesWithContext(ctx, &ecs.DescribeInstancesInput{TagFilters: []*ecs.TagFilterForDescribeInstancesInput{{
		Key: volcengine.String(nodeTag), Values: volcengine.StringSlice([]string{r.NodeID}),
	}}})
	if err != nil {
		return nil, err
	}
	for _, i := range out.Instances {
		for _, t := range i.Tags {
			if value(t.Key) == nodeTag && value(t.Value) == r.NodeID {
				return i, nil
			}
		}
	}
	return nil, nil
}

func (v volcengineCloud) Find(ctx context.Context, r Request) (*Machine, error) {
	c, err := v.ecs(r.Spec.Region)
	if err != nil {
		return nil, err
	}
	i, err := v.instance(ctx, c, r)
	if err != nil || i == nil {
		return nil, err
	}
	m := &Machine{}
	if i.EipAddress != nil {
		m.Address = value(i.EipAddress.IpAddress)
	}
	if value(i.Status) == "ERROR" {
		m.Failure = "Volcengine could not launch the instance"
	}
	return m, nil
}

func (v volcengineCloud) Destroy(ctx context.Context, r Request) error {
	c, err := v.ecs(r.Spec.Region)
	if err != nil {
		return err
	}
	i, err := v.instance(ctx, c, r)
	if err != nil || i == nil {
		return err
	}
	_, err = c.DeleteInstanceWithContext(ctx, &ecs.DeleteInstanceInput{InstanceId: i.InstanceId})
	return err
}

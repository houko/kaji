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

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	cvm "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cvm/v20170312"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type tencentCloud struct {
	credentials map[string]string
	hc          *http.Client
}

func newTencent(c map[string]string, hc *http.Client) (Provider, error) {
	return tencentCloud{c, hc}, nil
}

func (t tencentCloud) client(region string) (*cvm.Client, error) {
	c, err := cvm.NewClient(common.NewCredential(t.credentials["secretId"], t.credentials["secretKey"]), region, profile.NewClientProfile())
	if err != nil {
		return nil, err
	}
	if t.hc.Transport != nil {
		c.WithHttpTransport(t.hc.Transport)
	}
	return c, nil
}

func (t tencentCloud) Offer(ctx context.Context, s protocol.CloudNodeSpec) (Offer, error) {
	c, err := t.client(s.Region)
	if err != nil {
		return Offer{}, err
	}
	if s.Subnet != "" {
		if vpc, subnet, ok := strings.Cut(s.Subnet, "/"); !ok || vpc == "" || subnet == "" {
			return Offer{}, errors.New("Tencent Cloud needs the subnet as VPC/SUBNET, for example vpc-1a2b3c4d/subnet-5e6f7g8h")
		}
		if s.Zone == "" {
			return Offer{}, errors.New("name the zone of the subnet, for example " + s.Region + "-3")
		}
	}
	if s.Zone == "" {
		types := cvm.NewDescribeInstanceTypeConfigsRequest()
		types.Filters = []*cvm.Filter{{Name: common.StringPtr("instance-type"), Values: common.StringPtrs([]string{s.InstanceType})}}
		out, err := c.DescribeInstanceTypeConfigsWithContext(ctx, types)
		if err != nil {
			return Offer{}, err
		}
		if out.Response == nil || len(out.Response.InstanceTypeConfigSet) == 0 {
			return Offer{}, errors.New(s.Region + " has no instance type " + s.InstanceType)
		}
		s.Zone = value(out.Response.InstanceTypeConfigSet[0].Zone)
	}
	images := cvm.NewDescribeImagesRequest()
	images.InstanceType = common.StringPtr(s.InstanceType)
	images.Limit = common.Uint64Ptr(100)
	images.Filters = []*cvm.Filter{
		{Name: common.StringPtr("image-type"), Values: common.StringPtrs([]string{"PUBLIC_IMAGE"})},
		{Name: common.StringPtr("platform"), Values: common.StringPtrs([]string{"Ubuntu"})},
	}
	found, err := c.DescribeImagesWithContext(ctx, images)
	if err != nil {
		return Offer{}, err
	}
	var usable []*cvm.Image
	if found.Response != nil {
		for _, i := range found.Response.ImageSet {
			if strings.Contains(value(i.OsName), "24.04") && value(i.IsSupportCloudinit) {
				usable = append(usable, i)
			}
		}
	}
	if len(usable) == 0 {
		return Offer{}, errors.New(s.Region + " has no Ubuntu 24.04 image with cloud-init for " + s.InstanceType)
	}
	// The plain image has the shortest name; variants add their driver or kernel to it.
	image := slices.MinFunc(usable, func(a, b *cvm.Image) int { return cmp.Compare(len(value(a.OsName)), len(value(b.OsName))) })
	o := Offer{Spec: s, Arch: ubuntuArch(value(image.Architecture)), Image: value(image.ImageId)}
	inquiry := cvm.NewInquiryPriceRunInstancesRequest()
	run := t.runRequest(Request{Spec: s, Image: o.Image})
	inquiry.Placement, inquiry.ImageId, inquiry.InstanceChargeType, inquiry.InstanceType = run.Placement, run.ImageId, run.InstanceChargeType, run.InstanceType
	inquiry.SystemDisk, inquiry.InternetAccessible, inquiry.InstanceCount = run.SystemDisk, run.InternetAccessible, run.InstanceCount
	price, err := c.InquiryPriceRunInstancesWithContext(ctx, inquiry)
	if err != nil {
		o.Price = unknownPrice("Tencent Cloud did not tell the price", err)
		return o, nil
	}
	if price.Response == nil || price.Response.Price == nil || price.Response.Price.InstancePrice == nil || value(price.Response.Price.InstancePrice.ChargeUnit) != "HOUR" {
		o.Price = unknownPrice("Tencent Cloud did not tell an hourly price", nil)
		return o, nil
	}
	p := price.Response.Price.InstancePrice
	hourly := cmp.Or(value(p.UnitPriceDiscount), value(p.UnitPrice))
	if hourly <= 0 {
		o.Price = unknownPrice("Tencent Cloud did not tell an hourly price", nil)
		return o, nil
	}
	o.Price = protocol.CloudPrice{Known: true, Hourly: hourly, Currency: "CNY", Note: "instance and disk; traffic costs extra; accounts of the international site are billed in USD"}
	return o, nil
}

// value reads an optional field of the Tencent and Volcengine SDKs.
func value[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

func (t tencentCloud) runRequest(r Request) *cvm.RunInstancesRequest {
	in := cvm.NewRunInstancesRequest()
	in.InstanceChargeType = common.StringPtr("POSTPAID_BY_HOUR")
	in.Placement = &cvm.Placement{Zone: common.StringPtr(r.Spec.Zone)}
	in.InstanceType = common.StringPtr(r.Spec.InstanceType)
	in.ImageId = common.StringPtr(r.Image)
	in.InstanceCount = common.Int64Ptr(1)
	in.SystemDisk = &cvm.SystemDisk{DiskSize: common.Int64Ptr(int64(r.Spec.DiskGB))}
	in.InternetAccessible = &cvm.InternetAccessible{InternetChargeType: common.StringPtr("TRAFFIC_POSTPAID_BY_HOUR"), InternetMaxBandwidthOut: common.Int64Ptr(100), PublicIpAssigned: common.BoolPtr(true)}
	return in
}

func (t tencentCloud) Create(ctx context.Context, r Request) error {
	c, err := t.client(r.Spec.Region)
	if err != nil {
		return err
	}
	in := t.runRequest(r)
	in.ClientToken = common.StringPtr(r.resourceName())
	in.InstanceName = common.StringPtr(cmp.Or(r.Spec.Name, r.resourceName()))
	in.SecurityGroupIds = common.StringPtrs([]string{r.Spec.SecurityGroup})
	in.UserData = common.StringPtr(base64.StdEncoding.EncodeToString([]byte(r.UserData)))
	in.TagSpecification = []*cvm.TagSpecification{{ResourceType: common.StringPtr("instance"), Tags: []*cvm.Tag{{Key: common.StringPtr(nodeTag), Value: common.StringPtr(r.NodeID)}}}}
	if vpc, subnet, ok := strings.Cut(r.Spec.Subnet, "/"); ok {
		in.VirtualPrivateCloud = &cvm.VirtualPrivateCloud{VpcId: common.StringPtr(vpc), SubnetId: common.StringPtr(subnet)}
	}
	_, err = c.RunInstancesWithContext(ctx, in)
	return err
}

func (t tencentCloud) instance(ctx context.Context, c *cvm.Client, r Request) (*cvm.Instance, error) {
	in := cvm.NewDescribeInstancesRequest()
	in.Filters = []*cvm.Filter{{Name: common.StringPtr("tag:" + nodeTag), Values: common.StringPtrs([]string{r.NodeID})}}
	out, err := c.DescribeInstancesWithContext(ctx, in)
	if err != nil {
		return nil, err
	}
	if out.Response == nil {
		return nil, errors.New("Tencent Cloud answered without an instance list")
	}
	for _, i := range out.Response.InstanceSet {
		for _, tag := range i.Tags {
			if value(tag.Key) == nodeTag && value(tag.Value) == r.NodeID {
				return i, nil
			}
		}
	}
	return nil, nil
}

func (t tencentCloud) Find(ctx context.Context, r Request) (*Machine, error) {
	c, err := t.client(r.Spec.Region)
	if err != nil {
		return nil, err
	}
	i, err := t.instance(ctx, c, r)
	if err != nil || i == nil {
		return nil, err
	}
	m := &Machine{}
	if len(i.PublicIpAddresses) > 0 {
		m.Address = value(i.PublicIpAddresses[0])
	}
	if value(i.InstanceState) == "LAUNCH_FAILED" {
		m.Failure = "Tencent Cloud could not launch the instance"
	}
	return m, nil
}

func (t tencentCloud) Destroy(ctx context.Context, r Request) error {
	c, err := t.client(r.Spec.Region)
	if err != nil {
		return err
	}
	i, err := t.instance(ctx, c, r)
	if err != nil || i == nil || value(i.InstanceState) == "TERMINATING" {
		return err
	}
	in := cvm.NewTerminateInstancesRequest()
	in.InstanceIds = []*string{i.InstanceId}
	_, err = c.TerminateInstancesWithContext(ctx, in)
	return err
}

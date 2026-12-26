//go:build !js

package cloud

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"

	openapi "github.com/alibabacloud-go/darabonba-openapi/v2/client"
	ecs "github.com/alibabacloud-go/ecs-20140526/v7/client"
	"github.com/alibabacloud-go/tea/dara"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	aliyunDisk         = "cloud_essd"
	aliyunBandwidth    = 100 // Mbit/s, billed by traffic
	aliyunChargeByUse  = "PayByTraffic"
	aliyunChargeByHour = "PostPaid"
)

type aliyunCloud struct {
	credentials map[string]string
	hc          *http.Client
}

func newAliyun(c map[string]string, hc *http.Client) (Provider, error) {
	return aliyunCloud{c, hc}, nil
}

// aliyunHTTP sends the SDK's requests through a client of ours.
type aliyunHTTP struct{ hc *http.Client }

func (h aliyunHTTP) Call(req *http.Request, _ *http.Transport) (*http.Response, error) {
	return h.hc.Do(req)
}

func (a aliyunCloud) client(region string) (*ecs.Client, error) {
	return ecs.NewClient(&openapi.Config{
		AccessKeyId: dara.String(a.credentials["accessKeyId"]), AccessKeySecret: dara.String(a.credentials["accessKeySecret"]),
		RegionId: dara.String(region), HttpClient: aliyunHTTP{a.hc},
	})
}

func (a aliyunCloud) Offer(ctx context.Context, s protocol.CloudNodeSpec) (Offer, error) {
	c, err := a.client(s.Region)
	if err != nil {
		return Offer{}, err
	}
	types, err := c.DescribeInstanceTypesWithContext(ctx, &ecs.DescribeInstanceTypesRequest{InstanceTypes: []*string{dara.String(s.InstanceType)}}, &dara.RuntimeOptions{})
	if err != nil {
		return Offer{}, err
	}
	if types.Body == nil || types.Body.InstanceTypes == nil || len(types.Body.InstanceTypes.InstanceType) == 0 {
		return Offer{}, errors.New("Alibaba Cloud has no instance type " + s.InstanceType)
	}
	arch, family := amd64, "acs:ubuntu_24_04_x64"
	if ubuntuArch(dara.StringValue(types.Body.InstanceTypes.InstanceType[0].CpuArchitecture)) == arm64 {
		arch, family = arm64, "acs:ubuntu_24_04_arm64"
	}
	image, err := c.DescribeImageFromFamilyWithContext(ctx, &ecs.DescribeImageFromFamilyRequest{RegionId: dara.String(s.Region), ImageFamily: dara.String(family)}, &dara.RuntimeOptions{})
	if err != nil {
		return Offer{}, err
	}
	if image.Body == nil || image.Body.Image == nil || dara.StringValue(image.Body.Image.ImageId) == "" {
		return Offer{}, errors.New(s.Region + " has no Ubuntu 24.04 image")
	}
	o := Offer{Spec: s, Arch: arch, Image: dara.StringValue(image.Body.Image.ImageId)}
	price, err := c.DescribePriceWithContext(ctx, &ecs.DescribePriceRequest{
		RegionId: dara.String(s.Region), ResourceType: dara.String("instance"), InstanceType: dara.String(s.InstanceType), ImageId: dara.String(o.Image),
		PriceUnit: dara.String("Hour"), Period: dara.Int32(1),
		SystemDisk: &ecs.DescribePriceRequestSystemDisk{Category: dara.String(aliyunDisk), Size: dara.Int32(int32(s.DiskGB))},
	}, &dara.RuntimeOptions{})
	switch {
	case err != nil:
		o.Price = unknownPrice("Alibaba Cloud did not tell the price", err)
	case price.Body == nil || price.Body.PriceInfo == nil || price.Body.PriceInfo.Price == nil || dara.Float32Value(price.Body.PriceInfo.Price.TradePrice) <= 0:
		o.Price = unknownPrice("Alibaba Cloud did not tell the price", nil)
	default:
		p := price.Body.PriceInfo.Price
		// Through the decimal text, so that 0.7 does not become 0.699999988079071.
		hourly, _ := strconv.ParseFloat(strconv.FormatFloat(float64(dara.Float32Value(p.TradePrice)), 'f', -1, 32), 64)
		o.Price = protocol.CloudPrice{Known: true, Hourly: hourly, Currency: cmp.Or(dara.StringValue(p.Currency), "CNY"), Note: "instance and disk; traffic costs extra"}
	}
	return o, nil
}

func (a aliyunCloud) Create(ctx context.Context, r Request) error {
	c, err := a.client(r.Spec.Region)
	if err != nil {
		return err
	}
	in := &ecs.RunInstancesRequest{
		ClientToken: dara.String(r.resourceName()), RegionId: dara.String(r.Spec.Region), Amount: dara.Int32(1),
		InstanceName: dara.String(cmp.Or(r.Spec.Name, r.resourceName())), InstanceType: dara.String(r.Spec.InstanceType), ImageId: dara.String(r.Image),
		InstanceChargeType: dara.String(aliyunChargeByHour), InternetChargeType: dara.String(aliyunChargeByUse), InternetMaxBandwidthOut: dara.Int32(aliyunBandwidth),
		VSwitchId: dara.String(r.Spec.Subnet), SecurityGroupId: dara.String(r.Spec.SecurityGroup), HttpTokens: dara.String("required"),
		UserData:   dara.String(base64.StdEncoding.EncodeToString([]byte(r.UserData))),
		SystemDisk: &ecs.RunInstancesRequestSystemDisk{Category: dara.String(aliyunDisk), Size: dara.String(strconv.Itoa(r.Spec.DiskGB))},
		Tag:        []*ecs.RunInstancesRequestTag{{Key: dara.String(nodeTag), Value: dara.String(r.NodeID)}},
	}
	if r.Spec.Zone != "" {
		in.ZoneId = dara.String(r.Spec.Zone)
	}
	_, err = c.RunInstancesWithContext(ctx, in, &dara.RuntimeOptions{})
	return err
}

func (a aliyunCloud) instance(ctx context.Context, c *ecs.Client, r Request) (*ecs.DescribeInstancesResponseBodyInstancesInstance, error) {
	out, err := c.DescribeInstancesWithContext(ctx, &ecs.DescribeInstancesRequest{
		RegionId: dara.String(r.Spec.Region), Tag: []*ecs.DescribeInstancesRequestTag{{Key: dara.String(nodeTag), Value: dara.String(r.NodeID)}},
	}, &dara.RuntimeOptions{})
	if err != nil {
		return nil, err
	}
	if out.Body == nil || out.Body.Instances == nil {
		return nil, errors.New("Alibaba Cloud answered without an instance list")
	}
	for _, i := range out.Body.Instances.Instance {
		if i.Tags == nil {
			continue
		}
		for _, t := range i.Tags.Tag {
			if dara.StringValue(t.TagKey) == nodeTag && dara.StringValue(t.TagValue) == r.NodeID {
				return i, nil
			}
		}
	}
	return nil, nil
}

func (a aliyunCloud) Find(ctx context.Context, r Request) (*Machine, error) {
	c, err := a.client(r.Spec.Region)
	if err != nil {
		return nil, err
	}
	i, err := a.instance(ctx, c, r)
	if err != nil || i == nil {
		return nil, err
	}
	m := &Machine{}
	if i.PublicIpAddress != nil && len(i.PublicIpAddress.IpAddress) > 0 {
		m.Address = dara.StringValue(i.PublicIpAddress.IpAddress[0])
	}
	return m, nil
}

func (a aliyunCloud) Destroy(ctx context.Context, r Request) error {
	c, err := a.client(r.Spec.Region)
	if err != nil {
		return err
	}
	i, err := a.instance(ctx, c, r)
	if err != nil || i == nil {
		return err
	}
	_, err = c.DeleteInstanceWithContext(ctx, &ecs.DeleteInstanceRequest{InstanceId: i.InstanceId, Force: dara.Bool(true)}, &dara.RuntimeOptions{})
	return err
}

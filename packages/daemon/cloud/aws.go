//go:build !js

package cloud

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/pricing"
	pricingtypes "github.com/aws/aws-sdk-go-v2/service/pricing/types"
	"github.com/aws/smithy-go"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	awsSecurityGroup = "kaji-nodes"
	// imageLayersTag is on every image that deploy/node-image built and lists its layers.
	imageLayersTag = "kaji-layers"
	// awsImage is Canonical's public parameter; EC2 resolves it to the current AMI of the region.
	awsImage = "resolve:ssm:/aws/service/canonical/ubuntu/server/24.04/stable/current/%s/hvm/ebs-gp3/ami-id"
	// awsPricingRegion is one of the few regions with a price list endpoint, which covers all regions.
	awsPricingRegion = "us-east-1"
)

type awsCloud struct{ cfg aws.Config }

// newAWS takes long-lived keys only: once temporary ones expire, the daemon could no longer destroy its machines.
func newAWS(c map[string]string, hc *http.Client) (Provider, error) {
	return awsCloud{aws.Config{
		Credentials: credentials.NewStaticCredentialsProvider(c["accessKeyId"], c["secretAccessKey"], ""),
		HTTPClient:  hc,
	}}, nil
}

func (a awsCloud) ec2(region string) *ec2.Client {
	return ec2.NewFromConfig(a.cfg, func(o *ec2.Options) { o.Region = region })
}

func (a awsCloud) Offer(ctx context.Context, s protocol.CloudNodeSpec) (Offer, error) {
	types, err := a.ec2(s.Region).DescribeInstanceTypes(ctx, &ec2.DescribeInstanceTypesInput{InstanceTypes: []ec2types.InstanceType{ec2types.InstanceType(s.InstanceType)}})
	if err != nil {
		return Offer{}, err
	}
	if len(types.InstanceTypes) == 0 || types.InstanceTypes[0].ProcessorInfo == nil {
		return Offer{}, fmt.Errorf("%s has no instance type %s", s.Region, s.InstanceType)
	}
	arch := ""
	for _, supported := range types.InstanceTypes[0].ProcessorInfo.SupportedArchitectures {
		switch supported {
		case ec2types.ArchitectureTypeX8664:
			arch = amd64
		case ec2types.ArchitectureTypeArm64:
			arch = arm64
		}
	}
	if arch == "" {
		return Offer{}, fmt.Errorf("Ubuntu does not run on %s", s.InstanceType)
	}
	offer := Offer{Spec: s, Arch: arch, Image: fmt.Sprintf(awsImage, arch), Price: a.price(ctx, s)}
	if s.Image != protocol.CloudAutoImage {
		return offer, nil
	}
	offer.Spec.Image = protocol.CloudStockImage
	// Without the right to list images, or without one, the node installs everything itself.
	images, err := a.nodeImages(ctx, s.Region)
	if err != nil {
		if ctx.Err() != nil {
			return Offer{}, ctx.Err()
		}
		offer.Price.Note = strings.TrimPrefix(offer.Price.Note+"; ", "; ") + fmt.Sprintf("the node images could not be listed (%v), so the node starts from Ubuntu 24.04", err)
		return offer, nil
	}
	if best, ok := bestImage(images, arch, protocol.SplitCloudLayers(s.Layers)); ok {
		offer.Image = aws.ToString(best.ImageId)
		offer.Spec.Image, offer.Spec.DiskGB = offer.Image, max(s.DiskGB, rootGB(best))
	}
	return offer, nil
}

// ResolveImage takes the ID of an image.
func (a awsCloud) ResolveImage(ctx context.Context, s protocol.CloudNodeSpec, arch, id string) (string, error) {
	image, err := a.image(ctx, s.Region, id)
	switch {
	case err != nil:
		return "", err
	case ubuntuArch(string(image.Architecture)) != arch:
		return "", fmt.Errorf("it is for %s and %s is %s", image.Architecture, s.InstanceType, arch)
	case rootGB(image) > s.DiskGB:
		return "", fmt.Errorf("it needs a disk of at least %d GB", rootGB(image))
	}
	return aws.ToString(image.ImageId), nil
}

// rootGB is the size of an image's system disk, below which a machine's own cannot be.
func rootGB(i ec2types.Image) int {
	for _, d := range i.BlockDeviceMappings {
		if d.Ebs != nil && aws.ToString(d.DeviceName) == aws.ToString(i.RootDeviceName) {
			return int(aws.ToInt32(d.Ebs.VolumeSize))
		}
	}
	return 0
}

// nodeImages lists the images of the account that deploy/node-image built.
func (a awsCloud) nodeImages(ctx context.Context, region string) ([]ec2types.Image, error) {
	out, err := a.ec2(region).DescribeImages(ctx, &ec2.DescribeImagesInput{
		Owners:  []string{"self"},
		Filters: []ec2types.Filter{{Name: aws.String("tag-key"), Values: []string{imageLayersTag}}, {Name: aws.String("state"), Values: []string{"available"}}},
	})
	if err != nil {
		return nil, err
	}
	return out.Images, nil
}

// bestImage chooses the image for an architecture that has the most of the wanted layers, then the one with the fewest others, then the newest.
func bestImage(images []ec2types.Image, arch string, want []string) (best ec2types.Image, found bool) {
	score := func(i ec2types.Image) (wanted, other int) {
		for _, t := range i.Tags {
			if aws.ToString(t.Key) != imageLayersTag {
				continue
			}
			for _, l := range protocol.SplitCloudLayers(aws.ToString(t.Value)) {
				if slices.Contains(want, l) {
					wanted++
				} else {
					other++
				}
			}
		}
		return wanted, other
	}
	for _, i := range images {
		if ubuntuArch(string(i.Architecture)) != arch {
			continue
		}
		w, o := score(i)
		bw, bo := score(best)
		// The dates are in one form that sorts by time.
		if !found || cmp.Or(cmp.Compare(w, bw), cmp.Compare(bo, o), cmp.Compare(aws.ToString(i.CreationDate), aws.ToString(best.CreationDate))) > 0 {
			best, found = i, true
		}
	}
	return best, found
}

// Images lists what the account stores for its nodes: the images of deploy/node-image and the configured ones.
func (a awsCloud) Images(ctx context.Context, region string, configured []string) ([]StoredImage, error) {
	images, err := a.nodeImages(ctx, region)
	if err != nil {
		return nil, err
	}
	for _, id := range configured {
		if slices.ContainsFunc(images, func(i ec2types.Image) bool { return aws.ToString(i.ImageId) == id }) {
			continue
		}
		if image, err := a.image(ctx, region, id); err == nil {
			images = append(images, image)
		}
	}
	out := make([]StoredImage, len(images))
	for n, i := range images {
		out[n].ID = aws.ToString(i.ImageId)
		for _, d := range i.BlockDeviceMappings {
			if d.Ebs != nil {
				out[n].GB += int(aws.ToInt32(d.Ebs.VolumeSize))
			}
		}
	}
	return out, nil
}

// image describes a prebuilt image that can be started.
func (a awsCloud) image(ctx context.Context, region, id string) (ec2types.Image, error) {
	out, err := a.ec2(region).DescribeImages(ctx, &ec2.DescribeImagesInput{ImageIds: []string{id}})
	if err != nil {
		return ec2types.Image{}, err
	}
	if len(out.Images) == 0 {
		return ec2types.Image{}, fmt.Errorf("%s has no such image", region)
	}
	if image := out.Images[0]; image.State != ec2types.ImageStateAvailable {
		return image, fmt.Errorf("it is %s", image.State)
	}
	return out.Images[0], nil
}

func (a awsCloud) price(ctx context.Context, s protocol.CloudNodeSpec) protocol.CloudPrice {
	filter := func(field, value string) pricingtypes.Filter {
		return pricingtypes.Filter{Type: pricingtypes.FilterTypeTermMatch, Field: aws.String(field), Value: aws.String(value)}
	}
	out, err := pricing.NewFromConfig(a.cfg, func(o *pricing.Options) { o.Region = awsPricingRegion }).GetProducts(ctx, &pricing.GetProductsInput{
		ServiceCode: aws.String("AmazonEC2"),
		Filters: []pricingtypes.Filter{
			filter("instanceType", s.InstanceType), filter("regionCode", s.Region), filter("operatingSystem", "Linux"),
			filter("tenancy", "Shared"), filter("capacitystatus", "Used"), filter("preInstalledSw", "NA"),
		},
	})
	if err != nil {
		return unknownPrice("the AWS price list could not be read", err)
	}
	for _, item := range out.PriceList {
		var product struct {
			Terms struct {
				OnDemand map[string]struct {
					PriceDimensions map[string]struct {
						Unit         string            `json:"unit"`
						PricePerUnit map[string]string `json:"pricePerUnit"`
					} `json:"priceDimensions"`
				} `json:"OnDemand"`
			} `json:"terms"`
		}
		if json.Unmarshal([]byte(item), &product) != nil {
			continue
		}
		for _, term := range product.Terms.OnDemand {
			for _, dim := range term.PriceDimensions {
				for currency, amount := range dim.PricePerUnit {
					if hourly, err := strconv.ParseFloat(amount, 64); err == nil && hourly > 0 && dim.Unit == "Hrs" {
						return protocol.CloudPrice{Known: true, Hourly: hourly, Currency: currency, Note: "on-demand instance; disk, public IPv4 address and traffic cost extra"}
					}
				}
			}
		}
	}
	return unknownPrice("the AWS price list has no on-demand price for this instance type", nil)
}

func (a awsCloud) Create(ctx context.Context, r Request) error {
	c := a.ec2(r.Spec.Region)
	group := r.Spec.SecurityGroup
	if group == "" {
		var err error
		if group, err = a.securityGroup(ctx, c, r.Spec.Subnet); err != nil {
			return fmt.Errorf("security group: %w", err)
		}
	}
	root := "/dev/sda1"
	if strings.HasPrefix(r.Image, "ami-") {
		image, err := a.image(ctx, r.Spec.Region, r.Image)
		if err != nil {
			return fmt.Errorf("image %s: %w", r.Image, err)
		}
		root = cmp.Or(aws.ToString(image.RootDeviceName), root)
	}
	tags := []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String(cmp.Or(r.Spec.Name, r.resourceName()))}, {Key: aws.String(nodeTag), Value: aws.String(r.NodeID)}}
	in := &ec2.RunInstancesInput{
		ClientToken:  aws.String(r.resourceName()),
		MinCount:     aws.Int32(1),
		MaxCount:     aws.Int32(1),
		ImageId:      aws.String(r.Image),
		InstanceType: ec2types.InstanceType(r.Spec.InstanceType),
		UserData:     aws.String(base64.StdEncoding.EncodeToString([]byte(r.UserData))),
		BlockDeviceMappings: []ec2types.BlockDeviceMapping{{
			DeviceName: aws.String(root),
			Ebs:        &ec2types.EbsBlockDevice{VolumeSize: aws.Int32(int32(r.Spec.DiskGB)), VolumeType: ec2types.VolumeTypeGp3, DeleteOnTermination: aws.Bool(true)},
		}},
		MetadataOptions: &ec2types.InstanceMetadataOptionsRequest{HttpTokens: ec2types.HttpTokensStateRequired},
		// A machine that shuts itself down is not wanted any more.
		InstanceInitiatedShutdownBehavior: ec2types.ShutdownBehaviorTerminate,
		TagSpecifications: []ec2types.TagSpecification{
			{ResourceType: ec2types.ResourceTypeInstance, Tags: tags},
			{ResourceType: ec2types.ResourceTypeVolume, Tags: tags},
		},
	}
	// Burstable types would otherwise bill extra for a CPU that is busy for long, which no quote or budget knows about.
	if family, _, _ := strings.Cut(r.Spec.InstanceType, "."); slices.Contains([]string{"t2", "t3", "t3a", "t4g"}, family) {
		in.CreditSpecification = &ec2types.CreditSpecificationRequest{CpuCredits: aws.String("standard")}
	}
	if r.Spec.Zone != "" {
		in.Placement = &ec2types.Placement{AvailabilityZone: aws.String(r.Spec.Zone)}
	}
	if r.Spec.Subnet == "" {
		in.SecurityGroupIds = []string{group}
	} else {
		in.NetworkInterfaces = []ec2types.InstanceNetworkInterfaceSpecification{{
			DeviceIndex: aws.Int32(0), SubnetId: aws.String(r.Spec.Subnet), Groups: []string{group},
			AssociatePublicIpAddress: aws.Bool(true), DeleteOnTermination: aws.Bool(true),
		}}
	}
	_, err := c.RunInstances(ctx, in)
	return err
}

// securityGroup returns the group all nodes of a VPC share; it allows SSH, which accepts only each node's own key.
func (a awsCloud) securityGroup(ctx context.Context, c *ec2.Client, subnet string) (string, error) {
	vpc := ""
	if subnet != "" {
		out, err := c.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{SubnetIds: []string{subnet}})
		if err != nil {
			return "", err
		}
		if len(out.Subnets) == 1 {
			vpc = aws.ToString(out.Subnets[0].VpcId)
		}
	} else {
		out, err := c.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{Filters: []ec2types.Filter{{Name: aws.String("is-default"), Values: []string{"true"}}}})
		if err != nil {
			return "", err
		}
		if len(out.Vpcs) > 0 {
			vpc = aws.ToString(out.Vpcs[0].VpcId)
		}
	}
	if vpc == "" {
		return "", errors.New("the region has no default VPC; name a subnet")
	}
	find := func() (string, error) {
		out, err := c.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{Filters: []ec2types.Filter{
			{Name: aws.String("group-name"), Values: []string{awsSecurityGroup}}, {Name: aws.String("vpc-id"), Values: []string{vpc}},
		}})
		if err != nil || len(out.SecurityGroups) == 0 {
			return "", err
		}
		return aws.ToString(out.SecurityGroups[0].GroupId), nil
	}
	id, err := find()
	if err != nil {
		return "", err
	}
	if id == "" {
		out, err := c.CreateSecurityGroup(ctx, &ec2.CreateSecurityGroupInput{GroupName: aws.String(awsSecurityGroup), Description: aws.String("SSH to Kaji cloud nodes"), VpcId: aws.String(vpc)})
		switch {
		case awsCode(err) == "InvalidGroup.Duplicate":
			if id, err = find(); err != nil {
				return "", err
			}
		case err != nil:
			return "", err
		default:
			id = aws.ToString(out.GroupId)
		}
	}
	// Repeated on every use: an earlier attempt may have stopped between the two calls.
	_, err = c.AuthorizeSecurityGroupIngress(ctx, &ec2.AuthorizeSecurityGroupIngressInput{GroupId: aws.String(id), IpPermissions: []ec2types.IpPermission{{
		IpProtocol: aws.String("tcp"), FromPort: aws.Int32(22), ToPort: aws.Int32(22), IpRanges: []ec2types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}},
	}}})
	if err != nil && awsCode(err) != "InvalidPermission.Duplicate" {
		return "", err
	}
	return id, nil
}

func awsCode(err error) string {
	var api smithy.APIError
	if errors.As(err, &api) {
		return api.ErrorCode()
	}
	return ""
}

func (a awsCloud) instances(ctx context.Context, r Request) ([]ec2types.Instance, error) {
	out, err := a.ec2(r.Spec.Region).DescribeInstances(ctx, &ec2.DescribeInstancesInput{Filters: []ec2types.Filter{
		{Name: aws.String("tag:" + nodeTag), Values: []string{r.NodeID}},
		{Name: aws.String("instance-state-name"), Values: []string{"pending", "running", "stopping", "stopped"}},
	}})
	if err != nil {
		return nil, err
	}
	var found []ec2types.Instance
	for _, reservation := range out.Reservations {
		for _, i := range reservation.Instances {
			for _, t := range i.Tags {
				if aws.ToString(t.Key) == nodeTag && aws.ToString(t.Value) == r.NodeID {
					found = append(found, i)
				}
			}
		}
	}
	return found, nil
}

func (a awsCloud) Find(ctx context.Context, r Request) (*Machine, error) {
	found, err := a.instances(ctx, r)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	m := &Machine{Address: aws.ToString(found[0].PublicIpAddress)}
	if s := found[0].State; s != nil {
		m.Stopped = s.Name == ec2types.InstanceStateNameStopping || s.Name == ec2types.InstanceStateNameStopped
	}
	return m, nil
}

// each calls fn with the machines of a node, if there are any.
func (a awsCloud) each(ctx context.Context, r Request, fn func(c *ec2.Client, ids []string) error) error {
	found, err := a.instances(ctx, r)
	if err != nil || len(found) == 0 {
		return err
	}
	ids := make([]string, len(found))
	for i, instance := range found {
		ids[i] = aws.ToString(instance.InstanceId)
	}
	return fn(a.ec2(r.Spec.Region), ids)
}

func (a awsCloud) Destroy(ctx context.Context, r Request) error {
	return a.each(ctx, r, func(c *ec2.Client, ids []string) error {
		_, err := c.TerminateInstances(ctx, &ec2.TerminateInstancesInput{InstanceIds: ids})
		return err
	})
}

func (a awsCloud) Stop(ctx context.Context, r Request) error {
	return a.each(ctx, r, func(c *ec2.Client, ids []string) error {
		_, err := c.StopInstances(ctx, &ec2.StopInstancesInput{InstanceIds: ids})
		return err
	})
}

func (a awsCloud) Start(ctx context.Context, r Request) error {
	return a.each(ctx, r, func(c *ec2.Client, ids []string) error {
		_, err := c.StartInstances(ctx, &ec2.StartInstancesInput{InstanceIds: ids})
		return err
	})
}

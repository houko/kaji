//go:build !js

package cloud

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	testNode     = "0123456789ab"
	testUserData = "#cloud-config\ntest: true\n"
	testAddress  = "203.0.113.7"
)

// fakeCloud answers the HTTP requests of an SDK. A test's handler sees the name of the API action; nothing reaches the network.
type fakeCloud struct {
	t       *testing.T
	calls   []string
	created bool // the node's machine exists
	deleted string
	handle  func(action string, r *http.Request, body string) (status int, response string)
}

func (f *fakeCloud) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	if r.Body != nil {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		_ = r.Body.Close()
		body = string(b)
	}
	// Some SDKs write header names in lower case, which Get does not find.
	for name, v := range r.Header {
		r.Header[http.CanonicalHeaderKey(name)] = v
	}
	action := r.Method + " " + r.URL.Path
	form, _ := url.ParseQuery(body)
	for _, name := range []string{r.Header.Get("X-Tc-Action"), r.Header.Get("X-Acs-Action"), r.URL.Query().Get("Action"), form.Get("Action"), r.Header.Get("X-Amz-Target")} {
		if name != "" {
			action = name[strings.LastIndex(name, ".")+1:]
			break
		}
	}
	f.calls = append(f.calls, action)
	status, response := f.handle(action, r, body)
	contentType := "application/json"
	if strings.HasPrefix(response, "<") {
		contentType = "text/xml"
	}
	return &http.Response{StatusCode: status, Status: fmt.Sprint(status, " ", http.StatusText(status)), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(response)), ContentLength: int64(len(response)), Request: r}, nil
}

func (f *fakeCloud) unexpected(action, body string) (int, string) {
	f.t.Errorf("unexpected request %s: %s", action, body)
	return 500, "{}"
}

// has checks that a request that creates a machine carries what every node needs, as text or as base64.
func (f *fakeCloud) has(body string, parts ...string) {
	f.t.Helper()
	if decoded, err := url.QueryUnescape(body); err == nil {
		body += "\n" + decoded
	}
	for _, part := range parts {
		if !strings.Contains(body, part) {
			f.t.Errorf("the request lacks %q: %s", part, body)
		}
	}
}

var encodedUserData = base64.StdEncoding.EncodeToString([]byte(testUserData))

type cloudCase struct {
	provider    string
	credentials map[string]string
	spec        protocol.CloudNodeSpec
	fake        func(f *fakeCloud) func(action string, r *http.Request, body string) (int, string)
	arch        string
	image       string
	zone        string
	price       protocol.CloudPrice // without the note
	deleted     string
}

func jsonOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

type obj = map[string]any

func gcpKey(t *testing.T) string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return jsonOf(obj{"type": "service_account", "project_id": "acme", "client_email": "kaji@acme.iam.gserviceaccount.com", "private_key_id": "1",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": "https://oauth2.googleapis.com/token"})
}

func cloudCases(t *testing.T) []cloudCase {
	network := protocol.CloudNodeSpec{Subnet: "subnet-1", SecurityGroup: "sg-1"}
	return []cloudCase{
		{
			provider: "aws", credentials: map[string]string{"accessKeyId": "AKIATEST", "secretAccessKey": "secret"},
			arch: amd64, image: "resolve:ssm:/aws/service/canonical/ubuntu/server/24.04/stable/current/amd64/hvm/ebs-gp3/ami-id",
			price: protocol.CloudPrice{Known: true, Hourly: 0.0832, Currency: "USD"}, deleted: "i-node",
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				instance := func(id, node string) string {
					return `<item><instancesSet><item><instanceId>` + id + `</instanceId><ipAddress>` + testAddress + `</ipAddress><tagSet><item><key>kaji-node</key><value>` + node + `</value></item></tagSet></item></instancesSet></item>`
				}
				return func(action string, r *http.Request, body string) (int, string) {
					switch action {
					case "DescribeInstanceTypes":
						return 200, `<DescribeInstanceTypesResponse><instanceTypeSet><item><instanceType>t3.large</instanceType><processorInfo><supportedArchitectures><item>x86_64</item></supportedArchitectures></processorInfo></item></instanceTypeSet></DescribeInstanceTypesResponse>`
					case "GetProducts":
						f.has(body, "t3.large", "ap-northeast-1")
						return 200, jsonOf(obj{"PriceList": []string{`{"terms":{"OnDemand":{"a":{"priceDimensions":{"b":{"unit":"Hrs","pricePerUnit":{"USD":"0.0832000000"}}}}}}}`}})
					case "DescribeVpcs":
						return 200, `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-1</vpcId></item></vpcSet></DescribeVpcsResponse>`
					case "DescribeSecurityGroups":
						return 200, `<DescribeSecurityGroupsResponse><securityGroupInfo/></DescribeSecurityGroupsResponse>`
					case "CreateSecurityGroup":
						return 200, `<CreateSecurityGroupResponse><groupId>sg-new</groupId></CreateSecurityGroupResponse>`
					case "AuthorizeSecurityGroupIngress":
						return 400, `<Response><Errors><Error><Code>InvalidPermission.Duplicate</Code><Message>exists</Message></Error></Errors></Response>`
					case "RunInstances":
						f.has(body, encodedUserData, "ClientToken=kaji-node-"+testNode, "sg-new", "HttpTokens=required", "DeleteOnTermination=true", "VolumeSize=40")
						f.created = true
						return 200, `<RunInstancesResponse/>`
					case "DescribeInstances":
						set := instance("i-foreign", "another")
						if f.created {
							set += instance("i-node", testNode)
						}
						return 200, `<DescribeInstancesResponse><reservationSet>` + set + `</reservationSet></DescribeInstancesResponse>`
					case "TerminateInstances":
						form, _ := url.ParseQuery(body)
						f.created, f.deleted = false, form.Get("InstanceId.1")+form.Get("InstanceId.2")
						return 200, `<TerminateInstancesResponse/>`
					}
					return f.unexpected(action, body)
				}
			},
		},
		{
			provider: "gcp", credentials: map[string]string{"serviceAccount": gcpKey(t)},
			arch: amd64, image: "projects/ubuntu-os-cloud/global/images/family/ubuntu-2404-lts-amd64", zone: "us-central1-a", spec: protocol.CloudNodeSpec{Region: "us-central1"},
			price: protocol.CloudPrice{Known: true, Hourly: 0.09, Currency: "USD"}, deleted: "kaji-node-" + testNode,
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				sku := func(description, unit, usage string, nanos int) obj {
					return obj{"description": description, "category": obj{"usageType": usage}, "serviceRegions": []string{"us-central1"}, "pricingInfo": []obj{
						{"pricingExpression": obj{"usageUnit": unit, "tieredRates": []obj{{"unitPrice": obj{"units": "0", "nanos": nanos}}}}}}}
				}
				return func(action string, r *http.Request, body string) (int, string) {
					instances := "/compute/v1/projects/acme/zones/us-central1-a/instances"
					switch {
					case r.URL.Host == "oauth2.googleapis.com":
						return 200, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
					case strings.HasSuffix(action, "/aggregated/machineTypes"):
						machine := obj{"machineTypes": []obj{{"name": "e2-standard-2", "guestCpus": 2, "memoryMb": 8192}}}
						return 200, jsonOf(obj{"items": obj{"zones/us-central1-b": machine, "zones/us-central1-a": machine, "zones/us-central10-a": machine, "zones/europe-west1-b": machine}})
					case strings.HasSuffix(action, "/skus"):
						return 200, jsonOf(obj{"skus": []obj{
							sku("E2 Instance Core running in Americas", "h", "OnDemand", 25_000_000), sku("E2 Instance Ram running in Americas", "GiBy.h", "OnDemand", 5_000_000),
							sku("E2 Instance Core running in Americas", "h", "Preemptible", 1), sku("E2 Custom Instance Core running in Americas", "h", "OnDemand", 2),
						}})
					case action == "POST "+instances:
						f.has(body, "#cloud-config", `"kaji-node":"`+testNode+`"`, `"autoDelete":true`, "block-project-ssh-keys", `"diskSizeGb":"40"`)
						if f.created {
							return 409, `{"error":{"code":409,"message":"exists"}}`
						}
						f.created = true
						return 200, `{"name":"op","status":"RUNNING"}`
					case strings.HasSuffix(action, "/operations/op/wait"):
						return 200, `{"name":"op","status":"DONE"}`
					case action == "GET "+instances+"/kaji-node-"+testNode:
						if !f.created {
							return 404, `{"error":{"code":404,"message":"not found"}}`
						}
						return 200, jsonOf(obj{"labels": obj{"kaji-node": testNode}, "networkInterfaces": []obj{{"accessConfigs": []obj{{"natIP": testAddress}}}}})
					case strings.HasPrefix(action, "DELETE "+instances+"/"):
						f.created, f.deleted = false, strings.TrimPrefix(action, "DELETE "+instances+"/")
						return 200, `{"name":"op","status":"RUNNING"}`
					}
					return f.unexpected(action, body)
				}
			},
		},
		{
			provider: "azure", credentials: map[string]string{"tenantId": "11111111-1111-1111-1111-111111111111", "clientId": "c", "clientSecret": "s", "subscriptionId": "sub"},
			arch: amd64, image: "server", price: protocol.CloudPrice{Known: true, Hourly: 0.096, Currency: "USD"}, deleted: "kaji-node-" + testNode,
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				group := "/subscriptions/sub/resourcegroups/kaji-node-" + testNode
				deployment := group + "/providers/Microsoft.Resources/deployments/kaji"
				return func(action string, r *http.Request, body string) (int, string) {
					method, path, _ := strings.Cut(action, " ")
					path = strings.Replace(path, "resourceGroups", "resourcegroups", 1)
					switch {
					case strings.HasSuffix(path, "/instance"):
						return 200, jsonOf(obj{"tenant_discovery_endpoint": "https://login.microsoftonline.com/t/v2.0/.well-known/openid-configuration", "metadata": []obj{{"preferred_network": "login.microsoftonline.com", "preferred_cache": "login.windows.net", "aliases": []string{"login.microsoftonline.com"}}}})
					case strings.HasSuffix(path, "/openid-configuration"):
						base := "https://login.microsoftonline.com/11111111-1111-1111-1111-111111111111"
						return 200, jsonOf(obj{"authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "issuer": base + "/v2.0"})
					case strings.HasSuffix(path, "/token"):
						return 200, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
					case r.URL.Host == "prices.azure.com":
						item := func(product, sku string, price float64) obj {
							return obj{"currencyCode": "USD", "unitOfMeasure": "1 Hour", "productName": product, "skuName": sku, "retailPrice": price}
						}
						return 200, jsonOf(obj{"Items": []obj{item("Dsv5 Series Windows", "D2s v5", 0.188), item("Dsv5 Series", "D2s v5 Spot", 0.02), item("Dsv5 Series", "D2s v5", 0.096)}})
					case method == "HEAD":
						return 404, ""
					case method == "PUT" && path == group:
						f.has(body, `"kaji-node":"`+testNode+`"`)
						f.created = true
						return 201, "{}"
					case method == "PUT" && path == deployment:
						f.has(body, encodedUserData, "ssh-ed25519 TEST", "Standard_D2s_v5", `"diskGB":{"value":40}`)
						return 201, `{"properties":{"provisioningState":"Succeeded"}}`
					case !f.created:
						return 404, `{"error":{"code":"ResourceGroupNotFound","message":"none"}}`
					case method == "GET" && path == group:
						return 200, jsonOf(obj{"tags": obj{"kaji-node": testNode}, "properties": obj{"provisioningState": "Succeeded"}})
					case method == "GET" && path == deployment:
						return 200, jsonOf(obj{"properties": obj{"provisioningState": "Succeeded", "outputs": obj{"address": obj{"type": "String", "value": testAddress}}}})
					case method == "DELETE" && path == group:
						f.created, f.deleted = false, "kaji-node-"+testNode
						return 200, ""
					}
					return f.unexpected(action, body)
				}
			},
		},
		{
			provider: "aliyun", credentials: map[string]string{"accessKeyId": "id", "accessKeySecret": "secret"}, spec: network,
			arch: amd64, image: "ubuntu_24_04", price: protocol.CloudPrice{Known: true, Hourly: 0.7, Currency: "CNY"}, deleted: "i-node",
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				instance := func(id, node string) obj {
					return obj{"InstanceId": id, "PublicIpAddress": obj{"IpAddress": []string{testAddress}}, "Tags": obj{"Tag": []obj{{"TagKey": "kaji-node", "TagValue": node}}}}
				}
				return func(action string, r *http.Request, body string) (int, string) {
					request := r.URL.RawQuery + "&" + body
					switch action {
					case "DescribeInstanceTypes":
						return 200, `{"InstanceTypes":{"InstanceType":[{"InstanceTypeId":"ecs.g7.large","CpuArchitecture":"X86"}]}}`
					case "DescribeImageFromFamily":
						f.has(request, "acs:ubuntu_24_04_x64")
						return 200, `{"Image":{"ImageId":"ubuntu_24_04"}}`
					case "DescribePrice":
						return 200, `{"PriceInfo":{"Price":{"TradePrice":0.7,"Currency":"CNY"}}}`
					case "RunInstances":
						f.has(request, encodedUserData, "kaji-node-"+testNode, "subnet-1", "sg-1", "PostPaid", testNode)
						f.created = true
						return 200, `{}`
					case "DescribeInstances":
						list := []obj{instance("i-foreign", "another")}
						if f.created {
							list = append(list, instance("i-node", testNode))
						}
						return 200, jsonOf(obj{"Instances": obj{"Instance": list}})
					case "DeleteInstance":
						f.has(request, "Force=true")
						q, _ := url.ParseQuery(request)
						f.created, f.deleted = false, q.Get("InstanceId")
						return 200, `{}`
					}
					return f.unexpected(action, request)
				}
			},
		},
		{
			provider: "tencent", credentials: map[string]string{"secretId": "id", "secretKey": "secret"}, spec: protocol.CloudNodeSpec{SecurityGroup: "sg-1"},
			arch: amd64, image: "img-plain", zone: "ap-guangzhou-6", price: protocol.CloudPrice{Known: true, Hourly: 0.45, Currency: "CNY"}, deleted: "ins-node",
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				instance := func(id, node string) obj {
					return obj{"InstanceId": id, "InstanceState": "RUNNING", "PublicIpAddresses": []string{testAddress}, "Tags": []obj{{"Key": "kaji-node", "Value": node}}}
				}
				image := func(id, os string, cloudInit bool) obj {
					return obj{"ImageId": id, "OsName": os, "Architecture": "x86_64", "IsSupportCloudinit": cloudInit}
				}
				answer := func(v obj) (int, string) { return 200, jsonOf(obj{"Response": v}) }
				return func(action string, r *http.Request, body string) (int, string) {
					switch action {
					case "DescribeInstanceTypeConfigs":
						return answer(obj{"InstanceTypeConfigSet": []obj{{"Zone": "ap-guangzhou-6"}}})
					case "DescribeImages":
						return answer(obj{"ImageSet": []obj{image("img-old", "Ubuntu 22.04", true), image("img-bare", "Ubuntu 24.04", false), image("img-gpu", "Ubuntu 24.04 with driver", true), image("img-plain", "Ubuntu 24.04 LTS", true)}})
					case "InquiryPriceRunInstances":
						return answer(obj{"Price": obj{"InstancePrice": obj{"UnitPrice": 0.5, "UnitPriceDiscount": 0.45, "ChargeUnit": "HOUR"}}})
					case "RunInstances":
						f.has(body, encodedUserData, `"ClientToken":"kaji-node-`+testNode, "sg-1", `"Value":"`+testNode+`"`, "POSTPAID_BY_HOUR")
						f.created = true
						return answer(obj{})
					case "DescribeInstances":
						list := []obj{instance("ins-foreign", "another")}
						if f.created {
							list = append(list, instance("ins-node", testNode))
						}
						return answer(obj{"InstanceSet": list})
					case "TerminateInstances":
						var in struct{ InstanceIds []string }
						_ = json.Unmarshal([]byte(body), &in)
						f.created, f.deleted = false, strings.Join(in.InstanceIds, ",")
						return answer(obj{})
					}
					return f.unexpected(action, body)
				}
			},
		},
		{
			provider: "volcengine", credentials: map[string]string{"accessKeyId": "id", "secretAccessKey": "secret"}, spec: network,
			arch: amd64, image: "image-plain", zone: "cn-beijing-a", deleted: "i-node",
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				instance := func(id, node string) obj {
					return obj{"InstanceId": id, "Status": "RUNNING", "EipAddress": obj{"IpAddress": testAddress}, "Tags": []obj{{"Key": "kaji-node", "Value": node}}}
				}
				answer := func(v obj) (int, string) {
					return 200, jsonOf(obj{"ResponseMetadata": obj{"RequestId": "r"}, "Result": v})
				}
				return func(action string, r *http.Request, body string) (int, string) {
					request := r.URL.RawQuery + "&" + body
					switch action {
					case "DescribeSubnetAttributes":
						return answer(obj{"SubnetId": "subnet-1", "ZoneId": "cn-beijing-a"})
					case "DescribeImages":
						image := func(id, name, version string) obj {
							return obj{"ImageId": id, "ImageName": name, "PlatformVersion": version, "Architecture": "amd64"}
						}
						return answer(obj{"Images": []obj{image("image-old", "Ubuntu", "22.04"), image("image-gpu", "Ubuntu 24.04 with GPU driver", "24.04"), image("image-plain", "Ubuntu 24.04 64 bit", "24.04")}})
					case "RunInstances":
						f.has(request, encodedUserData, "kaji-node-"+testNode, "subnet-1", "sg-1", "PostPaid", testNode)
						f.created = true
						return answer(obj{})
					case "DescribeInstances":
						list := []obj{instance("i-foreign", "another")}
						if f.created {
							list = append(list, instance("i-node", testNode))
						}
						return answer(obj{"Instances": list})
					case "DeleteInstance":
						q, _ := url.ParseQuery(request)
						f.created, f.deleted = false, q.Get("InstanceId")
						return answer(obj{})
					}
					return f.unexpected(action, request)
				}
			},
		},
	}
}

// TestClouds takes a machine through its life at every provider. Each fake also lists a machine of someone else, whatever the filter asked for.
func TestClouds(t *testing.T) {
	cases := cloudCases(t)
	if len(cases) != len(catalog) {
		t.Fatalf("%d providers are tested, %d exist", len(cases), len(catalog))
	}
	for _, c := range cases {
		t.Run(c.provider, func(t *testing.T) {
			ctx := t.Context()
			e, err := lookup(c.provider)
			if err != nil {
				t.Fatal(err)
			}
			credentials, err := e.checkCredentials(c.credentials)
			if err != nil {
				t.Fatal(err)
			}
			fake := &fakeCloud{t: t}
			fake.handle = c.fake(fake)
			p, err := e.open(credentials, &http.Client{Transport: fake})
			if err != nil {
				t.Fatal(err)
			}
			c.spec.Provider = c.provider
			spec, err := e.complete(c.spec)
			if err != nil {
				t.Fatal(err)
			}
			offer, err := p.Offer(ctx, spec)
			if err != nil {
				t.Fatal(err)
			}
			if offer.Price.Note == "" {
				t.Error("the price does not say what it leaves out")
			}
			offer.Price.Note = ""
			spec.Zone = c.zone
			if want := (Offer{Spec: spec, Arch: c.arch, Image: c.image, Price: c.price}); offer != want {
				t.Fatalf("offer = %+v, want %+v", offer, want)
			}
			if fake.created {
				t.Fatal("an offer created a machine")
			}
			r := Request{NodeID: testNode, Spec: offer.Spec, Arch: offer.Arch, Image: offer.Image}
			if m, err := p.Find(ctx, r); err != nil || m != nil {
				t.Fatalf("before the request: %+v %v", m, err)
			}
			if err := p.Destroy(ctx, r); err != nil || fake.deleted != "" {
				t.Fatalf("destroying nothing deleted %q: %v", fake.deleted, err)
			}
			create := r
			create.UserData, create.PublicKey = testUserData, "ssh-ed25519 TEST"
			for range 2 { // a repeated request is not an error
				if err := p.Create(ctx, create); err != nil {
					t.Fatal(err)
				}
			}
			if m, err := p.Find(ctx, r); err != nil || m == nil || m.Address != testAddress || m.Failure != "" {
				t.Fatalf("machine = %+v %v", m, err)
			}
			if err := p.Destroy(ctx, r); err != nil {
				t.Fatal(err)
			}
			if fake.deleted != c.deleted {
				t.Fatalf("deleted %q, want %q", fake.deleted, c.deleted)
			}
			if m, err := p.Find(ctx, r); err != nil || m != nil {
				t.Fatalf("after the destruction: %+v %v", m, err)
			}
		})
	}
}

// TestCloudErrorsAreNotAbsence: if a failed lookup looked like a missing machine, the daemon would forget machines that cost money.
func TestCloudErrorsAreNotAbsence(t *testing.T) {
	for _, c := range cloudCases(t) {
		t.Run(c.provider, func(t *testing.T) {
			e, _ := lookup(c.provider)
			fake := &fakeCloud{t: t, created: true}
			answer := c.fake(fake)
			fake.handle = func(action string, r *http.Request, body string) (int, string) {
				if strings.Contains(r.URL.Host, "oauth2.") || strings.Contains(r.URL.Host, "login.") {
					return answer(action, r, body)
				}
				switch c.provider {
				case "aws":
					return 403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>denied</Message></Error></Errors></Response>`
				case "tencent":
					return 200, `{"Response":{"Error":{"Code":"UnauthorizedOperation","Message":"denied"}}}`
				case "volcengine":
					return 403, `{"ResponseMetadata":{"Error":{"Code":"AccessDenied","Message":"denied"}}}`
				}
				return 403, `{"Code":"Forbidden","Message":"denied","error":{"code":403,"message":"denied"}}`
			}
			p, err := e.open(c.credentials, &http.Client{Transport: fake})
			if err != nil {
				t.Fatal(err)
			}
			c.spec.Provider = c.provider
			spec, err := e.complete(c.spec)
			if err != nil {
				t.Fatal(err)
			}
			spec.Zone = c.zone
			r := Request{NodeID: testNode, Spec: spec}
			if m, err := p.Find(t.Context(), r); err == nil {
				t.Errorf("a refused lookup found %+v without an error", m)
			}
			if err := p.Destroy(t.Context(), r); err == nil {
				t.Error("a refused lookup counts as destroyed")
			}
		})
	}
}

func TestCompleteSpec(t *testing.T) {
	aws, _ := lookup("aws")
	aliyun, _ := lookup("aliyun")
	s, err := aws.complete(protocol.CloudNodeSpec{Provider: "aws"})
	if err != nil || s.Region != "ap-northeast-1" || s.InstanceType != "t3.large" || s.DiskGB != defaultDiskGB || s.IdleMinutes != defaultIdleMinutes {
		t.Fatalf("defaults = %+v %v", s, err)
	}
	if s, err := aws.complete(protocol.CloudNodeSpec{IdleMinutes: protocol.CloudIdleNever}); err != nil || s.IdleMinutes != protocol.CloudIdleNever {
		t.Fatalf("never = %+v %v", s, err)
	}
	for name, bad := range map[string]protocol.CloudNodeSpec{
		"region with a host": {Region: "evil.example"}, "region with a path": {Region: "a/b"}, "quote": {InstanceType: "t3'large"},
		"small disk": {DiskGB: 5}, "huge disk": {DiskGB: 5000}, "short idle": {IdleMinutes: 1}, "negative idle": {IdleMinutes: -2},
	} {
		if s, err := aws.complete(bad); err == nil {
			t.Errorf("%s was accepted: %+v", name, s)
		}
	}
	if _, err := aliyun.complete(protocol.CloudNodeSpec{Subnet: "vsw-1"}); err == nil || !strings.Contains(err.Error(), "security group") {
		t.Errorf("a missing security group: %v", err)
	}
}

func TestCheckCredentials(t *testing.T) {
	aws, _ := lookup("aws")
	if _, err := aws.checkCredentials(map[string]string{"accessKeyId": "a"}); err == nil {
		t.Error("a missing secret was accepted")
	}
	_, err := aws.checkCredentials(map[string]string{"accessKeyId": "a", "secretAccessKey": "s3cret", "sessionToken": "t0ken"})
	if err == nil || strings.Contains(err.Error(), "t0ken") || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("an unknown field: %v", err)
	}
	if _, err := newGCP(map[string]string{"serviceAccount": `{"type":"external_account","credential_source":{"executable":{"command":"touch /tmp/x"}}}`}, http.DefaultClient); err == nil {
		t.Error("a credential file that runs a command was accepted")
	}
}

// TestAWSImages: a configured image has to fit the machine. Without one the node takes the account's best image, or Ubuntu, and its disk has the size of the image at least.
func TestAWSImages(t *testing.T) {
	c := cloudCases(t)[0]
	image := func(state, arch string, gb int) string {
		return fmt.Sprintf(`<item><imageId>ami-gold</imageId><imageState>%s</imageState><architecture>%s</architecture><rootDeviceName>/dev/xvda</rootDeviceName><blockDeviceMapping><item><deviceName>/dev/xvda</deviceName><ebs><volumeSize>%d</volumeSize></ebs></item></blockDeviceMapping></item>`, state, arch, gb)
	}
	for name, tc := range map[string]struct {
		named  bool
		images string
		disk   string // empty when no node is offered
		note   string
	}{
		"fits":             {true, image("available", "x86_64", 30), "40", ""},
		"too large":        {true, image("available", "x86_64", 60), "", "at least 60 GB"},
		"other arch":       {true, image("available", "arm64", 30), "", "it is for arm64"},
		"not ready":        {true, image("pending", "x86_64", 30), "", "it is pending"},
		"not present":      {true, "", "", "no such image"},
		"chosen":           {false, image("available", "x86_64", 60), "60", ""},
		"chosen from none": {false, image("available", "arm64", 60), "40", ""},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeCloud{t: t}
			plain := c.fake(fake)
			run := ""
			fake.handle = func(action string, r *http.Request, body string) (int, string) {
				switch action {
				case "DescribeImages":
					if !tc.named && !strings.Contains(body, "ami-gold") {
						fake.has(body, "Owner.1=self", "kaji-layers")
					}
					return 200, `<DescribeImagesResponse><imagesSet>` + tc.images + `</imagesSet></DescribeImagesResponse>`
				case "RunInstances":
					run = body
					return 200, `<RunInstancesResponse/>`
				}
				return plain(action, r, body)
			}
			e, err := lookup("aws")
			if err != nil {
				t.Fatal(err)
			}
			p, err := e.open(c.credentials, &http.Client{Transport: fake})
			if err != nil {
				t.Fatal(err)
			}
			config := protocol.CloudProviderConfig{}
			if tc.named {
				config = protocol.CloudProviderConfig{Image: "gold", Images: map[string]string{"gold": "ami-gold"}}
			}
			spec, err := e.complete(protocol.CloudNodeSpec{Provider: "aws", Image: e.defaultImage(config)})
			if err != nil {
				t.Fatal(err)
			}
			offer, err := p.Offer(t.Context(), spec)
			if err != nil {
				t.Fatal(err)
			}
			if tc.named {
				offer, err = e.image(t.Context(), p, config, offer)
			}
			if tc.disk == "" {
				if err == nil || !strings.Contains(err.Error(), tc.note) {
					t.Fatalf("err = %v, want %q", err, tc.note)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Create(t.Context(), Request{NodeID: testNode, Spec: offer.Spec, Arch: offer.Arch, Image: offer.Image, UserData: testUserData}); err != nil {
				t.Fatal(err)
			}
			form, _ := url.ParseQuery(run)
			device, disk, started := form.Get("BlockDeviceMapping.1.DeviceName"), form.Get("BlockDeviceMapping.1.Ebs.VolumeSize"), form.Get("ImageId")
			want, wantDevice := "ami-gold", "/dev/xvda"
			if name == "chosen from none" {
				want, wantDevice = c.image, "/dev/sda1"
			}
			if device != wantDevice || disk != tc.disk || started != want {
				t.Fatalf("started %s with %s GB on %s", started, disk, device)
			}
			if form.Get("CreditSpecification.CpuCredits") != "standard" {
				t.Error("a burstable machine may bill for more than its price")
			}
		})
	}
}

// TestAWSPause: a stopped machine is still there, without an address, and can be started again.
func TestAWSPause(t *testing.T) {
	state := "running"
	fake := &fakeCloud{t: t}
	fake.handle = func(action string, _ *http.Request, body string) (int, string) {
		switch action {
		case "DescribeInstances":
			return 200, `<DescribeInstancesResponse><reservationSet><item><instancesSet><item><instanceId>i-node</instanceId><instanceState><name>` + state + `</name></instanceState><tagSet><item><key>kaji-node</key><value>` + testNode + `</value></item></tagSet></item></instancesSet></item></reservationSet></DescribeInstancesResponse>`
		case "StopInstances":
			fake.has(body, "i-node")
			state = "stopped"
			return 200, `<StopInstancesResponse/>`
		case "StartInstances":
			fake.has(body, "i-node")
			state = "pending"
			return 200, `<StartInstancesResponse/>`
		}
		return fake.unexpected(action, body)
	}
	p, err := newAWS(map[string]string{"accessKeyId": "AKIATEST", "secretAccessKey": "secret"}, &http.Client{Transport: fake})
	if err != nil {
		t.Fatal(err)
	}
	r := Request{NodeID: testNode, Spec: protocol.CloudNodeSpec{Region: "us-east-1"}}
	for _, step := range []struct {
		do      func(context.Context, Request) error
		stopped bool
	}{{p.(Pauser).Stop, true}, {p.(Pauser).Start, false}} {
		if err := step.do(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if m, err := p.Find(t.Context(), r); err != nil || m == nil || m.Stopped != step.stopped {
			t.Fatalf("machine = %+v %v, want stopped = %v", m, err, step.stopped)
		}
	}
}

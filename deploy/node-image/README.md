# Images of cloud nodes

A cloud node starts from an image that already has the tools, so that it is ready sooner. An image is the layer `base` (the agent CLIs `everyapi`, `claude`, `codex` and `agy`, `gh`, Git and what builds need everywhere) and any of `go`, `node`, `rust` and `python`. It never holds credentials: each node gets keys of its own on its first start.

Images only save time. A node runs the same `packages/daemon/cloud/toolchain.sh` when it starts and installs what its image lacks, and without any image it starts from Ubuntu 24.04.

```sh
./build.sh ap-northeast-1 base         # with packer, the aws CLI, jq and curl
./build.sh ap-northeast-1 base,go
```

`build.sh` asks the publishers for the current versions of the tools and builds only if the newest image was made with other ones, with another script or in another month. It checks every tool, builds a program with every toolchain, and then removes all but the newest two images of the same layers. The daemon finds the images by their `kaji-layers` tag and takes the one with the most of the layers a node needs; `cloud.aws.images` and `cloud.aws.image` name another one.

## In GitHub Actions

`.github/workflows/node-image.yml` does this every day and whenever the script changes, once these repository variables exist:

| Variable | Value |
| --- | --- |
| `KAJI_NODE_IMAGE_ROLE` | ARN of an AWS role that trusts GitHub's OIDC provider for this repository |
| `KAJI_NODE_IMAGE_REGION` | the region, `ap-northeast-1` if it is not set |
| `KAJI_NODE_IMAGE_LAYERS` | a JSON list, `["base", "base,go"]` if it is not set |

The role needs the [permissions of Packer's amazon-ebs builder](https://developer.hashicorp.com/packer/integrations/hashicorp/amazon#iam-task-or-instance-role), and `ec2:DeregisterImage` and `ec2:DeleteSnapshot`. The daemon's own credentials need only `ec2:DescribeImages` of these.

## A new image has to pass this

`kaji cloud create --layers go --repo <repository>` on the new image, until `kaji cloud list` shows the node as ready without anything missing, and `go build ./apps/cli` in the clone.

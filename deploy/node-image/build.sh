#!/usr/bin/env bash
# Builds the image of cloud nodes for a set of layers, unless the newest one already has the current versions of all tools.
#
#   build.sh [--force] REGION LAYERS      such as: build.sh ap-northeast-1 base,go
#
# It needs packer, the aws CLI with credentials in its usual places, jq and curl. The daemon finds the image by its kaji-layers tag; nothing has to be configured.
set -euo pipefail
cd "$(dirname "$0")"
script=../../packages/daemon/cloud/toolchain.sh

force=
[ "${1:-}" = --force ] && force=1 && shift
[ $# -eq 2 ] || { sed -n '4p' "$0" >&2; exit 2; }
region=$1 layers=$2
case ",$layers," in ,base,*) ;; *) echo "the first layer has to be base" >&2; exit 2 ;; esac

# The month brings in the updates of Ubuntu's own packages, which have no version here.
latest=$(bash "$script" latest ${layers//,/ } | grep -v '^\(system\|python\):')
version=$({ cat "$script" node-image.pkr.hcl verify.sh; echo "$latest"; date -u +%Y-%m; } | sha256sum | cut -c 1-12)
echo "$latest"

images() {
	aws ec2 describe-images --region "$region" --owners self --filters "Name=tag:kaji-layers,Values=$(sed 's/,/\\,/g' <<<"$layers")" "Name=tag:kaji-built-by,Values=deploy/node-image" --output json |
		jq -r --arg layers "$layers" '[.Images[] | select(any(.Tags[]; .Key == "kaji-layers" and .Value == $layers))] | sort_by(.CreationDate) | reverse[] | [.ImageId, .State, (.Tags[] | select(.Key == "kaji-version").Value)] | @tsv'
}

if [ -z "$force" ] && images | awk -v v="$version" '$2 == "available" && $3 == v {found = 1} END {exit !found}'; then
	echo "The image for $layers in $region is up to date ($version)."
	exit 0
fi

packer init node-image.pkr.hcl
packer build -color=false -var "region=$region" -var "layers=$layers" -var "version=$version" node-image.pkr.hcl

# The one before stays, for nodes that are being created from it. Each older one only costs money.
images | awk '$2 == "available" {print $1}' | tail -n +3 | while read -r image; do
	snapshots=$(aws ec2 describe-images --region "$region" --image-ids "$image" --query 'Images[].BlockDeviceMappings[].Ebs.SnapshotId' --output text)
	aws ec2 deregister-image --region "$region" --image-id "$image"
	for snapshot in $snapshots; do aws ec2 delete-snapshot --region "$region" --snapshot-id "$snapshot"; done
	echo "removed the old image $image"
done

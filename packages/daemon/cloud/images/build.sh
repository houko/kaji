#!/usr/bin/env bash
# Makes the images that cloud nodes start from: base on Ubuntu, and one thin layer per language on base.
#
#   build.sh aws|gcp [--arch amd64|arm64] [--check] [--force] [LAYER...]
#
# Without layers it makes all of them. An image is made only when its content would differ from the newest one: when a tool has a new version, provision.sh or kaji.pkr.hcl changed, Ubuntu has a new image, or base was made again. --check only says which are outdated, and exits with 3 when any is. --force makes them anyway. The two newest images of a layer are kept.
#
# It works in the account that the aws or gcloud command is signed in to, and needs packer and jq.
#   KAJI_IMAGE_REGION   default ap-northeast-1 at aws and asia-northeast1 at gcp
#   KAJI_IMAGE_PROJECT  Google Cloud project; default: the one gcloud is set to
#   KAJI_IMAGE_ZONE     Google Cloud zone; default: zone b of the region
#   KAJI_IMAGE_SUBNET   subnet of the machine that builds; default: that of the default network
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
all=(base go node rust python)
keep=2

fail() { echo "build: $*" >&2; exit 1; }
say() { echo "build: $*" >&2; }
digest() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | cut -c1-16; }

# The name of an image ends in the time it was made, so names sort by age.
# newest LAYER prints the ID and fingerprint of its newest image, or nothing. images LAYER prints the IDs of all, newest first. remove ID deletes one.
aws_images() {
  aws ec2 describe-images --region "$region" --owners self --filters "Name=tag:kaji-image,Values=kaji-$1-$arch" Name=state,Values=available --output json |
    jq -r '.Images | sort_by(.Name) | reverse[] | [.ImageId, ((.Tags // [])[] | select(.Key == "kaji-fingerprint") | .Value)] | join(" ")'
}
aws_remove() { aws ec2 deregister-image --region "$region" --image-id "$1" --delete-associated-snapshots >/dev/null; }
aws_ubuntu() { aws ssm get-parameter --region "$region" --name "/aws/service/canonical/ubuntu/server/24.04/stable/current/$arch/hvm/ebs-gp3/ami-id" --query Parameter.Value --output text; }

gcp_images() {
  gcloud compute images list --project "$project" --no-standard-images --filter "labels.kaji-image=kaji-$1-$arch AND status=READY" --format json |
    jq -r 'sort_by(.name) | reverse[] | [.name, (.labels["kaji-fingerprint"] // "")] | join(" ")'
}
gcp_remove() { gcloud compute images delete "$1" --project "$project" --quiet; }
gcp_ubuntu() { gcloud compute images describe-from-family "ubuntu-2404-lts-$arch" --project ubuntu-os-cloud --format 'value(name)'; }

newest() { "${cloud}_images" "$1" | awk 'NR == 1'; }

prune() {
  local id
  "${cloud}_images" "$1" | awk -v keep="$keep" 'NR > keep { print $1 }' | while read -r id; do
    say "removing the old image $id"
    "${cloud}_remove" "$id" </dev/null
  done
}

# layer NAME PARENT PARENT_FINGERPRINT PARENT_PROJECT makes one layer unless it is current.
layer() {
  local name=$1 parent=$2 parent_fingerprint=$3 parent_project=$4 versions=$work/$1.versions fingerprint current
  bash "$here/provision.sh" versions "$name" >"$versions"
  fingerprint=$(cat "$here/provision.sh" "$here/kaji.pkr.hcl" "$versions" <(echo "$parent_fingerprint") | digest)
  current=$(newest "$name")
  if [ "${current#* }" = "$fingerprint" ] && [ -z "$force" ]; then
    say "$name is current: ${current% *}"
    return
  fi
  if [ -n "$check" ]; then
    say "$name is outdated: $(tr '\n' ',' <"$versions" | sed 's/,$//; s/,/, /g')"
    touch "$work/outdated"
    return
  fi
  say "making $name on $parent"
  packer build -color=false -only="$builder.node" \
    -var "layer=$name" -var "arch=$arch" -var "fingerprint=$fingerprint" -var "versions=$versions" \
    -var "parent=$parent" -var "parent_project=$parent_project" -var "region=$region" -var "zone=$zone" \
    -var "project=$project" -var "subnet=${KAJI_IMAGE_SUBNET:-}" -var "machine_type=$machine_type" \
    "$here/kaji.pkr.hcl" | sed "s/^/[$name] /"
  prune "$name"
  say "$name is ready: $(newest "$name")"
}

cloud=${1:-}
[ $# -eq 0 ] || shift
arch=amd64 check='' force='' project='' zone=''
layers=()
while [ $# -gt 0 ]; do
  case "$1" in
    --arch) arch=${2:-}; shift ;;
    --check) check=1 ;;
    --force) force=1 ;;
    -*) fail "unknown option $1" ;;
    *) [[ " ${all[*]} " == *" $1 "* ]] || fail "unknown layer $1; choose from ${all[*]}"; layers+=("$1") ;;
  esac
  shift
done
[ ${#layers[@]} -gt 0 ] || layers=("${all[@]}")
[[ $arch == amd64 || $arch == arm64 ]] || fail "--arch takes amd64 or arm64"

need=(jq curl)
[ -n "$check" ] || need+=(packer)
case "$cloud" in
  aws)
    need+=(aws) builder=amazon-ebs region=${KAJI_IMAGE_REGION:-ap-northeast-1} machine_type=t3.large
    [ "$arch" = amd64 ] || machine_type=t4g.large
    ;;
  gcp)
    need+=(gcloud) builder=googlecompute region=${KAJI_IMAGE_REGION:-asia-northeast1} machine_type=e2-standard-2
    [ "$arch" = amd64 ] || machine_type=c4a-standard-2
    zone=${KAJI_IMAGE_ZONE:-$region-b}
    ;;
  *) fail "usage: build.sh aws|gcp [--arch amd64|arm64] [--check] [--force] [LAYER...]" ;;
esac
for tool in "${need[@]}"; do command -v "$tool" >/dev/null || fail "$tool is not installed"; done

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
if [ "$cloud" = aws ]; then
  aws sts get-caller-identity >/dev/null || fail "the aws command is not signed in"
  # Packer does not know every way in which the aws command can be signed in.
  if [ -z "$check" ]; then
    credentials=$(aws configure export-credentials --format env)
    eval "$credentials"
  fi
else
  project=${KAJI_IMAGE_PROJECT:-$(gcloud config get-value project 2>/dev/null)}
  [ -n "$project" ] || fail "set KAJI_IMAGE_PROJECT to the Google Cloud project of the nodes"
  PKR_VAR_gcp_access_token=$(gcloud auth print-access-token) || fail "the gcloud command is not signed in"
  export PKR_VAR_gcp_access_token
fi
say "$cloud ${project:+$project }$region $arch"
[ -n "$check" ] || packer init "$here/kaji.pkr.hcl" >/dev/null

# The languages go on base, so it comes first even when it was not asked for.
ubuntu=$("${cloud}_ubuntu")
[ -n "$ubuntu" ] || fail "there is no Ubuntu image"
layer base "$ubuntu" "$ubuntu" ubuntu-os-cloud
base=$(newest base)
if [ -z "$base" ]; then
  [ -n "$check" ] || fail "the base image is not listed"
  say "the other layers wait for base"
  exit 3
fi

# They do not depend on each other. A subshell each, so that one that fails does not stop the others.
running=()
force_layers=$force
for name in "${layers[@]}"; do
  [ "$name" != base ] || continue
  (
    set -euo pipefail
    force=$force_layers
    layer "$name" "${base% *}" "${base#* }" "$project"
  ) &
  running+=("$!:$name")
done
failed=()
for job in ${running[@]+"${running[@]}"}; do wait "${job%%:*}" || failed+=("${job#*:}"); done
[ ${#failed[@]} -eq 0 ] || fail "failed: ${failed[*]}"
[ ! -e "$work/outdated" ] || exit 3

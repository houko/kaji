# One image layer of the cloud nodes, at one provider. build.sh fills the variables; nothing here is a credential, and none may be passed to a provisioner.

packer {
  required_plugins {
    amazon = {
      source  = "github.com/hashicorp/amazon"
      version = "~> 1.3"
    }
    googlecompute = {
      source  = "github.com/hashicorp/googlecompute"
      version = "~> 1.1"
    }
  }
}

variable "layer" { type = string }
variable "arch" { type = string }
variable "fingerprint" { type = string }
variable "versions" {
  type        = string
  description = "File with the versions to install"
}
variable "parent" {
  type        = string
  description = "Image this layer goes on: Ubuntu for base, base for the languages"
}
variable "parent_project" {
  type    = string
  default = ""
}
variable "region" { type = string }
variable "zone" {
  type    = string
  default = ""
}
variable "project" {
  type    = string
  default = ""
}
variable "subnet" {
  type    = string
  default = ""
}
variable "machine_type" { type = string }
variable "gcp_access_token" {
  type      = string
  default   = ""
  sensitive = true
}

locals {
  family = "kaji-${var.layer}-${var.arch}"
  name   = "${local.family}-${formatdate("YYYYMMDDhhmmss", timestamp())}"
  # The smallest disk a node can have, see minDiskGB.
  disk_gb = 20
}

source "amazon-ebs" "node" {
  region                      = var.region
  instance_type               = var.machine_type
  source_ami                  = var.parent
  subnet_id                   = var.subnet
  associate_public_ip_address = true
  ssh_username                = "ubuntu"
  ami_name                    = local.name
  ami_description             = "Kaji cloud node, layer ${var.layer}"
  imds_support                = "v2.0"
  metadata_options {
    http_tokens = "required"
  }
  launch_block_device_mappings {
    device_name           = "/dev/sda1"
    volume_size           = local.disk_gb
    volume_type           = "gp3"
    delete_on_termination = true
  }
  tags = {
    Name             = local.name
    kaji-image       = local.family
    kaji-fingerprint = var.fingerprint
  }
  snapshot_tags = {
    Name       = local.name
    kaji-image = local.family
  }
  run_tags = {
    Name = "build-${local.name}"
  }
}

source "googlecompute" "node" {
  project_id              = var.project
  access_token            = var.gcp_access_token
  zone                    = var.zone
  machine_type            = var.machine_type
  subnetwork              = var.subnet
  source_image            = var.parent
  source_image_project_id = [var.parent_project]
  disk_size               = local.disk_gb
  disk_type               = startswith(var.machine_type, "c4") ? "hyperdisk-balanced" : "pd-balanced"
  ssh_username            = "packer"
  # The machine that builds an image needs no access to the project.
  disable_default_service_account = true
  image_name                      = local.name
  image_family                    = local.family
  image_description               = "Kaji cloud node, layer ${var.layer}"
  image_storage_locations         = [var.region]
  image_labels = {
    kaji-image       = local.family
    kaji-fingerprint = var.fingerprint
  }
}

build {
  sources = ["source.amazon-ebs.node", "source.googlecompute.node"]

  provisioner "file" {
    source      = "${path.root}/provision.sh"
    destination = "/tmp/provision.sh"
  }
  provisioner "file" {
    source      = var.versions
    destination = "/tmp/versions"
  }
  provisioner "shell" {
    inline = [
      "cloud-init status --wait >/dev/null || [ $? -eq 2 ]",
      "sudo KAJI_VERSIONS=/tmp/versions bash /tmp/provision.sh install ${var.layer}",
      "sudo bash /tmp/provision.sh seal",
    ]
  }
}

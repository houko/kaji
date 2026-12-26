packer {
  required_plugins {
    amazon = {
      source  = "github.com/hashicorp/amazon"
      version = ">= 1.3.0, < 2.0.0"
    }
  }
}

variable "region" { type = string }
variable "layers" {
  type        = string
  description = "Layers of packages/daemon/cloud/toolchain.sh, separated by commas; the first is base"
}
variable "version" {
  type        = string
  description = "What build.sh worked out from the script and the current versions of its tools"
}
variable "instance_type" {
  type    = string
  default = "t3.medium"
}
variable "disk_gb" {
  type    = number
  default = 12
}

locals {
  layers = replace(var.layers, ",", " ")
  tags = {
    Name          = "kaji-node ${var.layers}"
    kaji-layers   = var.layers
    kaji-version  = var.version
    kaji-built-by = "deploy/node-image"
  }
}

source "amazon-ebs" "node" {
  region                                    = var.region
  instance_type                             = var.instance_type
  ssh_username                              = "ubuntu"
  temporary_security_group_source_public_ip = true
  ami_name                                  = "kaji-node-${replace(var.layers, ",", "-")}-${var.version}-{{timestamp}}"
  ami_description                           = "Kaji cloud node with ${local.layers}; holds no credentials"
  tags                                      = local.tags
  snapshot_tags                             = local.tags
  run_tags                                  = { Name = "kaji node image build" }
  imds_support                              = "v2.0"

  source_ami_filter {
    owners      = ["099720109477"] # Canonical
    most_recent = true
    filters = {
      name                = "ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-*"
      virtualization-type = "hvm"
      root-device-type    = "ebs"
    }
  }
  launch_block_device_mappings {
    device_name           = "/dev/sda1"
    volume_size           = var.disk_gb
    volume_type           = "gp3"
    delete_on_termination = true
  }
  metadata_options {
    http_endpoint = "enabled"
    http_tokens   = "required"
  }
}

build {
  sources = ["source.amazon-ebs.node"]

  provisioner "file" {
    source      = "${path.root}/../../packages/daemon/cloud/toolchain.sh"
    destination = "/tmp/toolchain.sh"
  }
  provisioner "file" {
    source      = "${path.root}/verify.sh"
    destination = "/tmp/verify.sh"
  }
  provisioner "shell" {
    inline_shebang = "/bin/bash -e"
    inline = [
      "cloud-init status --wait >/dev/null || [ $? -eq 2 ]",
      "sudo bash /tmp/toolchain.sh install ${local.layers}",
      "bash /tmp/toolchain.sh check ${local.layers}",
      "bash /tmp/verify.sh ${local.layers}",
    ]
  }
  # Last: from here on the machine is what every node starts as, without keys, host identity or history of the build.
  provisioner "shell" {
    inline_shebang = "/bin/bash -e"
    inline = [
      "sudo apt-get clean",
      "sudo rm -rf /tmp/toolchain.sh /tmp/verify.sh /var/lib/apt/lists/* /root/.cache /root/.npm /root/.bash_history",
      "sudo cloud-init clean --logs --seed --machine-id",
      "sudo rm -f /etc/ssh/ssh_host_* /root/.ssh/authorized_keys",
      "rm -rf ~/.cache ~/.bash_history ~/.ssh/authorized_keys",
      "sync",
    ]
  }
}

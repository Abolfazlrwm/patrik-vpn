# Example fleet. Usage:
#   export HCLOUD_TOKEN=...            # never commit provider tokens
#   cp terraform.tfvars.example terraform.tfvars
#   terraform init && terraform plan
terraform {
  required_version = ">= 1.6"
  required_providers {
    hcloud = {
      source  = "hetznercloud/hcloud"
      version = "~> 1.48"
    }
  }
}

provider "hcloud" {}

variable "ssh_key_ids" {
  type = list(string)
}

variable "admin_cidrs" {
  type = list(string)
}

variable "nodes" {
  description = "Nodes to create: name => { location, country_code }"
  type = map(object({
    location     = string
    country_code = string
  }))
}

module "node" {
  source       = "../../modules/vpn-node"
  for_each     = var.nodes
  name         = each.key
  location     = each.value.location
  country_code = each.value.country_code
  ssh_key_ids  = var.ssh_key_ids
  admin_cidrs  = var.admin_cidrs
}

output "nodes" {
  value = { for k, m in module.node : k => { ipv4 = m.ipv4, ipv6 = m.ipv6 } }
}

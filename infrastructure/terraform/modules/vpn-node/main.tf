terraform {
  required_version = ">= 1.6"
  required_providers {
    hcloud = {
      source  = "hetznercloud/hcloud"
      version = "~> 1.48"
    }
  }
}

# One VPN node: server + firewall. Configuration of WireGuard, Xray and the node
# agent is done by infrastructure/ansible/vpn-node.yml after creation.
resource "hcloud_firewall" "node" {
  name = "${var.name}-fw"

  rule {
    description = "WireGuard"
    direction   = "in"
    protocol    = "udp"
    port        = tostring(var.wg_port)
    source_ips  = ["0.0.0.0/0", "::/0"]
  }
  rule {
    description = "Latency probe (TCP connect)"
    direction   = "in"
    protocol    = "tcp"
    port        = tostring(var.ping_port)
    source_ips  = ["0.0.0.0/0", "::/0"]
  }
  dynamic "rule" {
    for_each = var.enable_xray ? [1] : []
    content {
      description = "VLESS (Xray)"
      direction   = "in"
      protocol    = "tcp"
      port        = "443"
      source_ips  = ["0.0.0.0/0", "::/0"]
    }
  }
  rule {
    description = "SSH from administrators only"
    direction   = "in"
    protocol    = "tcp"
    port        = "22"
    source_ips  = var.admin_cidrs
  }
  rule {
    description = "node-exporter from monitoring only"
    direction   = "in"
    protocol    = "tcp"
    port        = "9100"
    source_ips  = var.admin_cidrs
  }
}

resource "hcloud_server" "node" {
  name         = var.name
  server_type  = var.server_type
  image        = var.image
  location     = var.location
  ssh_keys     = var.ssh_key_ids
  firewall_ids = [hcloud_firewall.node.id]
  labels = {
    role    = "patrik-vpn-node"
    country = lower(var.country_code)
  }
  public_net {
    ipv4_enabled = true
    ipv6_enabled = true
  }
}

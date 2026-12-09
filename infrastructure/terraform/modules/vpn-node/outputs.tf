output "ipv4" {
  description = "Public IPv4 address (enter it when creating the node in the admin console)"
  value       = hcloud_server.node.ipv4_address
}

output "ipv6" {
  description = "Public IPv6 address"
  value       = hcloud_server.node.ipv6_address
}

output "name" {
  value = hcloud_server.node.name
}

variable "name" {
  description = "Server hostname, e.g. fra-1"
  type        = string
  validation {
    condition     = can(regex("^[a-z0-9-]{1,63}$", var.name))
    error_message = "name must be a lowercase DNS label."
  }
}

variable "country_code" {
  description = "ISO 3166-1 alpha-2 code used for labels"
  type        = string
}

variable "location" {
  description = "Provider location, e.g. fsn1, nbg1, hel1, ash"
  type        = string
}

variable "server_type" {
  description = "Instance type"
  type        = string
  default     = "cx22"
}

variable "image" {
  description = "OS image (Debian 12 or Ubuntu 24.04 are supported by the playbook)"
  type        = string
  default     = "ubuntu-24.04"
}

variable "ssh_key_ids" {
  description = "IDs of SSH keys allowed to log in"
  type        = list(string)
}

variable "admin_cidrs" {
  description = "Networks allowed to reach SSH and node-exporter"
  type        = list(string)
}

variable "wg_port" {
  type    = number
  default = 51820
}

variable "ping_port" {
  type    = number
  default = 51821
}

variable "enable_xray" {
  description = "Open TCP 443 for the VLESS transport"
  type        = bool
  default     = true
}

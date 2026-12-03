terraform {
  required_providers {
    dtcloud = {
      source = "dtcloudnow/dtcloud"
    }
  }
}

# Credentials and region come from the environment. The endpoint defaults to
# production; DTCLOUD_API_URL points the provider to another environment.
#   export DTCLOUD_ACCESS_KEY=...
#   export DTCLOUD_SECRET_KEY=...
#   export DTCLOUD_API_URL=https://console.dt.net.tr/api/v1   # production; change it for another environment
#   export DTCLOUD_REGION_ID=<region/server id>
#
# Or run `terraform-provider-dtcloud configure` once and drop them all.
# Required when the key reaches more than one project in the region; the
# provider's error lists them. Pass it with -var or in terraform.tfvars.
variable "project_id" {
  type    = string
  default = null
}

provider "dtcloud" {
  project_id = var.project_id
}

# The tunnel runs on the router's public address, so the router needs a gateway
# on the external network. There is no flag on the network list that identifies
# it; an existing router names it, `dtcloud_routers` reports it as
# external_network.
variable "external_network_id" {
  type        = string
  description = "ID of the external network the router's gateway sits on."
}

variable "cidr" {
  type        = string
  description = "IPv4 range of the private network the tunnel carries on this side."
  default     = "10.97.0.0/24"
}

# The other side: its public address, the networks behind it, and the key both
# ends authenticate with.
variable "peer_address" {
  type        = string
  description = "Public address or FQDN of the peer gateway."
}

variable "peer_cidrs" {
  type        = list(string)
  description = "Networks behind the peer gateway that the tunnel carries."
}

variable "psk" {
  type        = string
  sensitive   = true
  description = "Pre-shared key. Configure the same one on the peer gateway."
}

resource "dtcloud_network" "app" {
  name = "terraform-vpn-example-app"
  cidr = var.cidr
}

resource "dtcloud_router" "edge" {
  name                = "terraform-vpn-example"
  external_network_id = var.external_network_id
}

# The subnets a VPN carries on this side have to be attached to its router.
resource "dtcloud_router_interface" "app" {
  router_id  = dtcloud_router.edge.id
  network_id = dtcloud_network.app.id
}

resource "dtcloud_vpn" "office" {
  name         = "terraform-vpn-example"
  router_id    = dtcloud_router.edge.id
  peer_address = var.peer_address
  psk          = var.psk

  local_subnet_ids = [dtcloud_network.app.subnet_id]
  peer_cidrs       = var.peer_cidrs

  # Both policies have to match the peer gateway's. Changing either one later
  # replaces the VPN: the platform cannot change a policy a VPN is using.
  ike_policy {
    auth_algorithm       = "sha256"
    encryption_algorithm = "aes-256"
    pfs                  = "group14"
    ike_version          = "v2"
    lifetime             = 28800
  }

  ipsec_policy {
    auth_algorithm       = "sha256"
    encryption_algorithm = "aes-256"
    pfs                  = "group14"
    lifetime             = 3600
  }

  # Probe the peer every 30 seconds and declare it dead after 120.
  dpd_action   = "restart"
  dpd_interval = 30
  dpd_timeout  = 120

  # Not decoration: the subnet has to be on the router when the VPN is created,
  # and the VPN has to be gone before the interface is detached.
  depends_on = [dtcloud_router_interface.app]
}

data "dtcloud_vpn" "office" {
  id = dtcloud_vpn.office.id
}

data "dtcloud_vpns" "all" {
  depends_on = [dtcloud_vpn.office]
}

# What the peer gateway has to connect to.
output "vpn_endpoint" {
  value = dtcloud_vpn.office.external_ip_address
}

# DOWN until the peer gateway answers; ACTIVE once the tunnel is up.
output "status" {
  value = data.dtcloud_vpn.office.status
}

output "local_cidr" {
  value = var.cidr
}

output "ike_policy_id" {
  value = dtcloud_vpn.office.ike_policy[0].id
}

output "vpn_count" {
  value = length(data.dtcloud_vpns.all.vpns)
}

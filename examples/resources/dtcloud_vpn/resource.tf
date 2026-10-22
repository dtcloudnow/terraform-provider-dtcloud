variable "external_network_id" {
  type = string
}

# The other side's pre-shared key. Keep it out of the configuration: pass it with
# -var, TF_VAR_vpn_psk or a gitignored terraform.tfvars.
variable "vpn_psk" {
  type      = string
  sensitive = true
}

# The tunnel runs on the router's public address, so the router needs a gateway.
resource "dtcloud_router" "edge" {
  name                = "edge"
  external_network_id = var.external_network_id
}

resource "dtcloud_network" "app" {
  name = "app"
  cidr = "10.0.10.0/24"
}

resource "dtcloud_router_interface" "app" {
  router_id  = dtcloud_router.edge.id
  network_id = dtcloud_network.app.id
}

# A tunnel from the app network to the office network behind 198.51.100.20.
resource "dtcloud_vpn" "office" {
  name         = "office"
  router_id    = dtcloud_router.edge.id
  peer_address = "198.51.100.20"
  psk          = var.vpn_psk

  local_subnet_ids = [dtcloud_network.app.subnet_id]
  peer_cidrs       = ["192.168.0.0/24"]

  # Both policies have to match what the office gateway is configured with.
  ike_policy {
    auth_algorithm       = "sha256"
    encryption_algorithm = "aes-256"
    pfs                  = "group14"
    ike_version          = "v2"
  }

  ipsec_policy {
    auth_algorithm       = "sha256"
    encryption_algorithm = "aes-256"
    pfs                  = "group14"
  }

  # The subnets have to be on the router when the VPN is created, and the VPN has
  # to be gone before they are detached.
  depends_on = [dtcloud_router_interface.app]
}

# Configure the office gateway to connect to this address.
output "vpn_endpoint" {
  value = dtcloud_vpn.office.external_ip_address
}

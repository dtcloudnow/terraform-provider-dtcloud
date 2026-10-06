# A network with IPAM on: the provider also manages the subnet inside it.
resource "dtcloud_network" "app" {
  name         = "app-net"
  ipam_enabled = true
  cidr         = "10.20.0.0/24"

  gateway_ip      = "10.20.0.1"
  enable_dhcp     = true
  dns_nameservers = ["8.8.8.8", "8.8.4.4"]
}

# A network nothing is routed to: no gateway, so machines on it get no default
# route. Leaving gateway_ip out would let the platform pick one instead.
resource "dtcloud_network" "isolated" {
  name         = "backend-only"
  ipam_enabled = true
  cidr         = "10.30.0.0/24"
  no_gateway   = true
}

# With IPAM off there is no subnet, and addresses are managed outside Terraform.
resource "dtcloud_network" "flat" {
  name         = "flat-net"
  ipam_enabled = false
}

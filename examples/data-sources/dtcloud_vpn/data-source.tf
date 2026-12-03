# Lookup is by id. Use it for a VPN Terraform does not manage, e.g. to hand its
# public address to whoever configures the other side.
data "dtcloud_vpn" "office" {
  id = "8b3d2e61-4c7f-4f0a-a2d9-6e1b5c0f7a93"
}

output "office_vpn_endpoint" {
  value = data.dtcloud_vpn.office.external_ip_address
}

output "office_vpn_status" {
  value = data.dtcloud_vpn.office.status
}

data "dtcloud_vpns" "all" {}

# DOWN means the other side has not answered: not set up yet, or unreachable.
data "dtcloud_vpns" "down" {
  status = "DOWN"
}

output "vpns_waiting_for_their_peer" {
  value = [for v in data.dtcloud_vpns.down.vpns : "${v.name} (${v.peer_address})"]
}

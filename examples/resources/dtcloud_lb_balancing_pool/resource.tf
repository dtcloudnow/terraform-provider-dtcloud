# The whole chain in one call: listener, pool, health monitor and members.
# Most arguments change in place, each through the endpoint of the part it
# belongs to; the protocols, the ports and the probe type rebuild all four.
resource "dtcloud_lb_balancing_pool" "web" {
  lb_id = dtcloud_lb.public.id

  # Front end
  lb_protocol = "HTTP"
  lb_port     = 80

  # Back end
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080
  lb_algorithm          = "ROUND_ROBIN"
  sticky_session        = false

  # Health monitor. `type` is the probe, not a network protocol.
  type                = "HTTP"
  url_path            = "/healthz"
  interval            = 10
  timeout             = 5
  healthy_threshold   = 2
  unhealthy_threshold = 3

  member {
    compute_server_id = dtcloud_vm.web.id
    address           = dtcloud_vm.web.primary_ip
    protocol_port     = 8080
  }
}

package loadbalancer_test

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/acctest"
	"github.com/dtcloudnow/terraform-provider-dtcloud/dtcloud/internal/wait"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// lbConfig builds the whole tree in one config, which also proves the
// dependency ordering works.
func lbConfig(endpoint, lbName, algorithm string, interval int) string {
	return acctest.ProviderConfig(endpoint) + fmt.Sprintf(`
resource "dtcloud_lb" "test" {
  name           = %q
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
  description    = "managed by terraform"
}

resource "dtcloud_lb_listener" "test" {
  lb_id         = dtcloud_lb.test.id
  protocol      = "HTTP"
  protocol_port = 80
  name          = "http-in"
}

resource "dtcloud_lb_pool" "test" {
  lb_id                 = dtcloud_lb.test.id
  listener_id           = dtcloud_lb_listener.test.listener_id
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080
  lb_algorithm          = %q
}

resource "dtcloud_lb_health_monitor" "test" {
  lb_id               = dtcloud_lb.test.id
  pool_id             = dtcloud_lb_pool.test.pool_id
  type                = "HTTP"
  interval            = %d
  timeout             = 5
  healthy_threshold   = 2
  unhealthy_threshold = 3
  url_path            = "/healthz"
}

resource "dtcloud_lb_member" "test" {
  lb_id             = dtcloud_lb.test.id
  pool_id           = dtcloud_lb_pool.test.pool_id
  address           = "10.0.0.11"
  compute_server_id = "vm-1"
  protocol_port     = 8080
  name              = "web-01"
}

data "dtcloud_lb" "test" {
  id = dtcloud_lb.test.id
}

data "dtcloud_lb_vms" "candidates" {
  network_id = "net-1"
}
`, lbName, algorithm, interval)
}

// TestOfflineDtcloudLB_destroyAfterDeletedOutside: a destroy from state saved
// before the load balancer was deleted outside Terraform (as with
// `destroy -refresh=false`) must treat it, and its listener, as already gone.
func TestOfflineDtcloudLB_destroyAfterDeletedOutside(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.ProviderConfig(server.URL) + `
resource "dtcloud_lb" "test" {
  name           = "tf-acc-lb-gone"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}

resource "dtcloud_lb_listener" "test" {
  lb_id         = dtcloud_lb.test.id
  protocol      = "HTTP"
  protocol_port = 80
}
`,
				Check: func(*terraform.State) error {
					// Delete behind Terraform's back, children and all.
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, lb := range api.lbs {
						lb.deleted = true
					}
					return nil
				},
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// TestOfflineDtcloudLB_lifecycle drives the full tree: create, read, re-plan,
// in-place changes on the pool and health monitor, import and destroy.
func TestOfflineDtcloudLB_lifecycle(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			for id, lb := range api.lbs {
				if !lb.deleted {
					return fmt.Errorf("load balancer %s still exists after destroy", id)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: lbConfig(server.URL, "tf-acc-lb", "ROUND_ROBIN", 10),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_lb.test", "name", "tf-acc-lb"),
					// Settling proves the create waiter polled: the fake reports "Creating"
					// on the first read, so reaching anything else means it looped.
					// "Active", not "ACTIVE" — the API answers with one folded word.
					resource.TestCheckResourceAttr("dtcloud_lb.test", "status", "Active"),
					resource.TestCheckResourceAttr("dtcloud_lb.test", "network.0.ip", "10.0.0.5"),
					// Created on a network, yet the VIP port is still read back: it is
					// what an elastic IP attaches to.
					func(s *terraform.State) error {
						lb := s.RootModule().Resources["dtcloud_lb.test"].Primary
						if want := "port-" + lb.ID; lb.Attributes["vip_port_id"] != want {
							return fmt.Errorf("vip_port_id = %q, want %q", lb.Attributes["vip_port_id"], want)
						}
						return nil
					},

					resource.TestCheckResourceAttr("dtcloud_lb_listener.test", "protocol", "HTTP"),
					resource.TestCheckResourceAttr("dtcloud_lb_listener.test", "protocol_port", "80"),
					resource.TestCheckResourceAttrSet("dtcloud_lb_listener.test", "listener_id"),

					resource.TestCheckResourceAttr("dtcloud_lb_pool.test", "lb_algorithm", "ROUND_ROBIN"),
					resource.TestCheckResourceAttr("dtcloud_lb_pool.test", "backend_protocol_port", "8080"),

					resource.TestCheckResourceAttr("dtcloud_lb_health_monitor.test", "interval", "10"),
					resource.TestCheckResourceAttr("dtcloud_lb_health_monitor.test", "url_path", "/healthz"),

					resource.TestCheckResourceAttr("dtcloud_lb_member.test", "address", "10.0.0.11"),
					resource.TestCheckResourceAttrSet("dtcloud_lb_member.test", "member_id"),
					// The member was declared as "web-01" but the API reports the VM's
					// name. Both must survive: declared in `name`, reported in `vm_name`.
					resource.TestCheckResourceAttr("dtcloud_lb_member.test", "name", "web-01"),
					resource.TestCheckResourceAttr("dtcloud_lb_member.test", "vm_name", "web-01-vm"),

					// The pool's own state is a snapshot from before the monitor and the
					// member existed, so assert the tree against the API instead.
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						for _, lb := range api.lbs {
							if len(lb.listeners) != 1 || len(lb.pools) != 1 || len(lb.monitors) != 1 {
								return fmt.Errorf("expected 1 listener, 1 pool and 1 monitor; got %d/%d/%d",
									len(lb.listeners), len(lb.pools), len(lb.monitors))
							}
							if len(lb.pools[0].members) != 1 {
								return fmt.Errorf("expected 1 member in the pool, got %d", len(lb.pools[0].members))
							}
							if lb.pools[0].MonitorID == "" {
								return fmt.Errorf("the monitor was not attached to the pool")
							}
						}
						return nil
					},

					resource.TestCheckResourceAttr("data.dtcloud_lb.test", "name", "tf-acc-lb"),
					resource.TestCheckResourceAttr("data.dtcloud_lb_vms.candidates", "vms.#", "2"),
					resource.TestCheckResourceAttr("data.dtcloud_lb_vms.candidates", "vms.0.ip_address", "10.0.0.11"),
					// A VM can hold several addresses; ip_address is only the first.
					resource.TestCheckResourceAttr("data.dtcloud_lb_vms.candidates", "vms.1.ip_addresses.#", "2"),
					resource.TestCheckResourceAttr("data.dtcloud_lb_vms.candidates", "vms.1.ip_addresses.1", "10.0.0.13"),
				),
			},
			{
				// Re-applying the same config must be a no-op.
				Config:   lbConfig(server.URL, "tf-acc-lb", "ROUND_ROBIN", 10),
				PlanOnly: true,
			},
			{
				// Both of these are in-place updates; nothing may be recreated.
				Config: lbConfig(server.URL, "tf-acc-lb-renamed", "LEAST_CONNECTIONS", 20),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_lb.test", "name", "tf-acc-lb-renamed"),
					resource.TestCheckResourceAttr("dtcloud_lb_pool.test", "lb_algorithm", "LEAST_CONNECTIONS"),
					resource.TestCheckResourceAttr("dtcloud_lb_health_monitor.test", "interval", "20"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						if api.creates != 1 {
							return fmt.Errorf("in-place updates must not recreate the load balancer; %d creates seen", api.creates)
						}
						return nil
					},
				),
			},
			{
				ResourceName:      "dtcloud_lb.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Not echoed back: `enabled` and `network_type` are write-only, and
				// the VIP is reported only as the resolved network.
				ImportStateVerifyIgnore: []string{"enabled", "network_type", "vip_network_id", "vip_subnet_id", "vip_port_id"},
			},
			{
				ResourceName:      "dtcloud_lb_listener.test",
				ImportState:       true,
				ImportStateVerify: true,
				// Only what the list endpoint reports round-trips.
				ImportStateVerifyIgnore: []string{"insert_headers"},
			},
			{
				ResourceName:      "dtcloud_lb_pool.test",
				ImportState:       true,
				ImportStateVerify: true,
				// sticky_session is write-only: the pool list does not report it.
				ImportStateVerifyIgnore: []string{"sticky_session"},
			},
		},
	})
}

// TestOfflineDtcloudLB_requiresOneVipAnchor pins the ExactlyOneOf rule, so this is a
// plan-time error rather than a 400 from the server.
func TestOfflineDtcloudLB_requiresOneVipAnchor(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: acctest.ProviderConfig(server.URL) + `
resource "dtcloud_lb" "bad" {
  name           = "tf-acc-lb-bad"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
  vip_subnet_id  = "subnet-1"
}
`,
				ExpectError: regexp.MustCompile("only one of"),
			},
		},
	})
}

// TestOfflineDtcloudLBBalancingPool covers the composite shortcut resource.
func TestOfflineDtcloudLBBalancingPool(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := acctest.ProviderConfig(server.URL) + `
resource "dtcloud_lb" "test" {
  name           = "tf-acc-lb-bp"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}

resource "dtcloud_lb_balancing_pool" "test" {
  lb_id = dtcloud_lb.test.id

  lb_protocol  = "HTTP"
  lb_port      = 80
  lb_algorithm = "ROUND_ROBIN"

  sticky_session        = false
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080

  type                = "HTTP"
  interval            = 10
  timeout             = 5
  healthy_threshold   = 2
  unhealthy_threshold = 3

  member {
    address           = "10.0.0.11"
    compute_server_id = "vm-1"
    protocol_port     = 8080
  }
}
`

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("dtcloud_lb_balancing_pool.test", "balancing_pool_id"),
					resource.TestCheckResourceAttr("dtcloud_lb_balancing_pool.test", "members_total", "1"),
					resource.TestCheckResourceAttrSet("dtcloud_lb_balancing_pool.test", "listener_id"),
					resource.TestCheckResourceAttrSet("dtcloud_lb_balancing_pool.test", "health_monitor_id"),
					resource.TestCheckResourceAttr("dtcloud_lb_balancing_pool.test", "status", "Active"),
					func(*terraform.State) error {
						api.mu.Lock()
						defer api.mu.Unlock()
						for _, lb := range api.lbs {
							if len(lb.bps) != 1 {
								return fmt.Errorf("expected 1 balancing pool, got %d", len(lb.bps))
							}
							if _, p, _ := api.bpParts(lb, lb.bps[0]); len(p.members) != 1 {
								return fmt.Errorf("expected the member to be created with the pool, got %d", len(p.members))
							}
						}
						return nil
					},
				),
			},
			{
				Config:   config,
				PlanOnly: true,
			},
			{
				// Every argument here is ForceNew, so anything the read cannot recover
				// shows up as a proposed rebuild. A member's port is reported by nothing.
				ResourceName:            "dtcloud_lb_balancing_pool.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"member"},
			},
		},
	})
}

// TestOfflineDtcloudLB_concurrentChildrenGetTheirOwnIDs: without the lock,
// children created together could claim the same id.
func TestOfflineDtcloudLB_concurrentChildrenGetTheirOwnIDs(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := acctest.ProviderConfig(server.URL) + `
resource "dtcloud_lb" "test" {
  name           = "tf-acc-lb-concurrent"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}

resource "dtcloud_lb_listener" "test" {
  lb_id         = dtcloud_lb.test.id
  protocol      = "HTTP"
  protocol_port = 80
}

resource "dtcloud_lb_pool" "test" {
  lb_id                 = dtcloud_lb.test.id
  listener_id           = dtcloud_lb_listener.test.listener_id
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080
  lb_algorithm          = "ROUND_ROBIN"
}

resource "dtcloud_lb_member" "test" {
  count             = 3
  lb_id             = dtcloud_lb.test.id
  pool_id           = dtcloud_lb_pool.test.pool_id
  address           = "10.0.0.1${count.index}"
  compute_server_id = "vm-1"
  protocol_port     = 8080
}

resource "dtcloud_lb_balancing_pool" "test" {
  count = 2
  lb_id = dtcloud_lb.test.id

  lb_protocol           = "HTTP"
  lb_port               = 81 + count.index
  lb_algorithm          = "ROUND_ROBIN"
  sticky_session        = false
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080

  type                = "HTTP"
  interval            = 10
  timeout             = 5
  healthy_threshold   = 2
  unhealthy_threshold = 3

  member {
    address           = "10.0.0.11"
    compute_server_id = "vm-1"
    protocol_port     = 8080
  }
}
`

	distinct := func(s *terraform.State, prefix, attr string, want int) error {
		seen := map[string]string{}
		for name, r := range s.RootModule().Resources {
			if len(name) < len(prefix) || name[:len(prefix)] != prefix {
				continue
			}
			id := r.Primary.Attributes[attr]
			if other, ok := seen[id]; ok {
				return fmt.Errorf("%s and %s both adopted %s %q", other, name, attr, id)
			}
			seen[id] = name
		}
		if len(seen) != want {
			return fmt.Errorf("expected %d %s in state, got %d", want, prefix, len(seen))
		}
		return nil
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: func(s *terraform.State) error {
					if err := distinct(s, "dtcloud_lb_member.test.", "member_id", 3); err != nil {
						return err
					}
					if err := distinct(s, "dtcloud_lb_balancing_pool.test.", "balancing_pool_id", 2); err != nil {
						return err
					}
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, lb := range api.lbs {
						if lb.deleted {
							continue
						}
						if len(lb.bps) != 2 {
							return fmt.Errorf("the platform carries %d of the 2 balancing pools", len(lb.bps))
						}
						poolID := s.RootModule().Resources["dtcloud_lb_pool.test"].Primary.Attributes["pool_id"]
						for _, p := range lb.pools {
							if p.ID != poolID {
								continue
							}
							if len(p.members) != 3 {
								return fmt.Errorf("the platform carries %d of the 3 members", len(p.members))
							}
						}
					}
					return nil
				},
			},
			{
				Config:   config,
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudLB_deletedFromErrorState destroys a load balancer the platform
// has put in Error. Waiting for it to become Active would wait forever, and the
// delete was never sent; Error is final, and deleting is the only way out.
func TestOfflineDtcloudLB_deletedFromErrorState(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := acctest.ProviderConfig(server.URL) + `
resource "dtcloud_lb" "test" {
  name           = "tf-acc-lb-error"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			for id, lb := range api.lbs {
				if !lb.deleted {
					return fmt.Errorf("load balancer %s survived the destroy", id)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config,
			},
			{
				PreConfig: func() {
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, lb := range api.lbs {
						lb.errored = true
					}
				},
				Config: config,
				Check:  resource.TestCheckResourceAttr("dtcloud_lb.test", "status", "Error"),
			},
		},
	})
}

// TestOfflineDtcloudLBBalancingPool_changedInPlace changes nearly everything a
// balancing pool carries without rebuilding it: each part it built is changed
// through its own endpoint, the way the console does it.
func TestOfflineDtcloudLBBalancingPool_changedInPlace(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	bp := func(extra, members string) string {
		return acctest.ProviderConfig(server.URL) + fmt.Sprintf(`
resource "dtcloud_lb" "test" {
  name           = "tf-acc-lb-bp-update"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}

resource "dtcloud_lb_balancing_pool" "test" {
  lb_id                 = dtcloud_lb.test.id
  lb_protocol           = "HTTP"
  lb_port               = 80
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080
  type                  = "HTTP"
  timeout               = 5
  healthy_threshold     = 2
  unhealthy_threshold   = 3
  %s
  %s
}
`, extra, members)
	}
	member := func(address, vm string) string {
		return fmt.Sprintf(`
  member {
    address           = %q
    compute_server_id = %q
    protocol_port     = 8080
  }`, address, vm)
	}
	first := bp(`
  lb_algorithm   = "ROUND_ROBIN"
  sticky_session = false
  interval       = 10`, member("10.0.0.11", "vm-1"))
	changed := bp(`
  lb_algorithm        = "LEAST_CONNECTIONS"
  sticky_session      = true
  interval            = 20
  url_path            = "/health"
  connection_limit    = 500
  allowed_cidrs       = ["10.0.0.0/8"]
  timeout_client_data = 60
  insert_headers {
    x_forwarded_for = "true"
  }`, member("10.0.0.12", "vm-2")+member("10.0.0.13", "vm-2"))
	cleared := bp(`
  lb_algorithm        = "LEAST_CONNECTIONS"
  sticky_session      = true
  interval            = 20
  url_path            = "/health"
  connection_limit    = 500
  timeout_client_data = 60
  insert_headers {
    x_forwarded_for = "true"
  }`, member("10.0.0.12", "vm-2")+member("10.0.0.13", "vm-2"))

	var firstID string
	sameID := func(want bool) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			id := s.RootModule().Resources["dtcloud_lb_balancing_pool.test"].Primary.ID
			if firstID == "" {
				firstID = id
				return nil
			}
			if (id == firstID) != want {
				return fmt.Errorf("balancing pool id %s, first %s: same = %t, want %t", id, firstID, id == firstID, want)
			}
			return nil
		}
	}
	onPlatform := func(*terraform.State) error {
		api.mu.Lock()
		defer api.mu.Unlock()
		for _, lb := range api.lbs {
			if lb.deleted || len(lb.bps) != 1 {
				continue
			}
			l, p, h := api.bpParts(lb, lb.bps[0])
			if p.Algorithm != "LEAST_CONNECTIONS" || !p.Sticky || h.Delay != 20 || h.URLPath != "/health" ||
				l.ConnLimit != 500 || l.TimeoutClientData != 60000 || l.InsertHeaders["X-Forwarded-For"] != "true" {
				return fmt.Errorf("platform not updated: pool %+v monitor %+v listener %+v", *p, *h, *l)
			}
			var addrs []string
			for _, m := range p.members {
				addrs = append(addrs, m.Address)
			}
			if fmt.Sprint(addrs) != "[10.0.0.12 10.0.0.13]" && fmt.Sprint(addrs) != "[10.0.0.13 10.0.0.12]" {
				return fmt.Errorf("members on the platform: %v", addrs)
			}
			return nil
		}
		return fmt.Errorf("no balancing pool on the platform")
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: first, Check: sameID(true)},
			{Config: changed, Check: resource.ComposeTestCheckFunc(sameID(true), onPlatform)},
			{Config: changed, PlanOnly: true},
			{
				// An empty allowed_cidrs cannot go through the listener endpoint.
				Config: cleared,
				Check: resource.ComposeTestCheckFunc(
					sameID(false),
					resource.TestCheckNoResourceAttr("dtcloud_lb_balancing_pool.test", "allowed_cidrs.0"),
				),
			},
		},
	})
}

// TestOfflineDtcloudLBListener_timeoutsInMilliseconds: the update endpoint takes
// seconds, so milliseconds sent as-is landed 1000 times too long.
func TestOfflineDtcloudLBListener_timeoutsInMilliseconds(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	listener := func(ms int) string {
		return acctest.ProviderConfig(server.URL) + fmt.Sprintf(`
resource "dtcloud_lb" "test" {
  name           = "tf-acc-lb-timeouts"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}

resource "dtcloud_lb_listener" "test" {
  lb_id               = dtcloud_lb.test.id
  protocol            = "TCP"
  protocol_port       = 3333
  timeout_client_data = %d
}
`, ms)
	}

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      listener(1500),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`must be a multiple of 1000`),
			},
			{
				Config: listener(30000),
				Check: func(*terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					for _, lb := range api.lbs {
						for _, l := range lb.listeners {
							if l.TimeoutClientData != 30000 {
								return fmt.Errorf("the platform holds %d ms, want 30000", l.TimeoutClientData)
							}
						}
					}
					return nil
				},
			},
			{
				Config:   listener(30000),
				PlanOnly: true,
			},
		},
	})
}

func lbWithFloatingIP(endpoint, floatingIP, externalNetwork string) string {
	return acctest.ProviderConfig(endpoint) + fmt.Sprintf(`
resource "dtcloud_lb" "test" {
  name                = "tf-acc-lb-fip"
  flavor_id           = "lb-flavor"
  vip_network_id      = "net-1"
  floating_ip         = %q
  external_network_id = %q
}
`, floatingIP, externalNetwork)
}

// TestOfflineDtcloudLB_newFloatingIP: "NEW" must reach the API under the key it
// reads, come back as the address without a planned rebuild, and be released
// with the load balancer.
func TestOfflineDtcloudLB_newFloatingIP(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			if len(api.fips) != 0 {
				return fmt.Errorf("the allocated floating IP %s outlived the load balancer", api.fips[0].Address)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: lbWithFloatingIP(server.URL, "NEW", "ext-1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_lb.test", "floating_ip", "203.0.113.10"),
					resource.TestCheckResourceAttr("dtcloud_lb.test", "floating_ip_allocated", "true"),
				),
			},
			// The step above already re-plans; a second apply proves "NEW" is not
			// read as a new instruction on every run.
			{
				Config:   lbWithFloatingIP(server.URL, "NEW", "ext-1"),
				PlanOnly: true,
			},
		},
	})
}

// TestOfflineDtcloudLB_existingFloatingIP attaches an elastic IP by address. It is
// not the load balancer's to release.
func TestOfflineDtcloudLB_existingFloatingIP(t *testing.T) {
	api := newFakeLBAPI()
	api.fips = []*fakeFIP{{ID: "fip-keep", Address: "198.51.100.7"}}
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			if len(api.fips) != 1 || api.fips[0].LBID != "" {
				return fmt.Errorf("the elastic IP should be kept, detached; got %+v", api.fips)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: lbWithFloatingIP(server.URL, "198.51.100.7", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("dtcloud_lb.test", "floating_ip", "198.51.100.7"),
					resource.TestCheckResourceAttr("dtcloud_lb.test", "floating_ip_allocated", "false"),
				),
			},
		},
	})
}

// TestOfflineDtcloudLB_floatingIPMistakesStopBeforeCreate covers the two values the
// API accepts and then fails on after creating the load balancer.
func TestOfflineDtcloudLB_floatingIPMistakesStopBeforeCreate(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      lbWithFloatingIP(server.URL, "NEW", ""),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`needs external_network_id`),
			},
			{
				Config:      lbWithFloatingIP(server.URL, "198.51.100.99", ""),
				ExpectError: regexp.MustCompile(`no elastic IP with the address 198\.51\.100\.99`),
			},
		},
	})
	if api.creates != 0 {
		t.Fatalf("a load balancer was created for an address that does not exist")
	}
}

// TestOfflineDtcloudLB_listReadOnlyForThePort: only the list reports the VIP
// port, which never changes. The list is read once, after the create, and not
// on every refresh, where it would fetch every load balancer of the project.
func TestOfflineDtcloudLB_listReadOnlyForThePort(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := acctest.ProviderConfig(server.URL) + `
resource "dtcloud_lb" "test" {
  name           = "tf-acc-lb-list"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}
`
	lists := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			if api.lbLists != want {
				return fmt.Errorf("the load balancer list was read %d times, want %d", api.lbLists, want)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("dtcloud_lb.test", "vip_port_id"),
					lists(1),
				),
			},
			{
				// Several refreshes later, still the one read.
				Config: config,
				Check:  lists(1),
			},
		},
	})
}

// TestOfflineDtcloudLB_childrenReferencedByID: a customer naturally wires the
// children together with `.id`, the `<lb-id>:<child-id>` form, while the API
// reports bare ids. That must not plan a replacement on every run.
func TestOfflineDtcloudLB_childrenReferencedByID(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := acctest.ProviderConfig(server.URL) + `
resource "dtcloud_lb" "test" {
  name           = "tf-acc-lb-ids"
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}

resource "dtcloud_lb_listener" "test" {
  lb_id         = dtcloud_lb.test.id
  protocol      = "HTTP"
  protocol_port = 80
}

resource "dtcloud_lb_pool" "test" {
  lb_id                 = dtcloud_lb.test.id
  listener_id           = dtcloud_lb_listener.test.id
  backend_protocol      = "HTTP"
  backend_protocol_port = 8080
  lb_algorithm          = "ROUND_ROBIN"
}

resource "dtcloud_lb_health_monitor" "test" {
  lb_id               = dtcloud_lb.test.id
  pool_id             = dtcloud_lb_pool.test.id
  type                = "HTTP"
  interval            = 10
  timeout             = 5
  healthy_threshold   = 2
  unhealthy_threshold = 3
  url_path            = "/healthz"
}

resource "dtcloud_lb_member" "test" {
  lb_id             = dtcloud_lb.test.id
  pool_id           = dtcloud_lb_pool.test.id
  address           = "10.0.0.11"
  compute_server_id = "vm-1"
  protocol_port     = 8080
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config},
			{Config: config, PlanOnly: true},
		},
	})
}

// TestOfflineDtcloudLB_newFloatingIPReferencedOnFirstApply: "NEW" is known when
// planning, so anything referencing floating_ip would take "NEW" in the apply
// that creates the load balancer. It must get the address instead.
func TestOfflineDtcloudLB_newFloatingIPReferencedOnFirstApply(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	config := lbWithFloatingIP(server.URL, "NEW", "ext-1") + `
output "address" {
  value = dtcloud_lb.test.floating_ip
}
`
	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckOutput("address", "203.0.113.10"),
			},
			{Config: config, PlanOnly: true},
		},
	})
}

func lbOnlyConfig(endpoint, name string) string {
	return acctest.ProviderConfig(endpoint) + fmt.Sprintf(`
resource "dtcloud_lb" "test" {
  name           = %q
  flavor_id      = "lb-flavor"
  vip_network_id = "net-1"
}
`, name)
}

// TestOfflineDtcloudLB_ridesOutBadGateway: the gateway in front of the API
// answers a few reads with 502 while create and rename are being waited out.
// Both succeed, and the load balancer is not left tainted for replacement.
func TestOfflineDtcloudLB_ridesOutBadGateway(t *testing.T) {
	api := newFakeLBAPI()
	api.flakyReads = 3
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: lbOnlyConfig(server.URL, "tf-acc-lb-flaky"),
				Check:  resource.TestCheckResourceAttr("dtcloud_lb.test", "status", "Active"),
			},
			{
				Config: lbOnlyConfig(server.URL, "tf-acc-lb-renamed"),
				Check:  resource.TestCheckResourceAttr("dtcloud_lb.test", "name", "tf-acc-lb-renamed"),
			},
		},
	})
	if api.creates != 1 {
		t.Fatalf("the load balancer was created %d times, want once", api.creates)
	}
}

// TestOfflineDtcloudLB_gatewayOutageFails: a gateway that keeps failing is
// reported, not waited out until the timeout.
func TestOfflineDtcloudLB_gatewayOutageFails(t *testing.T) {
	api := newFakeLBAPI()
	server := httptest.NewServer(api)
	defer server.Close()

	resource.UnitTest(t, resource.TestCase{
		ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: lbOnlyConfig(server.URL, "tf-acc-lb-outage")},
			{
				PreConfig: func() {
					api.mu.Lock()
					defer api.mu.Unlock()
					api.flakyReads = wait.MaxTransientMisses + 1
				},
				Config:      lbOnlyConfig(server.URL, "tf-acc-lb-outage-renamed"),
				ExpectError: regexp.MustCompile(`(?i)bad gateway`),
			},
			{
				// The outage is over; the rename itself had gone through.
				PreConfig: func() {
					api.mu.Lock()
					defer api.mu.Unlock()
					api.flakyReads = 0
				},
				Config: lbOnlyConfig(server.URL, "tf-acc-lb-outage-renamed"),
			},
		},
	})
}
